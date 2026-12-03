package session

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
)

const gib = 1 << 30

type fakeHost struct {
	installed   []host.Disk
	ntpErr      error
	networkErr  error
	appliedPass string
	network     *config.Network
}

func (f *fakeHost) deps() WizardDeps {
	return WizardDeps{
		ListDisks: func() ([]host.Disk, []host.Disk, error) {
			return []host.Disk{{Path: "/dev/vda", Text: "vda 500G"}, {Path: "/dev/vdb", Text: "vdb 500G"}}, f.installed, nil
		},
		ListNICs: func() ([]v1.NIC, error) {
			return []v1.NIC{
				{Name: "eth0", HwAddr: "52:54:00:00:00:01", State: v1.NICStateUp},
				{Name: "eth1", HwAddr: "52:54:00:00:00:02", State: v1.NICStateLowerDown},
			}, nil
		},
		NICHwAddr:       func(string) (string, error) { return "52:54:00:00:00:01", nil },
		DiskSizeBytes:   func(string) (uint64, error) { return 500 * gib, nil },
		CheckDiskSizes:  func(config.Install) error { return nil },
		SuggestHostname: func(cfg *config.HarvesterConfig) { cfg.Hostname = "from-dhcp" },
		ApplyPassword: func(_, hash string) error {
			f.appliedPass = hash
			return nil
		},
		SetUpNetwork: func(network config.Network, _ string, _ bool) error {
			f.network = &network
			return f.networkErr
		},
		UpdateDNS: func([]string, int) error { return nil },
		VIPThroughDHCP: func(string, string) (*host.VIPAddr, error) {
			return &host.VIPAddr{IPv4Addr: "10.0.0.100", HwAddr: "52:54:00:00:00:99"}, nil
		},
		PingServerURL: func(string) error { return nil },
		CheckNTP:      func([]string) error { return f.ntpErr },
		EnableNTP:     func([]string) error { return nil },
		FetchSSHKeys:  func(string) ([]string, error) { return []string{"ssh-ed25519 AAAA test"}, nil },
		Proxy:         func() string { return "" },
		SetProxy:      func(string) error { return nil },
	}
}

// submit submits a step and applies it, as the server does.
func submit(t *testing.T, w *Wizard, cfg *config.HarvesterConfig, st *State, id string, values map[string]string) map[string]string {
	t.Helper()
	sub, err := w.Submit(cfg, st, id, values)
	require.NoError(t, err)
	if len(sub.Errors) > 0 {
		return sub.Errors
	}
	commit, err := sub.Run()
	if err != nil {
		return map[string]string{"": err.Error()}
	}
	commit(cfg, st)
	return nil
}

func TestSteps(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	testCases := []struct {
		name  string
		mode  string
		state State
		want  []string
	}{
		{
			name:  "create with preflight warnings",
			mode:  config.ModeCreate,
			state: State{PreflightWarnings: []string{"low memory"}},
			want: []string{StepPreflight, StepMode, StepPassword, StepDisks, StepNetwork, StepClusterNetwork, StepHostname, StepDNS,
				StepVIP, StepToken, StepNTP, StepProxy, StepSSHKeys, StepSSHD, StepConfigURL, StepConfirm},
		},
		{
			name: "join",
			mode: config.ModeJoin,
			want: []string{StepMode, StepRole, StepPassword, StepDisks, StepNetwork, StepHostname, StepDNS,
				StepServerURL, StepToken, StepNTP, StepProxy, StepSSHKeys, StepSSHD, StepConfigURL, StepConfirm},
		},
		{
			name:  "install binaries only",
			mode:  config.ModeInstall,
			state: State{InstallModeOnly: true},
			want:  []string{StepMode, StepPassword, StepDisks, StepConfirm},
		},
		{
			name:  "already installed skips the password and disks, and the preflight checks",
			mode:  config.ModeCreate,
			state: State{AlreadyInstalled: true, PreflightWarnings: []string{"low memory"}},
			want: []string{StepMode, StepNetwork, StepClusterNetwork, StepHostname, StepDNS,
				StepVIP, StepToken, StepNTP, StepProxy, StepSSHKeys, StepSSHD, StepConfigURL, StepConfirm},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.NewHarvesterConfig()
			cfg.Install.Mode = tc.mode
			assert.Equal(t, tc.want, w.Steps(cfg, &tc.state))
		})
	}
}

