package session

import (
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/util"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// Steps of the install wizard.
const (
	StepPreflight      = "preflight"
	StepMode           = "mode"
	StepRole           = "role"
	StepPassword       = "password"
	StepDisks          = "disks"
	StepWipeDisks      = "wipeDisks"
	StepNetwork        = "network"
	StepClusterNetwork = "clusterNetwork"
	StepHostname       = "hostname"
	StepDNS            = "dns"
	StepVIP            = "vip"
	StepServerURL      = "serverUrl"
	StepToken          = "token"
	StepNTP            = "ntp"
	StepProxy          = "proxy"
	StepSSHKeys        = "sshKeys"
	StepSSHD           = "sshd"
	StepConfigURL      = "configUrl"
	StepConfirm        = "confirm"
)

const (
	loginUser          = "rancher"
	defaultNTPServers  = "0.suse.pool.ntp.org"
	networkTypeIPv4    = "IPv4"
	networkTypeDual    = "IPv4,IPv6"
	dualStackWarning   = "WARNING: Dual-stack networking (IPv4,IPv6) is an experimental feature and may behave unexpectedly in production. Submit again to confirm."
	clusterNetworkNote = "Note: Defaults are pre-filled. For dual-stack, use comma-separated IPv4,IPv6 values (pod 10.52.0.0/16,fd52::/56; service 10.53.0.0/16,fd53::/112; DNS 10.53.0.10,fd53::a), with IPv4 first. DNS must be within the service CIDR; pod and service CIDRs must not overlap."
)

// WizardDeps are the host operations of the wizard. Tests replace them.
type WizardDeps struct {
	ListDisks     func() (all, installed []host.Disk, err error)
	ListNICs      func() ([]v1.NIC, error)
	NICHwAddr     func(name string) (string, error)
	DiskSizeBytes func(path string) (uint64, error)
	// CheckDiskSizes checks the installation and data disk sizes.
	CheckDiskSizes func(install config.Install) error
	// SuggestHostname fills in the hostname the DHCP server gave, if any.
	SuggestHostname func(cfg *config.HarvesterConfig)
	ApplyPassword   func(user, hash string) error
	// SetUpNetwork applies the management network and checks it works.
	SetUpNetwork   func(network config.Network, hostname string, ipv6Enabled bool) error
	UpdateDNS      func(servers []string, vlanID int) error
	VIPThroughDHCP func(iface, hwAddr string) (*host.VIPAddr, error)
	PingServerURL  func(url string) error
	CheckNTP       func(servers []string) error
	EnableNTP      func(servers []string) error
	FetchSSHKeys   func(url string) ([]string, error)
	Proxy          func() string
	SetProxy       func(proxy string) error
}

// DefaultWizardDeps returns the WizardDeps that act on the live system.
func DefaultWizardDeps() WizardDeps {
	return WizardDeps{
		ListDisks: host.ListDisks,
		ListNICs:  ListNICs,
		NICHwAddr: func(name string) (string, error) {
			iface := config.NetworkInterface{Name: name}
			if err := iface.FindNetworkInterfaceHwAddr(); err != nil {
				return "", err
			}
			return iface.HwAddr, nil
		},
		DiskSizeBytes:  util.GetDiskSizeBytes,
		CheckDiskSizes: checkDiskSizes,
		SuggestHostname: func(cfg *config.HarvesterConfig) {
			host.CheckDHCPHostname(cfg, false)
		},
		ApplyPassword: func(user, hash string) error {
			out, err := host.ApplyPassword(user, hash)
			if err != nil {
				return fmt.Errorf("%w: %s", err, out)
			}
			return nil
		},
		SetUpNetwork:   setUpNetwork,
		UpdateDNS:      host.UpdateDNSServersAndReloadNetConfig,
		VIPThroughDHCP: host.GetVIPThroughDHCP,
		PingServerURL:  host.ValidatePingServerURL,
		CheckNTP:       host.ValidateNTPServers,
		EnableNTP:      host.EnableNTPServers,
		FetchSSHKeys:   host.GetRemoteSSHKeys,
		Proxy:          func() string { return os.Getenv("HTTP_PROXY") },
		SetProxy:       setProxy,
	}
}

// checkDiskSizes checks the disk sizes like the console's disk page.
func checkDiskSizes(install config.Install) error {
	installDisk, dataDisk := install.Device, install.DataDisk
	switch {
	case install.Role == config.RoleWitness:
		return validate.DiskSize(installDisk, false)
	case dataDisk == "" || installDisk == dataDisk:
		return validate.DiskSize(installDisk, !install.SkipLonghornDefaultDisk)
	}
	if err := validate.DiskSize(installDisk, false); err != nil {
		return err
	}
	return validate.DataDiskSize(dataDisk)
}

// setUpNetwork applies the management network and checks that it works,
// like the console's network page.
func setUpNetwork(network config.Network, hostname string, ipv6Enabled bool) error {
	if err := host.ApplyNetworks(network, hostname, ipv6Enabled); err != nil {
		return fmt.Errorf("Configure network failed: %s", err) //nolint:staticcheck // shown to the user as is
	}
	if network.Method == config.NetworkMethodDHCP {
		if _, err := host.GetIPThroughDHCP(host.ManagementInterfaceName(network)); err != nil {
			return fmt.Errorf("Requesting IP through DHCP failed: %s", err) //nolint:staticcheck // shown to the user as is
		}
	}
	defaultRoute, err := host.CheckDefaultRoute()
	if err != nil {
		return fmt.Errorf("Failed to check default route: %s.", err) //nolint:staticcheck // shown to the user as is
	}
	if !defaultRoute && network.Method == config.NetworkMethodDHCP {
		return errors.New(engine.ErrMsgNoDefaultRoute) //nolint:staticcheck // shown to the user as is
	}
	// For dual-stack mode, verify the management bridge has acquired a
	// non-link-local IPv6 address (via SLAAC or DHCPv6) before proceeding.
	if ipv6Enabled {
		return host.CheckIPv6Address(config.MgmtInterfaceName, 15*time.Second, time.Second)
	}
	return nil
}

func setProxy(proxy string) error {
	if proxy == "" {
		if err := os.Unsetenv("HTTP_PROXY"); err != nil {
			return err
		}
		return os.Unsetenv("HTTPS_PROXY")
	}
	if err := os.Setenv("HTTP_PROXY", proxy); err != nil {
		return err
	}
	return os.Setenv("HTTPS_PROXY", proxy)
}

// Commit applies the values of a step to the config and the state.
type Commit func(cfg *config.HarvesterConfig, st *State)

// Submission is the result of submitting a step.
type Submission struct {
	// Errors are field errors by field ID; the key "" is an error of the
	// step. The other fields are unset when there are errors.
	Errors map[string]string
	// Run makes the changes of the step to the live system and returns the
	// change to the config, which the caller applies.
	Run func() (Commit, error)
	// Async is true when Run takes long and should run in the background.
	Async bool
}

func fieldError(field, msg string) *Submission {
	return &Submission{Errors: map[string]string{field: msg}}
}

func commitOnly(c Commit) *Submission {
	return &Submission{Run: func() (Commit, error) { return c, nil }}
}

// Wizard is the install wizard: which steps apply, their fields and how
// their values are checked and applied. It keeps the wizard state that is
// not in the config, such as the last checked NTP servers.
type Wizard struct {
	deps WizardDeps

	mu           sync.Mutex
	ntpChecked   *string
	sshKeyURL    string
	dualStackAck bool
	lastDataDisk string
}

// NewWizard returns a wizard with the host operations.
func NewWizard(deps WizardDeps) *Wizard {
	return &Wizard{deps: deps}
}

// Steps returns the steps that apply, in order.
func (w *Wizard) Steps(cfg *config.HarvesterConfig, st *State) []string {
	var steps []string
	if len(st.PreflightWarnings) > 0 && !st.AlreadyInstalled {
		steps = append(steps, StepPreflight)
	}
	steps = append(steps, StepMode)
	if cfg.Install.Mode == config.ModeJoin {
		steps = append(steps, StepRole)
	}
	if !st.AlreadyInstalled {
		steps = append(steps, StepPassword, StepDisks)
		if len(w.wipeDiskOptions(cfg)) > 0 {
			steps = append(steps, StepWipeDisks)
		}
		if st.InstallModeOnly {
			return append(steps, StepConfirm)
		}
	}
	steps = append(steps, StepNetwork)
	if cfg.Install.Mode == config.ModeCreate {
		steps = append(steps, StepClusterNetwork)
	}
	steps = append(steps, StepHostname, StepDNS)
	if cfg.Install.Mode == config.ModeJoin {
		steps = append(steps, StepServerURL)
	} else {
		steps = append(steps, StepVIP)
	}
	return append(steps, StepToken, StepNTP, StepProxy, StepSSHKeys, StepSSHD, StepConfigURL, StepConfirm)
}

// Next returns the step after the given one, or "" after the last.
func (w *Wizard) Next(cfg *config.HarvesterConfig, st *State, id string) string {
	steps := w.Steps(cfg, st)
	if i := slices.Index(steps, id); i >= 0 && i+1 < len(steps) {
		return steps[i+1]
	}
	return ""
}

// ErrUnknownStep is returned for a step that does not apply.
var ErrUnknownStep = errors.New("no such step for the current choices")

// Step returns a step with its fields and their current values.
func (w *Wizard) Step(cfg *config.HarvesterConfig, st *State, id string) (*v1.WizardStep, error) {
	if !slices.Contains(w.Steps(cfg, st), id) {
		return nil, ErrUnknownStep
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch id {
	case StepPreflight:
		return &v1.WizardStep{ID: id, Title: "Hardware Checks",
			Note: strings.Join(st.PreflightWarnings, "\n") + "\n\nSubmit to proceed anyway."}, nil
	case StepMode:
		return w.modeStep(cfg, st), nil
	case StepRole:
		return w.roleStep(cfg), nil
	case StepPassword:
		return &v1.WizardStep{ID: id, Title: "Password change: set the default login password", Fields: []v1.WizardField{
			{ID: "password", Label: "Password", Kind: v1.FieldPassword},
			{ID: "passwordConfirm", Label: "Confirm password", Kind: v1.FieldPassword},
		}}, nil
	case StepDisks:
		return w.disksStep(cfg)
	case StepWipeDisks:
		return w.wipeDisksStep(cfg), nil
	case StepNetwork:
		return w.networkStep(cfg)
	case StepClusterNetwork:
		return clusterNetworkStep(cfg), nil
	case StepHostname:
		hostname := cfg.Hostname
		if hostname == "" {
			suggested := config.NewHarvesterConfig()
			w.deps.SuggestHostname(suggested)
			hostname = suggested.Hostname
		}
		return &v1.WizardStep{ID: id, Title: "Configure hostname for this instance", Fields: []v1.WizardField{
			{ID: "hostname", Label: "HostName", Kind: v1.FieldText, Value: hostname},
		}}, nil
	case StepDNS:
		return &v1.WizardStep{ID: id, Title: "Configure DNS servers", Note: "Note: Use commas to separate DNS servers. Leave it blank to use the DNS servers from DHCP.",
			Fields: []v1.WizardField{
				{ID: "dnsServers", Label: "DNS Servers", Kind: v1.FieldText, Value: strings.Join(cfg.OS.DNSNameservers, ",")},
			}}, nil
	case StepVIP:
		return vipStep(cfg), nil
	case StepServerURL:
		return &v1.WizardStep{ID: id, Title: "Configure management address", Note: "Note: Input VIP/domain name of the management node",
			Fields: []v1.WizardField{{ID: "serverUrl", Label: "Management address", Kind: v1.FieldText, Value: cfg.ServerURL}}}, nil
	case StepToken:
		note := "Note: The token is used for adding nodes to the cluster"
		if cfg.Install.Mode == config.ModeJoin {
			note = "Note: Input the token of the existing cluster"
		}
		return &v1.WizardStep{ID: id, Title: "Configure cluster token", Note: note,
			Fields: []v1.WizardField{{ID: "token", Label: "Cluster token", Kind: v1.FieldPassword}}}, nil
	case StepNTP:
		value := strings.Join(cfg.OS.NTPServers, ",")
		if value == "" && w.ntpChecked == nil {
			value = defaultNTPServers
		}
		return &v1.WizardStep{ID: id, Title: "Configure NTP servers", Note: "Note: Use commas to separate NTP servers.",
			Fields: []v1.WizardField{{ID: "ntpServers", Label: "NTP Servers", Kind: v1.FieldText, Value: value}}}, nil
	case StepProxy:
		return &v1.WizardStep{ID: id, Title: "Optional: configure proxy", Note: `Note: In the form of "http://[[user][:pass]@]host[:port]/".`,
			Fields: []v1.WizardField{{ID: "proxy", Label: "Proxy address", Kind: v1.FieldText, Value: w.deps.Proxy()}}}, nil
	case StepSSHKeys:
		return &v1.WizardStep{ID: id, Title: "Optional: import SSH keys", Note: "For example: https://github.com/<username>.keys",
			Fields: []v1.WizardField{{ID: "sshKeyUrl", Label: "HTTP URL", Kind: v1.FieldText, Value: w.sshKeyURL}}}, nil
	case StepSSHD:
		return sshdStep(cfg), nil
	case StepConfigURL:
		return &v1.WizardStep{ID: id, Title: "Optional: remote Harvester config", Note: "Note: The config is fetched and merged before the install.",
			Fields: []v1.WizardField{{ID: "configUrl", Label: "HTTP URL", Kind: v1.FieldText, Value: cfg.Install.ConfigURL}}}, nil
	case StepConfirm:
		return confirmStep(cfg, st)
	}
	return nil, ErrUnknownStep
}

// Preview returns the step as it would be with the values, without
// checking or applying them.
func (w *Wizard) Preview(cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (*v1.WizardStep, error) {
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	draftState := *st
	switch id {
	case StepDisks:
		setDisks(draft, values)
	case StepNetwork:
		network, _, _ := parseNetwork(values, func(string) (string, error) { return "", nil })
		draft.ManagementInterface = network
	case StepVIP:
		draft.VipMode = values["vipMode"]
	}
	return w.Step(draft, &draftState, id)
}

// Submit checks the values of a step. It returns field errors, or how to
// apply the step.
func (w *Wizard) Submit(cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (*Submission, error) {
	if !slices.Contains(w.Steps(cfg, st), id) {
		return nil, ErrUnknownStep
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch id {
	case StepPreflight:
		return commitOnly(func(_ *config.HarvesterConfig, st *State) { st.PreflightAck = true }), nil
	case StepMode:
		return submitMode(st, values)
	case StepRole:
		return submitRole(values)
	case StepPassword:
		return w.submitPassword(values)
	case StepDisks:
		return w.submitDisks(cfg, values)
	case StepWipeDisks:
		return w.submitWipeDisks(cfg, values)
	case StepNetwork:
		return w.submitNetwork(cfg, values)
	case StepClusterNetwork:
		return submitClusterNetwork(cfg, values)
	case StepHostname:
		return submitHostname(values)
	case StepDNS:
		return w.submitDNS(cfg, values)
	case StepVIP:
		return w.submitVIP(cfg, values)
	case StepServerURL:
		return w.submitServerURL(values)
	case StepToken:
		return submitToken(values)
	case StepNTP:
		return w.submitNTP(values)
	case StepProxy:
		proxy := strings.TrimSpace(values["proxy"])
		return &Submission{Run: func() (Commit, error) {
			return func(*config.HarvesterConfig, *State) {}, w.deps.SetProxy(proxy)
		}}, nil
	case StepSSHKeys:
		return w.submitSSHKeys(cfg, values)
	case StepSSHD:
		return submitSSHD(values), nil
	case StepConfigURL:
		url := strings.TrimSpace(values["configUrl"])
		return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.ConfigURL = url }), nil
	case StepConfirm:
		return commitOnly(func(*config.HarvesterConfig, *State) {}), nil
	}
	return nil, ErrUnknownStep
}

func (w *Wizard) modeStep(cfg *config.HarvesterConfig, st *State) *v1.WizardStep {
	title := "Choose installation mode"
	options := []v1.WizardOption{
		{Value: config.ModeCreate, Text: "Create a new Harvester cluster"},
		{Value: config.ModeJoin, Text: "Join an existing Harvester cluster"},
	}
	if st.AlreadyInstalled {
		title = "Harvester already installed. Choose configuration mode"
	} else {
		options = append(options, v1.WizardOption{Value: config.ModeInstall, Text: "Install Harvester binaries only"})
	}
	value := cfg.Install.Mode
	if st.InstallModeOnly {
		value = config.ModeInstall
	}
	if value == "" {
		value = config.ModeCreate
	}
	return &v1.WizardStep{ID: StepMode, Title: title, Fields: []v1.WizardField{
		{ID: "mode", Label: "Mode", Kind: v1.FieldSelect, Value: value, Options: options},
	}}
}

func submitMode(st *State, values map[string]string) (*Submission, error) {
	mode := values["mode"]
	valid := []string{config.ModeCreate, config.ModeJoin}
	if !st.AlreadyInstalled {
		valid = append(valid, config.ModeInstall)
	}
	if !slices.Contains(valid, mode) {
		return fieldError("mode", "Choose an installation mode"), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, st *State) {
		cfg.Install.Mode = mode
		// reset the install-only flag so a change of mind restores the
		// full step list
		st.InstallModeOnly = mode == config.ModeInstall
		switch mode {
		case config.ModeCreate:
			cfg.Install.Role = config.RoleDefault
			cfg.ServerURL = ""
		case config.ModeInstall:
			cfg.Install.Role = config.RoleDefault
		}
	}), nil
}

var roleOptions = []v1.WizardOption{
	{Value: config.RoleDefault, Text: "Default Role (Management or Worker)"},
	{Value: config.RoleMgmt, Text: "Management Role"},
	{Value: config.RoleWitness, Text: "Witness Role"},
	{Value: config.RoleWorker, Text: "Worker Role"},
}

func (w *Wizard) roleStep(cfg *config.HarvesterConfig) *v1.WizardStep {
	value := cfg.Install.Role
	if value == "" {
		value = config.RoleDefault
	}
	return &v1.WizardStep{ID: StepRole, Title: "Choose installation role", Fields: []v1.WizardField{
		{ID: "role", Label: "Role", Kind: v1.FieldSelect, Value: value, Options: roleOptions},
	}}
}

func submitRole(values map[string]string) (*Submission, error) {
	role := values["role"]
	if !slices.ContainsFunc(roleOptions, func(o v1.WizardOption) bool { return o.Value == role }) {
		return fieldError("role", "Choose a role"), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.Role = role }), nil
}

func (w *Wizard) submitPassword(values map[string]string) (*Submission, error) {
	password := values["password"]
	if password == "" {
		return fieldError("password", "Password is required"), nil
	}
	if password != values["passwordConfirm"] {
		return fieldError("passwordConfirm", "Password mismatching"), nil
	}
	encrypted, err := util.GetEncryptedPasswd(password)
	if err != nil {
		return nil, err
	}
	return &Submission{Run: func() (Commit, error) {
		// The live system gets the password too, as in the console.
		if err := w.deps.ApplyPassword(loginUser, encrypted); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.Password = encrypted }, nil
	}}, nil
}

