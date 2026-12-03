package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/session"
)

// fakeClock is a clock that tests move forward.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type testEnv struct {
	srv   *Server
	http  *httptest.Server
	clock *fakeClock
	// run is the fake install; tests set it before starting an install.
	run func(out engine.Output, cfg *config.HarvesterConfig, opts engine.RunOptions) error
}

func newTestEnv(t *testing.T, mode session.Mode, state *session.State) *testEnv {
	t.Helper()
	unlockFailureDelay = 0
	env := &testEnv{clock: &fakeClock{now: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}}
	deps := Deps{
		ListDisks: func() ([]host.Disk, []host.Disk, error) {
			return []host.Disk{{Path: "/dev/sda", Text: "sda 500G"}, {Path: "/dev/sdb", Text: "sdb 1T"}},
				[]host.Disk{{Path: "/dev/sdb", Text: "sdb 1T"}}, nil
		},
		ListNICs: func() ([]v1.NIC, error) {
			return []v1.NIC{{Name: "eth0", HwAddr: "52:54:00:00:00:01", State: v1.NICStateUp}}, nil
		},
		Run: func(out engine.Output, cfg *config.HarvesterConfig, opts engine.RunOptions) error {
			return env.run(out, cfg, opts)
		},
		Validate: func(cfg *config.HarvesterConfig, _ func() ([]string, error), _ bool) error {
			if cfg.Install.Device == "" {
				return errors.New("no device specified")
			}
			return nil
		},
		ApplyNetwork: func(config.Network, string, bool) error { return nil },
		CheckNTP: func(servers []string) error {
			if len(servers) == 0 {
				return errors.New("no NTP server")
			}
			return nil
		},
		VIPThroughDHCP: func(string, string) (*host.VIPAddr, error) {
			return &host.VIPAddr{IPv4Addr: "192.168.1.100", HwAddr: "52:54:00:00:00:99"}, nil
		},
		Dashboard: func() v1.Dashboard {
			return v1.Dashboard{ManagementURL: "https://192.168.1.100", Hostname: "node1", ClusterStatus: "Ready", NodeStatus: "Ready"}
		},
		CheckPassword: func(p string) bool { return p == "secret" },
		Console:       func() string { return "tty1" },
		Reboot:        func() error { return nil },
		Now:           env.clock.Now,
		Wizard: session.WizardDeps{
			ListDisks: func() ([]host.Disk, []host.Disk, error) {
				return []host.Disk{{Path: "/dev/sda", Text: "sda 500G"}}, nil, nil
			},
			ListNICs: func() ([]v1.NIC, error) {
				return []v1.NIC{{Name: "eth0", HwAddr: "52:54:00:00:00:01", State: v1.NICStateUp}}, nil
			},
			NICHwAddr:        func(string) (string, error) { return "52:54:00:00:00:01", nil },
			SetUpNetwork:     func(config.Network, string, bool) error { return nil },
			SuggestHostname:  func(*config.HarvesterConfig) {},
			GenerateHostname: func() string { return "node-generated" },
			Proxy:            func() string { return "" },
		},
	}
	cfg := config.NewHarvesterConfig()
	cfg.Token = "the-token"
	cfg.OS.Password = "the-password"
	env.srv = New(cfg, mode, state, deps)
	env.http = httptest.NewServer(env.srv.Handler())
	t.Cleanup(env.http.Close)
	return env
}

func (env *testEnv) do(t *testing.T, method, path, token string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		data, err := json.Marshal(b)
		require.NoError(t, err)
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, env.http.URL+path, reader)
	require.NoError(t, err)
	if token != "" {
		req.Header.Set(v1.LeaseHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, data
}

func (env *testEnv) lease(t *testing.T, holder string) string {
	t.Helper()
	resp, body := env.do(t, http.MethodPost, "/v1/session/lease", "", v1.LeaseRequest{Holder: holder})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var l v1.Lease
	require.NoError(t, json.Unmarshal(body, &l))
	return l.Token
}

// readEvents reads the event stream at path until done returns true.
func (env *testEnv) readEvents(t *testing.T, path, lastEventID string, done func(v1.Event) bool) []v1.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.http.URL+path, nil)
	require.NoError(t, err)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, "text/event-stream", resp.Header.Get("Content-Type"))

	var events []v1.Event
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var e v1.Event
		require.NoError(t, json.Unmarshal([]byte(line), &e))
		events = append(events, e)
		if done(e) {
			return events
		}
	}
	t.Fatalf("event stream ended before the expected event: %v", scanner.Err())
	return nil
}

