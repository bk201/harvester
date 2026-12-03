package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/dashboard"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/session"
	"github.com/harvester/harvester/pkg/installer/validate"
	"github.com/harvester/harvester/pkg/installer/version"
)

// DefaultSocket is where `harvester-installer serve` listens.
const DefaultSocket = "/run/harvester-installer/api.sock"

// Deps are the server's operations on the host. Tests replace them.
type Deps struct {
	ListDisks      func() (all, installed []host.Disk, err error)
	ListNICs       func() ([]v1.NIC, error)
	Run            func(out engine.Output, cfg *config.HarvesterConfig, opts engine.RunOptions) error
	Validate       func(cfg *config.HarvesterConfig, listDisks func() ([]string, error), alreadyInstalled bool) error
	ApplyNetwork   func(network config.Network, hostname string, ipv6Enabled bool) error
	CheckNTP       func(servers []string) error
	VIPThroughDHCP func(iface, hwAddr string) (*host.VIPAddr, error)
	Dashboard      func() v1.Dashboard
	CheckPassword  func(password string) bool
	Console        func() string
	Reboot         func() error
	Now            func() time.Time
	// Wizard are the host operations of the install wizard.
	Wizard session.WizardDeps
	// Addresses are the addresses the web installer can be reached at.
	Addresses func() ([]net.IP, error)
	// WebPort is the port of the web installer.
	WebPort int
	// WebAssets are the files of the web client; nil when it is not built
	// in.
	WebAssets fs.FS
}

// DefaultDeps returns the Deps that act on the live system.
func DefaultDeps() Deps {
	collector := &dashboard.Collector{}
	collectorInit := sync.OnceFunc(func() {
		if err := collector.Init(); err != nil {
			logrus.Error(err)
		}
	})
	return Deps{
		ListDisks: host.ListDisks,
		ListNICs:  session.ListNICs,
		Run:       engine.Run,
		Validate: func(cfg *config.HarvesterConfig, listDisks func() ([]string, error), alreadyInstalled bool) error {
			return validate.Config(validate.ConfigValidator{ListDisks: listDisks}, cfg, alreadyInstalled)
		},
		ApplyNetwork:   applyNetwork,
		CheckNTP:       host.ValidateNTPServers,
		VIPThroughDHCP: host.GetVIPThroughDHCP,
		Dashboard: func() v1.Dashboard {
			collectorInit()
			info := dashboard.GetNodeInfo()
			return v1.Dashboard{
				ManagementURL: collector.ManagementURL(),
				Hostname:      info.Hostname,
				Address:       info.Address,
				ClusterStatus: collector.HarvesterStatus(),
				NodeStatus:    collector.NodeStatus(),
			}
		},
		CheckPassword: dashboard.ValidateAdminPassword,
		Console:       host.FirstConsoleTTY,
		Reboot: func() error {
			return exec.Command("systemctl", "reboot").Run()
		},
		Now:       time.Now,
		Wizard:    session.DefaultWizardDeps(),
		Addresses: host.Addresses,
		WebPort:   443,
	}
}

// Server serves the installer API. It owns the draft config and the
// session state; clients only show them and send changes.
type Server struct {
	deps Deps
	auth Authenticator

	mu        sync.Mutex
	cfg       *config.HarvesterConfig
	mode      session.Mode
	state     *session.State
	automatic bool
	lease     *lease
	install   v1.InstallStatus
	cancel    func()
	ops       map[string]*v1.Operation
	opSeq     int
	dashboard *v1.Dashboard

	wizard *session.Wizard
	events *broker

	// remote is the web installer, and runCtx the context of Run.
	remote remote
	runCtx context.Context
}

// New returns a server for the config, mode and state decided at
// start-up (see session.Start).
func New(cfg *config.HarvesterConfig, mode session.Mode, state *session.State, deps Deps) *Server {
	return &Server{
		deps:    deps,
		auth:    AllowAll{},
		cfg:     cfg,
		mode:    mode,
		state:   state,
		install: v1.InstallStatus{Phase: v1.InstallIdle},
		ops:     map[string]*v1.Operation{},
		wizard:  session.NewWizard(deps.Wizard),
		events:  newBroker(maxEvents),
	}
}

// SetAuthenticator sets how requests are authenticated. The default allows
// all, for a socket that only root can open.
func (s *Server) SetAuthenticator(a Authenticator) {
	s.auth = a
}

// Handler returns the HTTP handler of the local socket: the API, and the
// control of the web installer.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/remote", s.getRemote)
	mux.HandleFunc("POST /v1/remote", s.postRemote)
	mux.HandleFunc("DELETE /v1/remote", s.deleteRemote)
	mux.Handle("/", s.apiMux())
	return s.logRequests(s.authenticate(mux))
}