func (w *Wizard) diskOptions() ([]v1.WizardOption, error) {
	all, _, err := w.deps.ListDisks()
	if err != nil {
		return nil, err
	}
	options := make([]v1.WizardOption, 0, len(all))
	for _, d := range all {
		options = append(options, v1.WizardOption{Value: d.Path, Text: d.Text})
	}
	return options, nil
}

func (w *Wizard) disksStep(cfg *config.HarvesterConfig) (*v1.WizardStep, error) {
	options, err := w.diskOptions()
	if err != nil {
		return nil, err
	}
	install := cfg.Install
	if install.Device == "" && len(options) > 0 {
		install.Device = options[0].Value
	}
	if install.DataDisk == "" && !install.SkipLonghornDefaultDisk && install.Role != config.RoleWitness {
		install.DataDisk = RestoredDataDisk(w.lastDataDisk, install.Device)
	}
	page := DiskPageState(install, len(options))

	step := &v1.WizardStep{ID: StepDisks, Title: "Choose installation target and data disk. Device will be formatted", Note: page.Note}
	for _, field := range page.Fields {
		switch field {
		case DiskFieldInstallationDisk:
			step.Fields = append(step.Fields, v1.WizardField{ID: string(field), Label: "Installation disk", Kind: v1.FieldSelect,
				Value: install.Device, Options: options, Preview: true})
		case DiskFieldSkipLonghornDefaultDisk:
			step.Fields = append(step.Fields, v1.WizardField{ID: string(field), Label: "Longhorn default disk", Kind: v1.FieldSelect,
				Value: strconv.FormatBool(install.SkipLonghornDefaultDisk), Preview: true, Options: []v1.WizardOption{
					{Value: "false", Text: "Create default disk"},
					{Value: "true", Text: "Skip default disk"},
				}})
		case DiskFieldDataDisk:
			dataOptions := slices.Clone(options)
			for i := range dataOptions {
				if dataOptions[i].Value == install.Device {
					dataOptions[i].Text = fmt.Sprintf("Use the installation disk (%s)", dataOptions[i].Text)
				}
			}
			step.Fields = append(step.Fields, v1.WizardField{ID: string(field), Label: "Data disk", Kind: v1.FieldSelect,
				Value: install.DataDisk, Options: dataOptions, Preview: true})
		case DiskFieldPersistentSize:
			size := install.PersistentPartitionSize
			if size == "" {
				size = w.defaultPersistentSize(install.Device)
			}
			step.Fields = append(step.Fields, v1.WizardField{ID: string(field), Label: "Persistent size", Kind: v1.FieldText, Value: size})
		}
	}
	return step, nil
}

