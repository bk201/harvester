package session

import (
	"strconv"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepSSHD configures the SSH server of the installed node (os.sshd).
// Password authentication can only be turned off when SSH keys were
// imported in the step before; otherwise nobody could log in over SSH.
const StepSSHD = "sshd"

// enabledOptions are the choices of an on/off select field.
var enabledOptions = []v1.WizardOption{{Value: "true", Text: "Enabled"}, {Value: "false", Text: "Disabled"}}

type sshdStep struct{}

func (sshdStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	fields := []v1.WizardField{
		{ID: "sftp", Label: "SFTP", Kind: v1.FieldSelect, Value: strconv.FormatBool(cfg.OS.SSHD.SFTP), Options: enabledOptions},
	}
	note := "Note: SFTP lets SSH clients copy files to and from the node."
	if len(cfg.SSHAuthorizedKeys) > 0 {
		fields = append(fields, v1.WizardField{ID: "passwordAuth", Label: "Password login", Kind: v1.FieldSelect,
			Value: strconv.FormatBool(!cfg.OS.SSHD.DisablePasswordAuth), Options: enabledOptions})
		note += " Disable password login to allow only the imported SSH keys."
	}
	return &v1.WizardStep{ID: StepSSHD, Title: "Optional: configure the SSH server", Note: note, Fields: fields}, nil
}

func (sshdStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	sftp := values["sftp"] == "true"
	passwordAuth := values["passwordAuth"] != "false"
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		cfg.OS.SSHD.SFTP = sftp
		cfg.OS.SSHD.DisablePasswordAuth = len(cfg.SSHAuthorizedKeys) > 0 && !passwordAuth
	}), nil
}