func TestSystem(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{AlreadyInstalled: true, PreflightWarnings: []string{"low memory"}})
	resp, body := env.do(t, http.MethodGet, "/v1/system", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var sys v1.System
	require.NoError(t, json.Unmarshal(body, &sys))
	assert.Equal(t, v1.ModeInstall, sys.Mode)
	assert.True(t, sys.AlreadyInstalled)
	assert.Equal(t, []string{"low memory"}, sys.PreflightWarnings)
	assert.Equal(t, "tty1", sys.Console)
}

func TestConfigMasksSecrets(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	_, body := env.do(t, http.MethodGet, "/v1/config", "", nil)
	assert.NotContains(t, string(body), "the-token")
	assert.NotContains(t, string(body), "the-password")
	assert.Contains(t, string(body), `"token":"***"`)
}

func TestPatchConfig(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})

	resp, _ := env.do(t, http.MethodPatch, "/v1/config", "", `{"os":{"hostname":"node1"}}`)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "changing the config needs the lease")

	token := env.lease(t, "test")
	resp, body := env.do(t, http.MethodPatch, "/v1/config", token, `{"os":{"hostname":"node1"},"install":{"device":"/dev/sda"}}`)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	assert.Equal(t, "node1", env.srv.cfg.OS.Hostname)
	assert.Equal(t, "/dev/sda", env.srv.cfg.Install.Device)
	assert.Equal(t, "the-token", env.srv.cfg.Token, "fields not in the patch are kept")

	// A client that sends back the config it read keeps the secrets.
	_, read := env.do(t, http.MethodGet, "/v1/config", "", nil)
	resp, _ = env.do(t, http.MethodPatch, "/v1/config", token, string(read))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "the-token", env.srv.cfg.Token)
	assert.Equal(t, "the-password", env.srv.cfg.OS.Password)

	resp, _ = env.do(t, http.MethodPatch, "/v1/config", token, `{"os":{"hostnmae":"typo"}}`)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode, "unknown fields are rejected")
	assert.Equal(t, "node1", env.srv.cfg.OS.Hostname, "a rejected patch changes nothing")
}

func TestValidateConfig(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	_, body := env.do(t, http.MethodPost, "/v1/config/validate", "", nil)
	var result v1.ValidationResult
	require.NoError(t, json.Unmarshal(body, &result))
	assert.False(t, result.Valid)
	assert.Equal(t, "no device specified", result.Error)
}

func TestLease(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	token := env.lease(t, "client-a")

	resp, body := env.do(t, http.MethodPost, "/v1/session/lease", "", v1.LeaseRequest{Holder: "client-b"})
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Contains(t, string(body), "client-a")

	resp, body = env.do(t, http.MethodPost, "/v1/session/lease", "", v1.LeaseRequest{Holder: "client-a", Token: token})
	require.Equal(t, http.StatusOK, resp.StatusCode)
	var renewed v1.Lease
	require.NoError(t, json.Unmarshal(body, &renewed))
	assert.Equal(t, token, renewed.Token, "renewing keeps the token")

	env.clock.Add(leaseTTL + time.Second)
	resp, _ = env.do(t, http.MethodPatch, "/v1/config", token, `{}`)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "an expired lease does not allow changes")
	tokenB := env.lease(t, "client-b")
	assert.NotEqual(t, token, tokenB)

	resp, _ = env.do(t, http.MethodDelete, "/v1/session/lease", tokenB, nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	env.lease(t, "client-c")
}