func (w *Wizard) defaultPersistentSize(dev string) string {
	bytes, err := w.deps.DiskSizeBytes(dev)
	if err != nil {
		return ""
	}
	size := util.ByteToGi(uint64(float64(bytes) * config.DefaultPersistentPercentageNum))
	if size < config.PersistentSizeMinGiB {
		size = config.PersistentSizeMinGiB
	}
	return fmt.Sprintf("%dGi", size)
}

// setDisks sets the disk choices in cfg, for a preview or a commit.
func setDisks(cfg *config.HarvesterConfig, values map[string]string) {
	cfg.Install.Device = values[string(DiskFieldInstallationDisk)]
	cfg.Install.SkipLonghornDefaultDisk = values[string(DiskFieldSkipLonghornDefaultDisk)] == "true"
	cfg.Install.DataDisk = values[string(DiskFieldDataDisk)]
	if cfg.Install.Role == config.RoleWitness || cfg.Install.SkipLonghornDefaultDisk {
		cfg.Install.DataDisk = ""
	}
}

func (w *Wizard) submitDisks(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	options, err := w.diskOptions()
	if err != nil {
		return nil, err
	}
	isDisk := func(path string) bool {
		return slices.ContainsFunc(options, func(o v1.WizardOption) bool { return o.Value == path })
	}
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	setDisks(draft, values)
	install := draft.Install
	if !isDisk(install.Device) {
		return fieldError(string(DiskFieldInstallationDisk), "Choose an installation disk"), nil
	}
	if install.DataDisk != "" && !isDisk(install.DataDisk) {
		return fieldError(string(DiskFieldDataDisk), "Choose a data disk"), nil
	}
	if install.DataDisk == "" && !install.SkipLonghornDefaultDisk && install.Role != config.RoleWitness {
		install.DataDisk = install.Device
	}
	if !cfg.SkipChecks {
		if err := w.deps.CheckDiskSizes(install); err != nil {
			return fieldError(string(DiskFieldInstallationDisk), err.Error()), nil
		}
	}
	persistentSize := ""
	if slices.Contains(DiskFields(install, len(options)), DiskFieldPersistentSize) {
		persistentSize = strings.TrimSpace(values[string(DiskFieldPersistentSize)])
		if RequiresPersistentSizeValidation(install) && (install.DataDisk == "" || install.DataDisk == install.Device) {
			diskSize, err := w.deps.DiskSizeBytes(install.Device)
			if err != nil {
				return nil, err
			}
			if _, err := util.ParsePartitionSize(diskSize, persistentSize, cfg.SkipChecks); err != nil {
				return fieldError(string(DiskFieldPersistentSize), err.Error()), nil
			}
		}
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		if cfg.Install.DataDisk != "" && install.DataDisk == "" {
			// Restored if the user leaves the witness role or skip.
			w.mu.Lock()
			w.lastDataDisk = cfg.Install.DataDisk
			w.mu.Unlock()
		}
		cfg.Install.Device = install.Device
		cfg.Install.DataDisk = install.DataDisk
		cfg.Install.SkipLonghornDefaultDisk = install.SkipLonghornDefaultDisk
		cfg.Install.PersistentPartitionSize = persistentSize
		// Wiping the chosen disks is not allowed.
		cfg.Install.WipeDisksList = slices.DeleteFunc(slices.Clone(cfg.Install.WipeDisksList), func(d string) bool {
			return d == install.Device || d == install.DataDisk
		})
	}), nil
}

