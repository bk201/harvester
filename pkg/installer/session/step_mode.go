package session

import (
	"slices"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepMode chooses to create a cluster, join one, or only install.
const StepMode = "mode"

type modeStep struct{}

func (modeStep) describe(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	title := "Choose installation mode"
	options := []v1.WizardOption{
		{Value: config.ModeCreate, Text: "Create a new Harvester cluster",
			Description: "This node becomes the first node of a new cluster."},
		{Value: config.ModeJoin, Text: "Join an existing Harvester cluster",
			Description: "This node joins a cluster through its management address."},
	}
	if st.AlreadyInstalled {
		title = "Harvester already installed. Choose configuration mode"
	} else {
		options = append(options, v1.WizardOption{Value: config.ModeInstall, Text: "Install Harvester binaries only",
			Description: "Copy Harvester to the disk and configure it on the first boot."})
	}
	value := cfg.Install.Mode
	if st.InstallModeOnly {
		value = config.ModeInstall
	}
	if value == "" {
		value = config.ModeCreate
	}
	return &v1.WizardStep{ID: StepMode, Title: title, Fields: []v1.WizardField{
		{ID: "mode", Label: "Mode", Kind: v1.FieldSelect, Value: value, Options: options, Preview: true},
	}}, nil
}

func (modeStep) submit(_ *config.HarvesterConfig, st *State, values map[string]string) (*Submission, error) {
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

func (modeStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	draft.Install.Mode = values["mode"]
}