func TestDisksAndNICs(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	_, body := env.do(t, http.MethodGet, "/v1/disks", "", nil)
	var disks []v1.Disk
	require.NoError(t, json.Unmarshal(body, &disks))
	assert.Equal(t, []v1.Disk{
		{Path: "/dev/sda", Text: "sda 500G"},
		{Path: "/dev/sdb", Text: "sdb 1T", HasHarvester: true},
	}, disks)

	_, body = env.do(t, http.MethodGet, "/v1/nics", "", nil)
	var nics []v1.NIC
	require.NoError(t, json.Unmarshal(body, &nics))
	assert.Equal(t, "eth0", nics[0].Name)
}

func TestInstall(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{PreflightAck: true})
	var gotOpts engine.RunOptions
	env.run = func(out engine.Output, cfg *config.HarvesterConfig, opts engine.RunOptions) error {
		gotOpts = opts
		cfg.OS.Hostname = "changed-by-engine"
		out.Println("line 1")
		out.Println("line 2")
		return opts.OnInstalled(func() {})
	}
	token := env.lease(t, "test")
	env.do(t, http.MethodPatch, "/v1/config", token, `{"install":{"device":"/dev/sda"}}`)

	resp, body := env.do(t, http.MethodPost, "/v1/install", token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	events := env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase == v1.InstallSucceeded
	})
	var lines []string
	for _, e := range events {
		if e.Type == v1.EventLog {
			lines = append(lines, e.Line)
		}
	}
	assert.Equal(t, []string{"line 1", "line 2"}, lines)

	assert.True(t, gotOpts.PreflightAck)
	assert.Equal(t, []string{"/dev/sdb"}, gotOpts.WipeDisks(&config.HarvesterConfig{Install: config.Install{Device: "/dev/sda"}}))
	paths, err := gotOpts.ListDisks()
	require.NoError(t, err)
	assert.Equal(t, []string{"/dev/sda", "/dev/sdb"}, paths)
	assert.Empty(t, env.srv.cfg.OS.Hostname, "the engine runs on a copy of the draft config")

	resp, _ = env.do(t, http.MethodPost, "/v1/install", token, nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "an install runs once")

	// A client that reconnects gets the events after its last one.
	replay := env.readEvents(t, "/v1/install/events", strconv.FormatInt(events[1].ID, 10), func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase == v1.InstallSucceeded
	})
	assert.Equal(t, events[2:], replay)
}

func TestInstallFailure(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	env.run = func(engine.Output, *config.HarvesterConfig, engine.RunOptions) error {
		return errors.New("harv-install failed")
	}
	require.NoError(t, env.srv.StartInstall(true))
	events := env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase != v1.InstallRunning
	})
	last := events[len(events)-1].Install
	assert.Equal(t, v1.InstallFailed, last.Phase)
	assert.Equal(t, "harv-install failed", last.Error)

	_, body := env.do(t, http.MethodGet, "/v1/system", "", nil)
	assert.Contains(t, string(body), `"automatic":true`)
}

func TestCancelReboot(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	rebootCancelled := make(chan struct{})
	env.run = func(_ engine.Output, _ *config.HarvesterConfig, opts engine.RunOptions) error {
		if err := opts.OnInstalled(func() { close(rebootCancelled) }); err != nil {
			return err
		}
		<-rebootCancelled
		return context.Canceled
	}
	token := env.lease(t, "test")
	resp, _ := env.do(t, http.MethodPost, "/v1/install/cancel-reboot", token, nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "no reboot before an install")

	env.do(t, http.MethodPost, "/v1/install", token, nil)
	env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.RebootPending
	})
	resp, _ = env.do(t, http.MethodPost, "/v1/install/cancel-reboot", token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	events := env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase != v1.InstallRunning
	})
	last := events[len(events)-1].Install
	assert.Equal(t, v1.InstallSucceeded, last.Phase, "cancelling the reboot stops the shutdown, not the install")
	assert.True(t, last.RebootCancelled)
}