// wipeDiskOptions returns the disks with a Harvester installation other
// than the installation and data disks.
func (w *Wizard) wipeDiskOptions(cfg *config.HarvesterConfig) []v1.WizardOption {
	_, installed, err := w.deps.ListDisks()
	if err != nil {
		return nil
	}
	var options []v1.WizardOption
	for _, d := range installed {
		if d.Path != cfg.Install.Device && d.Path != cfg.Install.DataDisk {
			options = append(options, v1.WizardOption{Value: d.Path, Text: d.Text})
		}
	}
	return options
}

func (w *Wizard) wipeDisksStep(cfg *config.HarvesterConfig) *v1.WizardStep {
	return &v1.WizardStep{ID: StepWipeDisks, Title: "Wipe disks",
		Note: "Note: These disks hold an earlier Harvester installation. Selected disks are wiped.",
		Fields: []v1.WizardField{{ID: "wipeDisks", Label: "Wipe Disks", Kind: v1.FieldMultiSelect,
			Value: strings.Join(cfg.Install.WipeDisksList, ","), Options: w.wipeDiskOptions(cfg)}},
	}
}

func (w *Wizard) submitWipeDisks(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	selected := splitList(values["wipeDisks"])
	options := w.wipeDiskOptions(cfg)
	for _, d := range selected {
		if !slices.ContainsFunc(options, func(o v1.WizardOption) bool { return o.Value == d }) {
			return fieldError("wipeDisks", fmt.Sprintf("%s can't be wiped", d)), nil
		}
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.WipeDisksList = selected }), nil
}

