package session

import (
	"slices"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepRole chooses the role of a node that joins a cluster.
const StepRole = "role"

var roleOptions = []v1.WizardOption{
	{Value: config.RoleDefault, Text: "Default Role (Management or Worker)"},
	{Value: config.RoleMgmt, Text: "Management Role"},
	{Value: config.RoleWitness, Text: "Witness Role"},
	{Value: config.RoleWorker, Text: "Worker Role"},
}

type roleStep struct{}

func (roleStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	value := cfg.Install.Role
	if value == "" {
		value = config.RoleDefault
	}
	return &v1.WizardStep{ID: StepRole, Title: "Choose installation role", Fields: []v1.WizardField{
		{ID: "role", Label: "Role", Kind: v1.FieldSelect, Value: value, Options: roleOptions},
	}}, nil
}

func (roleStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	role := values["role"]
	if !slices.ContainsFunc(roleOptions, func(o v1.WizardOption) bool { return o.Value == role }) {
		return fieldError("role", "Choose a role"), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.Role = role }), nil
}
