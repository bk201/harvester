package session

import (
	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// StepToken sets the cluster token.
const StepToken = "token"

type tokenStep struct{}

func (tokenStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	help := "Other nodes use this token to join the cluster."
	if cfg.Install.Mode == config.ModeJoin {
		help = "The token of the cluster to join."
	}
	return &v1.WizardStep{ID: StepToken, Title: "Cluster token",
		Fields: []v1.WizardField{{ID: "token", Label: "Cluster token", Kind: v1.FieldPassword, Help: help}}}, nil
}

func (tokenStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	token := values["token"]
	if token == "" {
		return fieldError("token", "Cluster token is required"), nil
	}
	if err := validate.Token(token); err != nil {
		return fieldError("token", err.Error()), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Token = token }), nil
}
