package session

import (
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepConfigURL sets the URL of a Harvester config that is fetched and
// merged before the install.
const StepConfigURL = "configUrl"

type configURLStep struct{}

func (configURLStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepConfigURL, Title: "Optional: remote Harvester config", Note: "Note: The config is fetched and merged before the install.",
		Fields: []v1.WizardField{{ID: "configUrl", Label: "HTTP URL", Kind: v1.FieldText, Value: cfg.Install.ConfigURL}}}, nil
}

func (configURLStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	url := strings.TrimSpace(values["configUrl"])
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.ConfigURL = url }), nil
}