func TestOperations(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	token := env.lease(t, "test")

	wait := func(op v1.Operation) v1.Operation {
		events := env.readEvents(t, "/v1/operations/"+op.ID+"/events", "", func(e v1.Event) bool {
			return e.Operation.Phase != v1.OperationRunning
		})
		return *events[len(events)-1].Operation
	}
	start := func(kind string, body any) v1.Operation {
		resp, data := env.do(t, http.MethodPost, "/v1/operations/"+kind, token, body)
		require.Equal(t, http.StatusAccepted, resp.StatusCode, string(data))
		var op v1.Operation
		require.NoError(t, json.Unmarshal(data, &op))
		return op
	}

	ok := wait(start(v1.OperationCheckNTP, v1.CheckNTPRequest{Servers: []string{"0.pool.ntp.org"}}))
	assert.Equal(t, v1.OperationSucceeded, ok.Phase)
	failed := wait(start(v1.OperationCheckNTP, v1.CheckNTPRequest{}))
	assert.Equal(t, v1.OperationFailed, failed.Phase)
	assert.Equal(t, "no NTP server", failed.Error)

	vip := wait(start(v1.OperationVIPDHCP, v1.VIPDHCPRequest{}))
	var result v1.VIPDHCPResult
	require.NoError(t, json.Unmarshal(vip.Result, &result))
	assert.Equal(t, v1.VIPDHCPResult{VIP: "192.168.1.100", HwAddr: "52:54:00:00:00:99"}, result)

	_, body := env.do(t, http.MethodGet, "/v1/operations/"+vip.ID, "", nil)
	var got v1.Operation
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Equal(t, v1.OperationSucceeded, got.Phase)

	resp, _ := env.do(t, http.MethodGet, "/v1/operations/none-1", "", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
}

func TestDashboard(t *testing.T) {
	env := newTestEnv(t, session.ModeDashboard, &session.State{})
	_, body := env.do(t, http.MethodGet, "/v1/dashboard", "", nil)
	var d v1.Dashboard
	require.NoError(t, json.Unmarshal(body, &d))
	assert.Equal(t, "https://192.168.1.100", d.ManagementURL)

	// An unchanged dashboard is not published again.
	env.srv.refreshDashboard()
	events := env.readEvents(t, "/v1/dashboard/events", "", func(v1.Event) bool { return true })
	assert.Len(t, events, 1)
}

func TestUnlock(t *testing.T) {
	env := newTestEnv(t, session.ModeDashboard, &session.State{})
	for password, want := range map[string]bool{"secret": true, "wrong": false} {
		_, body := env.do(t, http.MethodPost, "/v1/console/unlock", "", v1.UnlockRequest{Password: password})
		var resp v1.UnlockResponse
		require.NoError(t, json.Unmarshal(body, &resp))
		assert.Equal(t, want, resp.OK, password)
	}
}

func TestBrokerDropsSlowSubscribers(t *testing.T) {
	b := newBroker(10)
	_, sub := b.subscribe(0, eventTypes(v1.EventLog))
	for i := 0; i < subscriberBuffer+1; i++ {
		b.publish(v1.Event{Type: v1.EventLog, Line: "x"})
	}
	n := 0
	for range sub.ch {
		n++
	}
	assert.Equal(t, subscriberBuffer, n, "the stream of a slow subscriber is closed")
	past, _ := b.subscribe(0, eventTypes(v1.EventLog))
	assert.Len(t, past, 10, "the history is bounded")
}

func TestInstallStages(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	env.run = func(out engine.Output, _ *config.HarvesterConfig, opts engine.RunOptions) error {
		out.Println("INFO[0000] Starting elemental")
		out.Println("Detecting drives..")
		out.Println("Loading images. This may take a few minutes...")
		out.Println("Importing image archive 1/2: a.tar.zst...")
		out.Println("Imported a.tar.zst in 1 seconds.")
		return opts.OnInstalled(func() {})
	}
	token := env.lease(t, "test")
	resp, body := env.do(t, http.MethodPost, "/v1/install", token, nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))

	events := env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase == v1.InstallSucceeded
	})
	var stages []string
	var progress []int
	var rebootAt *time.Time
	for _, e := range events {
		if e.Type == v1.EventInstall && e.Install.Phase == v1.InstallRunning {
			stages = append(stages, e.Install.Stage)
			progress = append(progress, e.Install.Progress)
			if e.Install.RebootPending {
				rebootAt = e.Install.RebootAt
			}
		}
	}
	assert.Equal(t, engine.InstallStages, events[0].Install.Stages)
	assert.Contains(t, stages, "Loading images")
	assert.Contains(t, progress, 70, "importing half of the archives is half of the loading stage")
	assert.Equal(t, 100, events[len(events)-1].Install.Progress)
	require.NotNil(t, rebootAt, "a pending reboot has a time")
}

