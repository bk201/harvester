package session

import (
	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepPreflight shows the warnings of the hardware checks.
const StepPreflight = "preflight"

type preflightStep struct{}

func (preflightStep) describe(_ *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepPreflight, Title: "Hardware checks", Warnings: st.PreflightWarnings,
		Note: "Harvester may not work well on this machine."}, nil
}

func (preflightStep) submit(_ *config.HarvesterConfig, _ *State, _ map[string]string) (*Submission, error) {
	return commitOnly(func(_ *config.HarvesterConfig, st *State) { st.PreflightAck = true }), nil
}