var bondModes = []string{
	config.BondModeBalanceRR, config.BondModeActiveBackup, config.BondModeBalnaceXOR, config.BondModeBroadcast,
	config.BondModeIEEE802_3ad, config.BondModeBalanceTLB, config.BondModeBalanceALB,
}

func (w *Wizard) networkStep(cfg *config.HarvesterConfig) (*v1.WizardStep, error) {
	nics, err := w.deps.ListNICs()
	if err != nil {
		return nil, err
	}
	nicOptions := make([]v1.WizardOption, 0, len(nics))
	for _, nic := range nics {
		nicOptions = append(nicOptions, v1.WizardOption{Value: nic.Name, Text: fmt.Sprintf("%s(%s, %s)", nic.Name, nic.HwAddr, nic.State)})
	}
	network := cfg.ManagementInterface
	names := make([]string, 0, len(network.Interfaces))
	for _, iface := range network.Interfaces {
		names = append(names, iface.Name)
	}
	bondMode := network.BondOptions["mode"]
	if bondMode == "" {
		bondMode = config.BondModeActiveBackup
	}
	method := network.Method
	if method == "" {
		method = config.NetworkMethodDHCP
	}
	vlan := ""
	if network.VlanID != 0 {
		vlan = strconv.Itoa(network.VlanID)
	}
	networkType := networkTypeIPv4
	if cfg.Install.IsIPv6Enabled() {
		networkType = networkTypeDual
	}
	bondOptions := make([]v1.WizardOption, 0, len(bondModes))
	for _, m := range bondModes {
		bondOptions = append(bondOptions, v1.WizardOption{Value: m, Text: m})
	}

	fields := []v1.WizardField{
		{ID: "interfaces", Label: "Management NIC", Kind: v1.FieldMultiSelect, Value: strings.Join(names, ","), Options: nicOptions},
		{ID: "vlanId", Label: "VLAN ID (optional)", Kind: v1.FieldText, Value: vlan},
		{ID: "bondMode", Label: "Bond Mode", Kind: v1.FieldSelect, Value: bondMode, Options: bondOptions},
		{ID: "method", Label: "IPv4 Method", Kind: v1.FieldSelect, Value: method, Preview: true, Options: []v1.WizardOption{
			{Value: config.NetworkMethodDHCP, Text: "Automatic (DHCP)"},
			{Value: config.NetworkMethodStatic, Text: "Static"},
		}},
	}
	if method == config.NetworkMethodStatic {
		mtu := ""
		if network.MTU != 0 {
			mtu = strconv.Itoa(network.MTU)
		}
		fields = append(fields,
			v1.WizardField{ID: "address", Label: "IPv4 Address", Kind: v1.FieldText, Value: network.IP},
			v1.WizardField{ID: "mask", Label: "IPv4 Mask", Kind: v1.FieldText, Value: network.SubnetMask},
			v1.WizardField{ID: "gateway", Label: "Gateway", Kind: v1.FieldText, Value: network.Gateway},
			v1.WizardField{ID: "mtu", Label: "MTU (optional)", Kind: v1.FieldText, Value: mtu},
		)
	}
	fields = append(fields, v1.WizardField{ID: "networkType", Label: "Network type", Kind: v1.FieldSelect, Value: networkType,
		Options: []v1.WizardOption{{Value: networkTypeIPv4, Text: "IPv4 only"}, {Value: networkTypeDual, Text: "Dual-stack (IPv4,IPv6)"}}})
	return &v1.WizardStep{ID: StepNetwork, Title: "Configure network", Fields: fields,
		Note: "Note: Select one or more NICs for the management network; more than one NIC forms a bond."}, nil
}