func TestWipeDisksStep(t *testing.T) {
	f := &fakeHost{installed: []host.Disk{{Path: "/dev/vdb", Text: "vdb 500G"}}}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	cfg.Install.Device = "/dev/vda"
	st := &State{}
	assert.Contains(t, w.Steps(cfg, st), StepWipeDisks)

	assert.Equal(t, "/dev/vdx can't be wiped", submit(t, w, cfg, st, StepWipeDisks, map[string]string{"wipeDisks": "/dev/vdx"})["wipeDisks"])
	require.Nil(t, submit(t, w, cfg, st, StepWipeDisks, map[string]string{"wipeDisks": "/dev/vdb"}))
	assert.Equal(t, []string{"/dev/vdb"}, cfg.Install.WipeDisksList)

	cfg.Install.Device = "/dev/vdb"
	assert.NotContains(t, w.Steps(cfg, st), StepWipeDisks, "the installation disk is not offered for wiping")
}

func TestModeAndPassword(t *testing.T) {
	f := &fakeHost{}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	st := &State{}

	step, err := w.Step(cfg, st, StepMode)
	require.NoError(t, err)
	assert.Equal(t, config.ModeCreate, step.Fields[0].Value, "create is the default")
	assert.Len(t, step.Fields[0].Options, 3)

	require.Nil(t, submit(t, w, cfg, st, StepMode, map[string]string{"mode": config.ModeInstall}))
	assert.True(t, st.InstallModeOnly)
	require.Nil(t, submit(t, w, cfg, st, StepMode, map[string]string{"mode": config.ModeCreate}))
	assert.False(t, st.InstallModeOnly, "changing the mode resets install-only")
	assert.Equal(t, config.RoleDefault, cfg.Install.Role)

	assert.Equal(t, "Password is required", submit(t, w, cfg, st, StepPassword, map[string]string{})["password"])
	assert.Equal(t, "Password mismatching", submit(t, w, cfg, st, StepPassword,
		map[string]string{"password": "a", "passwordConfirm": "b"})["passwordConfirm"])
	require.Nil(t, submit(t, w, cfg, st, StepPassword, map[string]string{"password": "secret", "passwordConfirm": "secret"}))
	assert.NotEmpty(t, cfg.OS.Password)
	assert.NotEqual(t, "secret", cfg.OS.Password, "the password is stored encrypted")
	assert.Equal(t, cfg.OS.Password, f.appliedPass, "the live system gets the password")
}

func TestDisks(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := w.Step(cfg, st, StepDisks)
	require.NoError(t, err)
	ids := fieldIDs(step)
	assert.Equal(t, []string{"installationDisk", "skipLonghornDefaultDisk", "dataDisk", "persistentSize"}, ids)
	assert.Equal(t, "/dev/vda", step.Fields[0].Value, "the first disk is the default")
	assert.Equal(t, "Use the installation disk (vda 500G)", step.Fields[2].Options[0].Text)
	assert.Equal(t, "150Gi", step.Fields[3].Value)

	preview, err := w.Preview(cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "skipLonghornDefaultDisk": "true"})
	require.NoError(t, err)
	assert.Equal(t, []string{"installationDisk", "skipLonghornDefaultDisk"}, fieldIDs(preview), "skipping hides the data disk")
	assert.Equal(t, DiskNoteSkipLonghorn, preview.Note)

	errs := submit(t, w, cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "dataDisk": "/dev/vda", "persistentSize": "1Gi"})
	assert.Contains(t, errs["persistentSize"], "too small")

	require.Nil(t, submit(t, w, cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "dataDisk": "/dev/vdb"}))
	assert.Equal(t, "/dev/vdb", cfg.Install.DataDisk)
	assert.Empty(t, cfg.Install.PersistentPartitionSize, "a separate data disk has no persistent size field")
}