func TestWizard(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{AlreadyInstalled: true})
	env.run = func(_ engine.Output, _ *config.HarvesterConfig, opts engine.RunOptions) error {
		return opts.OnInstalled(func() {})
	}
	token := env.lease(t, "test")
	submit := func(step string, req v1.WizardSubmit) v1.WizardResult {
		resp, body := env.do(t, http.MethodPost, "/v1/wizard/steps/"+step, token, req)
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var result v1.WizardResult
		require.NoError(t, json.Unmarshal(body, &result))
		return result
	}

	_, body := env.do(t, http.MethodGet, "/v1/wizard", "", nil)
	var wizard v1.Wizard
	require.NoError(t, json.Unmarshal(body, &wizard))
	assert.Equal(t, session.StepMode, wizard.Steps[0].ID, "an installed node starts with the mode")

	resp, _ := env.do(t, http.MethodPost, "/v1/wizard/steps/mode", "", v1.WizardSubmit{})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "submitting needs the lease")

	assert.Equal(t, "Choose an installation mode", submit("mode", v1.WizardSubmit{Values: map[string]string{"mode": "upgrade"}}).Errors["mode"])
	assert.Equal(t, session.StepNetwork, submit("mode", v1.WizardSubmit{Values: map[string]string{"mode": "create"}}).Next)
	assert.Equal(t, config.ModeCreate, env.srv.cfg.Install.Mode)

	preview := submit("network", v1.WizardSubmit{Preview: true, Values: map[string]string{"method": "static"}})
	require.NotNil(t, preview.Step)
	assert.Contains(t, string(must(json.Marshal(preview.Step))), `"id":"address"`, "the static method shows the address")

	result := submit("network", v1.WizardSubmit{Values: map[string]string{"interfaces": "eth0", "method": "dhcp", "networkType": "IPv4"}})
	require.NotNil(t, result.Operation, "applying the network runs in the background")
	events := env.readEvents(t, "/v1/operations/"+result.Operation.ID+"/events", "", func(e v1.Event) bool {
		return e.Operation.Phase != v1.OperationRunning
	})
	op := events[len(events)-1].Operation
	require.Equal(t, v1.OperationSucceeded, op.Phase, op.Error)
	var done v1.WizardResult
	require.NoError(t, json.Unmarshal(op.Result, &done))
	assert.Equal(t, session.StepCluster, done.Next)
	assert.Equal(t, "node-generated", env.srv.cfg.Hostname, "the network page sets the hostname")
	assert.Equal(t, "eth0", env.srv.cfg.ManagementInterface.Interfaces[0].Name)

	resp, _ = env.do(t, http.MethodGet, "/v1/wizard/steps/serverUrl", "", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a join step does not apply to create")

	assert.Equal(t, v1.StepInstall, submit("confirm", v1.WizardSubmit{}).Next)
	env.readEvents(t, "/v1/install/events", "", func(e v1.Event) bool {
		return e.Type == v1.EventInstall && e.Install.Phase == v1.InstallSucceeded
	})
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