// parseNetwork reads the management network from the values. It returns
// the network, the field errors and the network type.
func parseNetwork(values map[string]string, hwAddr func(string) (string, error)) (config.Network, map[string]string, string) {
	errs := map[string]string{}
	network := config.Network{
		DefaultRoute: true,
		Method:       values["method"],
		BondOptions:  map[string]string{"mode": values["bondMode"], "miimon": "100"},
	}
	if network.BondOptions["mode"] == "" {
		network.BondOptions["mode"] = config.BondModeActiveBackup
	}
	for _, name := range splitList(values["interfaces"]) {
		mac, err := hwAddr(name)
		if err != nil {
			errs["interfaces"] = err.Error()
		}
		network.Interfaces = append(network.Interfaces, config.NetworkInterface{Name: name, HwAddr: mac})
	}
	if vlan := strings.TrimSpace(values["vlanId"]); vlan != "" {
		id, err := strconv.Atoi(vlan)
		// 0 is unset
		if err != nil || id < 0 || id > 4094 {
			errs["vlanId"] = validate.ErrMsgVLANShouldBeANumberInRange
		}
		network.VlanID = id
	}
	if network.Method == config.NetworkMethodStatic {
		address := strings.TrimSpace(values["address"])
		if err := validate.RequiredString("address", address); err != nil {
			errs["address"] = err.Error()
		} else if ip, ipNet, err := net.ParseCIDR(address); err == nil {
			network.IP = ip.String()
			m := ipNet.Mask
			network.SubnetMask = fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3])
		} else if ip := net.ParseIP(address); ip != nil {
			network.IP = ip.String()
		} else {
			errs["address"] = fmt.Sprintf("%s is not a valid IP address", address)
		}
		if network.SubnetMask == "" {
			mask := strings.TrimSpace(values["mask"])
			if err := validate.RequiredString("mask", mask); err != nil {
				errs["mask"] = err.Error()
			} else if m, err := validate.ParseMask(mask); err != nil {
				errs["mask"] = err.Error()
			} else {
				network.SubnetMask = fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3])
			}
		}
		gateway := strings.TrimSpace(values["gateway"])
		if err := validate.RequiredString("gateway", gateway); err != nil {
			errs["gateway"] = err.Error()
		} else if err := validate.IP(gateway); err != nil {
			errs["gateway"] = err.Error()
		}
		network.Gateway = gateway
		if mtu := strings.TrimSpace(values["mtu"]); mtu != "" {
			n, err := strconv.Atoi(mtu)
			if err != nil {
				errs["mtu"] = "MTU should be a number."
			} else if err := validate.MTU(n); err != nil {
				errs["mtu"] = err.Error()
			}
			network.MTU = n
		}
	}
	return network, errs, values["networkType"]
}

func (w *Wizard) submitNetwork(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	nics, err := w.deps.ListNICs()
	if err != nil {
		return nil, err
	}
	network, errs, networkType := parseNetwork(values, w.deps.NICHwAddr)
	if len(network.Interfaces) == 0 {
		errs["interfaces"] = "Must select at least one interface"
	}
	for _, iface := range network.Interfaces {
		i := slices.IndexFunc(nics, func(n v1.NIC) bool { return n.Name == iface.Name })
		switch {
		case i < 0 || nics[i].State == v1.NICStateNotFound:
			errs["interfaces"] = fmt.Sprintf("NIC %s not found", iface.Name)
		case nics[i].State == v1.NICStateDown:
			errs["interfaces"] = fmt.Sprintf("NIC %s is down", iface.Name)
		case nics[i].State == v1.NICStateLowerDown:
			errs["interfaces"] = fmt.Sprintf("NIC %s is down\nNetwork cable isn't plugged in", iface.Name)
		}
	}
	if network.Method != config.NetworkMethodDHCP && network.Method != config.NetworkMethodStatic {
		errs["method"] = "Choose an IPv4 method"
	}
	if networkType != networkTypeIPv4 && networkType != networkTypeDual {
		errs["networkType"] = "Choose a network type"
	}
	if len(errs) > 0 {
		return &Submission{Errors: errs}, nil
	}
	ipv6 := networkType == networkTypeDual
	if ipv6 && !w.dualStackAck {
		w.dualStackAck = true
		return fieldError("networkType", dualStackWarning), nil
	}
	w.dualStackAck = false
	families := []string{config.IPFamilyIPv4}
	if ipv6 {
		families = []string{config.IPFamilyIPv4, config.IPFamilyIPv6}
	}
	hostname := cfg.Hostname
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := w.deps.SetUpNetwork(network, hostname, ipv6); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) {
			if !slices.Equal(cfg.Install.IPFamilies, families) {
				// Defaults of the cluster network depend on the IP family.
				cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS = "", "", ""
			}
			cfg.ManagementInterface = network
			cfg.Install.IPFamilies = families
		}, nil
	}}, nil
}

func clusterNetworkStep(cfg *config.HarvesterConfig) *v1.WizardStep {
	pod, service, dns := cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS
	ipv6 := cfg.Install.IsIPv6Enabled()
	if pod == "" {
		pod = config.DefaultPodCIDR
		if ipv6 {
			pod = config.DefaultDualStackPodCIDR
		}
	}
	if service == "" {
		service = config.DefaultServiceCIDR
		if ipv6 {
			service = config.DefaultDualStackServiceCIDR
		}
	}
	if dns == "" {
		dns = config.DefaultClusterDNS
		if ipv6 {
			dns = config.DefaultDualStackClusterDNS
		}
	}
	return &v1.WizardStep{ID: StepClusterNetwork, Title: "Configure cluster network", Note: clusterNetworkNote, Fields: []v1.WizardField{
		{ID: "podCIDR", Label: "Pod CIDR", Kind: v1.FieldText, Value: pod},
		{ID: "serviceCIDR", Label: "Service CIDR", Kind: v1.FieldText, Value: service},
		{ID: "clusterDNS", Label: "Cluster DNS IP", Kind: v1.FieldText, Value: dns},
	}}
}