func TestNetwork(t *testing.T) {
	f := &fakeHost{}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	errs := submit(t, w, cfg, st, StepNetwork, map[string]string{"method": "dhcp", "networkType": networkTypeIPv4})
	assert.Equal(t, "Must select at least one interface", errs["interfaces"])
	errs = submit(t, w, cfg, st, StepNetwork, map[string]string{"interfaces": "eth1", "method": "dhcp", "networkType": networkTypeIPv4})
	assert.Contains(t, errs["interfaces"], "Network cable isn't plugged in")

	static := map[string]string{"interfaces": "eth0", "vlanId": "5000", "method": "static", "address": "10.0.0.5", "gateway": "x", "networkType": networkTypeIPv4}
	errs = submit(t, w, cfg, st, StepNetwork, static)
	assert.Contains(t, errs, "vlanId")
	assert.Contains(t, errs, "mask")
	assert.Contains(t, errs, "gateway")

	static = map[string]string{"interfaces": "eth0", "method": "static", "address": "10.0.0.5/24", "gateway": "10.0.0.1", "mtu": "1500", "networkType": networkTypeIPv4}
	require.Nil(t, submit(t, w, cfg, st, StepNetwork, static))
	require.NotNil(t, f.network, "the network is applied")
	assert.Equal(t, "255.255.255.0", cfg.ManagementInterface.SubnetMask, "a CIDR address gives the mask")
	assert.Equal(t, "52:54:00:00:00:01", cfg.ManagementInterface.Interfaces[0].HwAddr)
	assert.Equal(t, []string{config.IPFamilyIPv4}, cfg.Install.IPFamilies)

	f.networkErr = errors.New(engineNoDefaultRoute)
	errs = submit(t, w, cfg, st, StepNetwork, map[string]string{"interfaces": "eth0", "method": "dhcp", "networkType": networkTypeIPv4})
	assert.Equal(t, engineNoDefaultRoute, errs[""])
	assert.Equal(t, "static", cfg.ManagementInterface.Method, "a failed step changes nothing")

	f.networkErr = nil
	dual := map[string]string{"interfaces": "eth0", "method": "dhcp", "networkType": networkTypeDual}
	assert.Equal(t, dualStackWarning, submit(t, w, cfg, st, StepNetwork, dual)["networkType"])
	require.Nil(t, submit(t, w, cfg, st, StepNetwork, dual), "submitting again confirms dual-stack")
	assert.True(t, cfg.Install.IsIPv6Enabled())
}

const engineNoDefaultRoute = "No default route found. Please check the router setting on the DHCP server."