// apiMux serves the API that every client uses.
func (s *Server) apiMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/system", s.getSystem)
	mux.HandleFunc("POST /v1/system/reboot", s.requireLease(s.reboot))
	mux.HandleFunc("POST /v1/session/lease", s.postLease)
	mux.HandleFunc("DELETE /v1/session/lease", s.deleteLease)
	mux.HandleFunc("GET /v1/session/events", s.getSessionEvents)
	mux.HandleFunc("POST /v1/preflight/ack", s.requireLease(s.postPreflightAck))
	mux.HandleFunc("GET /v1/config", s.getConfig)
	mux.HandleFunc("PATCH /v1/config", s.requireLease(s.patchConfig))
	mux.HandleFunc("POST /v1/config/validate", s.validateConfig)
	mux.HandleFunc("GET /v1/disks", s.getDisks)
	mux.HandleFunc("GET /v1/nics", s.getNICs)
	mux.HandleFunc("POST /v1/operations/"+v1.OperationApplyNetwork, s.requireLease(s.postApplyNetwork))
	mux.HandleFunc("POST /v1/operations/"+v1.OperationCheckNTP, s.requireLease(s.postCheckNTP))
	mux.HandleFunc("POST /v1/operations/"+v1.OperationVIPDHCP, s.requireLease(s.postVIPDHCP))
	mux.HandleFunc("GET /v1/operations/{id}", s.getOperation)
	mux.HandleFunc("GET /v1/operations/{id}/events", s.getOperationEvents)
	mux.HandleFunc("POST /v1/install", s.requireLease(s.postInstall))
	mux.HandleFunc("GET /v1/install", s.getInstall)
	mux.HandleFunc("GET /v1/install/events", s.getInstallEvents)
	mux.HandleFunc("POST /v1/install/cancel-reboot", s.requireLease(s.postCancelReboot))
	mux.HandleFunc("GET /v1/dashboard", s.getDashboard)
	mux.HandleFunc("GET /v1/dashboard/events", s.getDashboardEvents)
	mux.HandleFunc("POST /v1/console/unlock", s.postUnlock)
	mux.HandleFunc("GET /v1/wizard", s.getWizard)
	mux.HandleFunc("GET /v1/wizard/steps/{step}", s.getWizardStep)
	mux.HandleFunc("POST /v1/wizard/steps/{step}", s.requireLease(s.postWizardStep))
	return mux
}

// Run serves on l until ctx is done. On an installed node it also
// refreshes the dashboard every 30 seconds.
func (s *Server) Run(ctx context.Context, l net.Listener) error {
	s.runCtx = ctx
	if s.mode == session.ModeDashboard {
		go s.pollDashboard(ctx, dashboardInterval)
	}
	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		// Requests end with ctx, so open event streams do not hold up the
		// shutdown.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	go func() {
		<-ctx.Done()
		s.DisableRemote()
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()
	if err := srv.Serve(l); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// ListenUnix listens on a Unix socket that only the owner (root) can use.
// A stale socket file is replaced.
func ListenUnix(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		l.Close() //nolint:errcheck
		return nil, err
	}
	return l, nil
}

func (s *Server) getSystem(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	sys := v1.System{
		Mode:              string(s.mode),
		Version:           version.FriendlyVersion(),
		AlreadyInstalled:  s.state.AlreadyInstalled,
		InstallModeOnly:   s.state.InstallModeOnly,
		Automatic:         s.automatic,
		PreflightWarnings: s.state.PreflightWarnings,
	}
	s.mu.Unlock()
	sys.Console = s.deps.Console()
	writeJSON(w, http.StatusOK, sys)
}

func (s *Server) reboot(w http.ResponseWriter, _ *http.Request) {
	if err := s.deps.Reboot(); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) postPreflightAck(w http.ResponseWriter, r *http.Request) {
	var req v1.PreflightAck
	if !decodeJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	s.state.PreflightAck = req.Ack
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, req)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		logrus.Errorf("failed to write response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, v1.Error{Error: err.Error()})
}

// decodeJSON decodes the request body into v and rejects unknown fields.
// It writes the error response and returns false on failure.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("invalid request body: %w", err))
		return false
	}
	return true
}

const maxBodyBytes = 1 << 20

// applyNetwork applies the management network like engine.Run does: it
// finds the names of interfaces given by MAC address, and the other way
// round, and accepts the method in any case.
func applyNetwork(network config.Network, hostname string, ipv6Enabled bool) error {
	for i := range network.Interfaces {
		if err := network.Interfaces[i].FindNetworkInterfaceNameAndHwAddr(); err != nil {
			return err
		}
	}
	network.Method = strings.ToLower(network.Method)
	return host.ApplyNetworks(network, hostname, ipv6Enabled)
}