func submitClusterNetwork(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	ipv6 := cfg.Install.IsIPv6Enabled()
	pod := strings.TrimSpace(values["podCIDR"])
	service := strings.TrimSpace(values["serviceCIDR"])
	dns := strings.TrimSpace(values["clusterDNS"])
	if err := util.ValidateCIDR(pod); err != nil {
		return fieldError("podCIDR", fmt.Sprintf("Invalid pod CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRMatchesIPFamilies(pod, ipv6); err != nil {
		return fieldError("podCIDR", fmt.Sprintf("Invalid pod CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDR(service); err != nil {
		return fieldError("serviceCIDR", fmt.Sprintf("Invalid service CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRMatchesIPFamilies(service, ipv6); err != nil {
		return fieldError("serviceCIDR", fmt.Sprintf("Invalid service CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRConsistency(pod, service); err != nil {
		return fieldError("serviceCIDR", err.Error()), nil
	}
	if err := util.ValidateDNSIP(dns, service); err != nil {
		return fieldError("clusterDNS", err.Error()), nil
	}
	if err := util.ValidateDNSMatchesIPFamilies(dns, ipv6); err != nil {
		return fieldError("clusterDNS", err.Error()), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS = pod, service, dns
	}), nil
}

func submitHostname(values map[string]string) (*Submission, error) {
	hostname := values["hostname"]
	if hostname == "" {
		return fieldError("hostname", "Must specify hostname."), nil
	}
	if errs := validation.IsDNS1123Subdomain(hostname); len(errs) > 0 {
		return fieldError("hostname", "Invalid hostname. A lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.'."), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Hostname = hostname }), nil
}

func (w *Wizard) submitDNS(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	servers := strings.TrimSpace(values["dnsServers"])
	if cfg.ManagementInterface.Method == config.NetworkMethodStatic && servers == "" {
		return fieldError("dnsServers", "DNS servers are required for static IP address"), nil
	}
	if servers == "" {
		return commitOnly(func(*config.HarvesterConfig, *State) {}), nil
	}
	list := strings.Split(servers, ",")
	if err := validate.IPList(list); err != nil {
		return fieldError("dnsServers", err.Error()), nil
	}
	vlan := cfg.ManagementInterface.VlanID
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := w.deps.UpdateDNS(list, vlan); err != nil {
			return nil, fmt.Errorf("Failed to update DNS servers: %v.", err) //nolint:staticcheck // shown to the user as is
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.DNSNameservers = list }, nil
	}}, nil
}

func vipStep(cfg *config.HarvesterConfig) *v1.WizardStep {
	mode := cfg.VipMode
	if mode == "" {
		mode = config.NetworkMethodDHCP
	}
	fields := []v1.WizardField{
		{ID: "vipMode", Label: "VIP Mode", Kind: v1.FieldSelect, Value: mode, Preview: true, Options: []v1.WizardOption{
			{Value: config.NetworkMethodDHCP, Text: "DHCP"},
			{Value: config.NetworkMethodStatic, Text: "Static"},
		}},
	}
	note := ""
	if mode == config.NetworkMethodDHCP {
		fields = append(fields, v1.WizardField{ID: "vipHwAddr", Label: "MAC Address", Kind: v1.FieldText, Value: cfg.VipHwAddr})
		note = "Note: Optionally, the MAC address of the VIP. A random one is used if empty."
		if cfg.Vip != "" && cfg.VipMode == config.NetworkMethodDHCP {
			note = fmt.Sprintf("VIP %s was obtained through DHCP. %s", cfg.Vip, note)
		}
	} else {
		fields = append(fields, v1.WizardField{ID: "vip", Label: "VIP", Kind: v1.FieldText, Value: cfg.Vip})
	}
	return &v1.WizardStep{ID: StepVIP, Title: "Configure VIP", Note: note, Fields: fields}
}

func (w *Wizard) submitVIP(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	switch values["vipMode"] {
	case config.NetworkMethodDHCP:
		hwAddr := strings.TrimSpace(values["vipHwAddr"])
		if hwAddr != "" {
			if _, err := net.ParseMAC(hwAddr); err != nil {
				return fieldError("vipHwAddr", fmt.Sprintf("Invalid MAC address: %s", hwAddr)), nil
			}
		}
		iface := host.ManagementInterfaceName(cfg.ManagementInterface)
		return &Submission{Async: true, Run: func() (Commit, error) {
			vip, err := w.deps.VIPThroughDHCP(iface, hwAddr)
			if err != nil {
				return nil, err
			}
			return func(cfg *config.HarvesterConfig, _ *State) {
				cfg.Vip, cfg.VipHwAddr, cfg.VipMode = vip.IPv4Addr, vip.HwAddr, config.NetworkMethodDHCP
			}, nil
		}}, nil
	case config.NetworkMethodStatic:
		vip := strings.TrimSpace(values["vip"])
		if net.ParseIP(vip) == nil {
			return fieldError("vip", fmt.Sprintf("Invalid VIP: %s", vip)), nil
		}
		if vip == cfg.ManagementInterface.IP {
			return fieldError("vip", "VIP must not be the same as management NIC's IP"), nil
		}
		return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
			cfg.Vip, cfg.VipHwAddr, cfg.VipMode = vip, "", config.NetworkMethodStatic
		}), nil
	}
	return fieldError("vipMode", "Choose a VIP mode"), nil
}

func (w *Wizard) submitServerURL(values map[string]string) (*Submission, error) {
	address := values["serverUrl"]
	if address == "" {
		return fieldError("serverUrl", "Management address is required"), nil
	}
	formatted, err := validate.ServerURL(address)
	if err != nil {
		return fieldError("serverUrl", err.Error()), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := w.deps.PingServerURL(formatted + "/ping"); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.ServerURL = formatted }, nil
	}}, nil
}

func submitToken(values map[string]string) (*Submission, error) {
	token := values["token"]
	if token == "" {
		return fieldError("token", "Cluster token is required"), nil
	}
	if err := validate.Token(token); err != nil {
		return fieldError("token", err.Error()), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Token = token }), nil
}