func TestNTP(t *testing.T) {
	f := &fakeHost{ntpErr: errors.New("timeout")}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := w.Step(cfg, st, StepNTP)
	require.NoError(t, err)
	assert.Equal(t, defaultNTPServers, step.Fields[0].Value)

	errs := submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": "ntp.example.com"})
	assert.Contains(t, errs[""], "Failed to reach NTP servers")
	require.Nil(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": "ntp.example.com"}), "submitting the same servers again continues")
	assert.Equal(t, []string{"ntp.example.com"}, cfg.OS.NTPServers)

	assert.Contains(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": ""})["ntpServers"], "Empty NTP Server")
	require.Nil(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": ""}))
}

func TestVIPAndServerURL(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	cfg.ManagementInterface.IP = "10.0.0.5"
	st := &State{}

	assert.Equal(t, "VIP must not be the same as management NIC's IP",
		submit(t, w, cfg, st, StepVIP, map[string]string{"vipMode": "static", "vip": "10.0.0.5"})["vip"])
	require.Nil(t, submit(t, w, cfg, st, StepVIP, map[string]string{"vipMode": "dhcp"}))
	assert.Equal(t, "10.0.0.100", cfg.Vip)
	assert.Equal(t, config.NetworkMethodDHCP, cfg.VipMode)

	preview, err := w.Preview(cfg, st, StepVIP, map[string]string{"vipMode": "static"})
	require.NoError(t, err)
	assert.Equal(t, []string{"vipMode", "vip"}, fieldIDs(preview))

	cfg.Install.Mode = config.ModeJoin
	assert.Equal(t, "Management address is required", submit(t, w, cfg, st, StepServerURL, map[string]string{})["serverUrl"])
	require.Nil(t, submit(t, w, cfg, st, StepServerURL, map[string]string{"serverUrl": "10.0.0.100"}))
	assert.Equal(t, "https://10.0.0.100:443", cfg.ServerURL)
}

func TestSSHKeys(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": "https://example.com/keys"}))
	assert.Equal(t, []string{"ssh-ed25519 AAAA test"}, cfg.SSHAuthorizedKeys)

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": ""}))
	assert.Empty(t, cfg.SSHAuthorizedKeys)
}

func TestSSHD(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := w.Step(cfg, st, StepSSHD)
	require.NoError(t, err)
	assert.Equal(t, []string{"sftp"}, fieldIDs(step), "password login can only be disabled with SSH keys")
	assert.Equal(t, "false", step.Fields[0].Value, "SFTP is off by default")

	require.Nil(t, submit(t, w, cfg, st, StepSSHD, map[string]string{"sftp": "true", "passwordAuth": "false"}))
	assert.True(t, cfg.OS.SSHD.SFTP)
	assert.False(t, cfg.OS.SSHD.DisablePasswordAuth, "password login stays on without keys")

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": "https://example.com/keys"}))
	step, err = w.Step(cfg, st, StepSSHD)
	require.NoError(t, err)
	assert.Equal(t, []string{"sftp", "passwordAuth"}, fieldIDs(step))
	assert.Equal(t, "true", step.Fields[0].Value, "the step shows what was submitted before")

	require.Nil(t, submit(t, w, cfg, st, StepSSHD, map[string]string{"sftp": "true", "passwordAuth": "false"}))
	assert.True(t, cfg.OS.SSHD.DisablePasswordAuth)

	confirm, err := w.Step(cfg, st, StepConfirm)
	require.NoError(t, err)
	assert.Contains(t, confirm.Note, "SFTP: enabled")
	assert.Contains(t, confirm.Note, "disable SSH password auth: yes")

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": ""}))
	assert.False(t, cfg.OS.SSHD.DisablePasswordAuth, "removing the keys turns password login back on")
	assert.True(t, cfg.OS.SSHD.SFTP)
}

// TestEveryStepIsRegistered checks that NewWizard registers each step that
// Steps can return, and only those.
func TestEveryStepIsRegistered(t *testing.T) {
	f := &fakeHost{installed: []host.Disk{{Path: "/dev/vdc", Text: "vdc 500G"}}}
	w := NewWizard(f.deps())
	reachable := map[string]bool{}
	for _, mode := range []string{config.ModeCreate, config.ModeJoin, config.ModeInstall} {
		for _, st := range []State{
			{PreflightWarnings: []string{"low memory"}},
			{AlreadyInstalled: true},
			{InstallModeOnly: true},
		} {
			cfg := config.NewHarvesterConfig()
			cfg.Install.Mode = mode
			for _, id := range w.Steps(cfg, &st) {
				reachable[id] = true
				assert.Contains(t, w.steps, id, "step %s is not registered in NewWizard", id)
			}
		}
	}
	for id := range w.steps {
		assert.True(t, reachable[id], "step %s is registered but Steps never returns it", id)
	}
}

func TestUnknownStep(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	_, err := w.Submit(cfg, &State{}, StepServerURL, nil)
	assert.ErrorIs(t, err, ErrUnknownStep, "a join step does not apply to create")
}

func fieldIDs(step *v1.WizardStep) []string {
	ids := make([]string, 0, len(step.Fields))
	for _, f := range step.Fields {
		ids = append(ids, f.ID)
	}
	return ids
}
