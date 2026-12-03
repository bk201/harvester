package session

import (
	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// StepServerURL sets the address of the cluster that a node joins and
// checks that it answers.
const StepServerURL = "serverUrl"

type serverURLStep struct {
	w *Wizard
}

func (serverURLStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepServerURL, Title: "Configure management address", Note: "Note: Input VIP/domain name of the management node",
		Fields: []v1.WizardField{{ID: "serverUrl", Label: "Management address", Kind: v1.FieldText, Value: cfg.ServerURL}}}, nil
}

func (s serverURLStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	address := values["serverUrl"]
	if address == "" {
		return fieldError("serverUrl", "Management address is required"), nil
	}
	formatted, err := validate.ServerURL(address)
	if err != nil {
		return fieldError("serverUrl", err.Error()), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := s.w.deps.PingServerURL(formatted + "/ping"); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.ServerURL = formatted }, nil
	}}, nil
}