func (w *Wizard) submitNTP(values map[string]string) (*Submission, error) {
	servers := values["ntpServers"]
	list := splitList(servers)
	commit := func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.NTPServers = list }
	// When the servers can't be reached and the user submits them again,
	// continue with them.
	if w.ntpChecked != nil && *w.ntpChecked == servers {
		return commitOnly(commit), nil
	}
	if strings.TrimSpace(servers) != servers {
		return fieldError("ntpServers", "There is space in input."), nil
	}
	checked := servers
	w.ntpChecked = &checked
	if servers == "" {
		return fieldError("ntpServers", "Empty NTP Server is not recommended. Submit again to use current configuration anyway."), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := w.deps.CheckNTP(list); err != nil {
			return nil, fmt.Errorf("Failed to reach NTP servers: %v. Submit again to use current configuration anyway, or change the value to revalidate.", err) //nolint:staticcheck // shown to the user as is
		}
		if err := w.deps.EnableNTP(list); err != nil {
			return nil, fmt.Errorf("Failed to enable NTP servers: %v. Submit again to proceed.", err) //nolint:staticcheck // shown to the user as is
		}
		return commit, nil
	}}, nil
}

func (w *Wizard) submitSSHKeys(cfg *config.HarvesterConfig, values map[string]string) (*Submission, error) {
	url := strings.TrimSpace(values["sshKeyUrl"])
	commit := func(keys []string) Commit {
		return func(cfg *config.HarvesterConfig, _ *State) {
			cfg.SSHAuthorizedKeys = keys
			// Password authentication can only be disabled with keys.
			if len(keys) == 0 {
				cfg.OS.SSHD.DisablePasswordAuth = false
			}
		}
	}
	if url == "" {
		w.sshKeyURL = ""
		return commitOnly(commit([]string{})), nil
	}
	if url == w.sshKeyURL && len(cfg.SSHAuthorizedKeys) > 0 {
		return commitOnly(commit(cfg.SSHAuthorizedKeys)), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		keys, err := w.deps.FetchSSHKeys(url)
		if err != nil {
			return nil, err
		}
		w.mu.Lock()
		w.sshKeyURL = url
		w.mu.Unlock()
		return commit(keys), nil
	}}, nil
}

// enabledOptions are the choices of an on/off select field.
var enabledOptions = []v1.WizardOption{{Value: "true", Text: "Enabled"}, {Value: "false", Text: "Disabled"}}

// sshdStep configures the SSH server of the installed node (os.sshd).
// Password authentication can only be turned off when SSH keys were
// imported in the step before; otherwise nobody could log in over SSH.
func sshdStep(cfg *config.HarvesterConfig) *v1.WizardStep {
	fields := []v1.WizardField{
		{ID: "sftp", Label: "SFTP", Kind: v1.FieldSelect, Value: strconv.FormatBool(cfg.OS.SSHD.SFTP), Options: enabledOptions},
	}
	note := "Note: SFTP lets SSH clients copy files to and from the node."
	if len(cfg.SSHAuthorizedKeys) > 0 {
		fields = append(fields, v1.WizardField{ID: "passwordAuth", Label: "Password login", Kind: v1.FieldSelect,
			Value: strconv.FormatBool(!cfg.OS.SSHD.DisablePasswordAuth), Options: enabledOptions})
		note += " Disable password login to allow only the imported SSH keys."
	}
	return &v1.WizardStep{ID: StepSSHD, Title: "Optional: configure the SSH server", Note: note, Fields: fields}
}

func submitSSHD(values map[string]string) *Submission {
	sftp := values["sftp"] == "true"
	passwordAuth := values["passwordAuth"] != "false"
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		cfg.OS.SSHD.SFTP = sftp
		cfg.OS.SSHD.DisablePasswordAuth = len(cfg.SSHAuthorizedKeys) > 0 && !passwordAuth
	})
}

func confirmStep(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	installBytes, err := config.PrintInstall(*cfg)
	if err != nil {
		return nil, err
	}
	options := fmt.Sprintf("install mode: %v\n", cfg.Install.Mode)
	if !st.InstallModeOnly {
		options += fmt.Sprintf("install role: %v\n", cfg.Install.Role)
	}
	options += fmt.Sprintf("hostname: %v\n", cfg.OS.Hostname)
	if len(cfg.OS.DNSNameservers) > 0 {
		options += fmt.Sprintf("dns servers: %v\n", strings.Join(cfg.OS.DNSNameservers, ","))
	}
	if len(cfg.OS.NTPServers) > 0 {
		options += fmt.Sprintf("ntp servers: %v\n", strings.Join(cfg.OS.NTPServers, ","))
	}
	if proxy := os.Getenv("HTTP_PROXY"); proxy != "" {
		options += fmt.Sprintf("proxy address: %v\n", proxy)
	}
	if cfg.OS.SSHD.SFTP {
		options += "SFTP: enabled\n"
	}
	if cfg.OS.SSHD.DisablePasswordAuth {
		options += "disable SSH password auth: yes\n"
	}
	options += string(installBytes)
	switch {
	case st.AlreadyInstalled:
		options += "\nHarvester is already installed. It will be configured with the above configuration. Continue?"
	case st.InstallModeOnly:
		options += "\nHarvester will be copied to local disk. No configuration will be performed. Continue?"
	default:
		options += "\nYour disk will be formatted and Harvester will be installed with the above configuration. Continue?"
	}
	return &v1.WizardStep{ID: StepConfirm, Title: "Confirm installation options", Note: options}, nil
}

func splitList(s string) []string {
	var list []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			list = append(list, item)
		}
	}
	return list
}

// ListNICs lists the network interfaces that can be used for the
// management network, with their state.
func ListNICs() ([]v1.NIC, error) {
	links, err := host.GetNICs()
	if err != nil {
		return nil, err
	}
	nics := make([]v1.NIC, 0, len(links))
	for _, l := range links {
		name := l.Attrs().Name
		nics = append(nics, v1.NIC{
			Name:   name,
			HwAddr: l.Attrs().HardwareAddr.String(),
			State:  nicState(host.GetNICState(name)),
		})
	}
	return nics, nil
}

func nicState(state int) string {
	switch state {
	case host.NICStateUP:
		return v1.NICStateUp
	case host.NICStateDown:
		return v1.NICStateDown
	case host.NICStateLowerDown:
		return v1.NICStateLowerDown
	}
	return v1.NICStateNotFound
}
