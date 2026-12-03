package session

import (
	"errors"
	"slices"
	"strings"
	"sync"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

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

// step is one page of the wizard. Each step is in its own step_*.go file.
type step interface {
	// describe returns the step with its fields and their current values.
	describe(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error)
	// submit checks the values of the step. It returns field errors, or
	// how to apply the step.
	submit(cfg *config.HarvesterConfig, st *State, values map[string]string) (*Submission, error)
}

// previewer is a step whose fields change with the values being typed.
type previewer interface {
	// preview sets the values in a copy of the config, so describe shows
	// the step as it would be with them.
	preview(draft *config.HarvesterConfig, values map[string]string)
}

// Pages of the wizard that are not a single step.
const (
	StepCluster  = "cluster"
	StepServices = "services"
)

// Wizard is the install wizard: which pages apply, their fields and how
// their values are checked and applied. Each page shows one or more steps;
// the steps keep the wizard state that is not in the config, such as the
// last checked NTP servers, and mu guards it.
type Wizard struct {
	deps WizardDeps

	mu sync.Mutex
	// steps are the pages by ID.
	steps map[string]step
	// parts are the steps shown on the pages, by ID.
	parts map[string]step
}

// NewWizard returns a wizard with the host operations.
func NewWizard(deps WizardDeps) *Wizard {
	w := &Wizard{deps: deps}
	w.parts = map[string]step{
		StepPreflight:      preflightStep{},
		StepMode:           modeStep{},
		StepRole:           roleStep{},
		StepPassword:       passwordStep{w: w},
		StepDisks:          &disksStep{w: w},
		StepWipeDisks:      wipeDisksStep{w: w},
		StepNetwork:        &networkStep{w: w},
		StepHostname:       hostnameStep{w: w},
		StepDNS:            dnsStep{w: w},
		StepVIP:            vipStep{w: w},
		StepServerURL:      serverURLStep{w: w},
		StepToken:          tokenStep{},
		StepClusterNetwork: clusterNetworkStep{},
		StepNTP:            &ntpStep{w: w},
		StepProxy:          proxyStep{w: w},
		StepConfigURL:      configURLStep{},
		StepSSHKeys:        &sshKeysStep{w: w},
		StepSSHD:           sshdStep{},
		StepAddons:         addonsStep{},
		StepConfirm:        confirmStep{w: w},
	}
	p := w.parts
	creating := func(cfg *config.HarvesterConfig) bool { return cfg.Install.Mode != config.ModeJoin }
	joining := func(cfg *config.HarvesterConfig) bool { return cfg.Install.Mode == config.ModeJoin }
	pages := []*page{
		{id: StepPreflight, name: "Checks", title: "Hardware checks", parts: []part{{step: p[StepPreflight]}}},
		{id: StepMode, name: "Mode", title: "Installation mode", parts: []part{
			{step: p[StepMode]},
			{name: "Role", step: p[StepRole], when: joining},
		}},
		{id: StepPassword, name: "Password", title: "Login password", parts: []part{{step: p[StepPassword]}}},
		{id: StepDisks, name: "Disks", title: "Disks", parts: []part{
			{step: p[StepDisks]},
			{name: "Wipe disks", section: "Earlier installations", step: p[StepWipeDisks],
				when: func(cfg *config.HarvesterConfig) bool { return len(w.wipeDiskOptions(cfg)) > 0 }},
		}},
		{id: StepNetwork, name: "Network", title: "Network", parts: []part{
			{name: "Network", step: p[StepNetwork]},
			{name: "Hostname", section: "Host", step: p[StepHostname]},
			{name: "DNS", step: p[StepDNS]},
		}},
		{id: StepCluster, name: "Cluster", title: "Cluster", parts: []part{
			{name: "VIP", step: p[StepVIP], when: creating},
			{name: "Management address", step: p[StepServerURL], when: joining},
			{name: "Token", step: p[StepToken]},
			{name: "Cluster network", section: "Cluster network", step: p[StepClusterNetwork],
				when: func(cfg *config.HarvesterConfig) bool { return cfg.Install.Mode == config.ModeCreate }},
		}},
		{id: StepAddons, name: "Addons", title: "Addons", parts: []part{{step: p[StepAddons]}}},
		{id: StepServices, name: "Services", title: "Services", parts: []part{
			{name: "NTP", step: p[StepNTP]},
			{name: "Proxy", section: "HTTP proxy", step: p[StepProxy]},
			{name: "SSH keys", section: "SSH", step: p[StepSSHKeys]},
			{name: "SSH server", step: p[StepSSHD]},
			{name: "Config URL", section: "Remote configuration", step: p[StepConfigURL]},
		}},
		{id: StepConfirm, name: "Summary", title: "Summary", parts: []part{{step: p[StepConfirm]}}},
	}
	w.steps = map[string]step{}
	for _, pg := range pages {
		w.steps[pg.id] = pg
	}
	return w
}

// Steps returns the pages that apply, in order.
func (w *Wizard) Steps(cfg *config.HarvesterConfig, st *State) []string {
	var steps []string
	if len(st.PreflightWarnings) > 0 && !st.AlreadyInstalled {
		steps = append(steps, StepPreflight)
	}
	steps = append(steps, StepMode)
	if !st.AlreadyInstalled {
		steps = append(steps, StepPassword, StepDisks)
		if st.InstallModeOnly {
			return append(steps, StepConfirm)
		}
	}
	steps = append(steps, StepNetwork, StepCluster)
	// Addons are enabled by the first node of a cluster.
	if cfg.Install.Mode != config.ModeJoin {
		steps = append(steps, StepAddons)
	}
	return append(steps, StepServices, StepConfirm)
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

// lookup returns the step if it applies to the current choices.
func (w *Wizard) lookup(cfg *config.HarvesterConfig, st *State, id string) (step, error) {
	s, ok := w.steps[id]
	if !ok || !slices.Contains(w.Steps(cfg, st), id) {
		return nil, ErrUnknownStep
	}
	return s, nil
}

// Step returns a step with its fields and their current values.
func (w *Wizard) Step(cfg *config.HarvesterConfig, st *State, id string) (*v1.WizardStep, error) {
	s, err := w.lookup(cfg, st, id)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return s.describe(cfg, st)
}

// Preview returns the step as it would be with the values, without
// checking or applying them.
func (w *Wizard) Preview(cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (*v1.WizardStep, error) {
	s, err := w.lookup(cfg, st, id)
	if err != nil {
		return nil, err
	}
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	draftState := *st
	w.mu.Lock()
	defer w.mu.Unlock()
	if p, ok := s.(previewer); ok {
		p.preview(draft, values)
	}
	return s.describe(draft, &draftState)
}

// Submit checks the values of a step. It returns field errors, or how to
// apply the step.
func (w *Wizard) Submit(cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (*Submission, error) {
	s, err := w.lookup(cfg, st, id)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return s.submit(cfg, st, values)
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
