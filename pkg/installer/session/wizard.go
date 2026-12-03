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

// Wizard is the install wizard: which steps apply, their fields and how
// their values are checked and applied. Steps keep the wizard state that is
// not in the config, such as the last checked NTP servers; mu guards it.
type Wizard struct {
	deps WizardDeps

	mu    sync.Mutex
	steps map[string]step
}

// NewWizard returns a wizard with the host operations.
func NewWizard(deps WizardDeps) *Wizard {
	w := &Wizard{deps: deps}
	w.steps = map[string]step{
		StepPreflight:      preflightStep{},
		StepMode:           modeStep{},
		StepRole:           roleStep{},
		StepPassword:       passwordStep{w: w},
		StepDisks:          &disksStep{w: w},
		StepWipeDisks:      wipeDisksStep{w: w},
		StepNetwork:        &networkStep{w: w},
		StepClusterNetwork: clusterNetworkStep{},
		StepHostname:       hostnameStep{w: w},
		StepDNS:            dnsStep{w: w},
		StepVIP:            vipStep{w: w},
		StepServerURL:      serverURLStep{w: w},
		StepToken:          tokenStep{},
		StepNTP:            &ntpStep{w: w},
		StepProxy:          proxyStep{w: w},
		StepSSHKeys:        &sshKeysStep{w: w},
		StepSSHD:           sshdStep{},
		StepConfigURL:      configURLStep{},
		StepConfirm:        confirmStep{},
	}
	return w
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
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	draftState := *st
	if p, ok := w.steps[id].(previewer); ok {
		p.preview(draft, values)
	}
	return w.Step(draft, &draftState, id)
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
