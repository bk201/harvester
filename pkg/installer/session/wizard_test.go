package session

import (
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
	// dhcpHostname is the hostname from DHCP, if any.
	dhcpHostname string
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
		NICHwAddr:        func(string) (string, error) { return "52:54:00:00:00:01", nil },
		DiskSizeBytes:    func(string) (uint64, error) { return 500 * gib, nil },
		CheckDiskSizes:   func(config.Install) error { return nil },
		SuggestHostname:  func(cfg *config.HarvesterConfig) { cfg.Hostname = f.dhcpHostname },
		GenerateHostname: func() string { return "harvester-abcde" },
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

// submit submits a step (a part of a page) and applies it, as the server
// does with pages.
func submit(t *testing.T, w *Wizard, cfg *config.HarvesterConfig, st *State, id string, values map[string]string) map[string]string {
	t.Helper()
	sub, err := w.parts[id].submit(cfg, st, values)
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
			want:  []string{StepPreflight, StepMode, StepPassword, StepDisks, StepNetwork, StepCluster, StepServices, StepSSH, StepConfirm},
		},
		{
			name: "join",
			mode: config.ModeJoin,
			want: []string{StepMode, StepPassword, StepDisks, StepNetwork, StepCluster, StepServices, StepSSH, StepConfirm},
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
			want:  []string{StepMode, StepNetwork, StepCluster, StepServices, StepSSH, StepConfirm},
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

// describePart describes a step (a part of a page).
func describePart(w *Wizard, cfg *config.HarvesterConfig, st *State, id string) (*v1.WizardStep, error) {
	return w.parts[id].describe(cfg, st)
}

// previewPart describes a step with the values set, as a page preview does.
func previewPart(w *Wizard, cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (*v1.WizardStep, error) {
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	if p, ok := w.parts[id].(previewer); ok {
		p.preview(draft, values)
	}
	return w.parts[id].describe(draft, st)
}

func TestPreflightWarnings(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	step, err := w.Step(config.NewHarvesterConfig(), &State{PreflightWarnings: []string{"low memory", "virtualized"}}, StepPreflight)
	require.NoError(t, err)
	assert.Equal(t, []string{"low memory", "virtualized"}, step.Warnings)
	assert.NotContains(t, step.Note, "low memory", "the warnings are not repeated in the note")
}
