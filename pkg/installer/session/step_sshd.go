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
		{ID: "sftp", Label: "SFTP", Kind: v1.FieldSelect, Value: strconv.FormatBool(cfg.OS.SSHD.SFTP), Options: enabledOptions,
			Help: "Lets SSH clients copy files to and from the node."},
		{ID: "passwordAuth", Label: "Password login", Kind: v1.FieldSelect,
			Value: strconv.FormatBool(!cfg.OS.SSHD.DisablePasswordAuth), Options: enabledOptions,
			Help: "Disable it to allow only the imported SSH keys. It needs an SSH key URL."},
	}
	return &v1.WizardStep{ID: StepSSHD, Title: "SSH server", Fields: fields}, nil
}

func (sshdStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	sftp := values["sftp"] == "true"
	passwordAuth := values["passwordAuth"] != "false"
	// cfg holds the keys, or the key URL being imported on the same page.
	if !passwordAuth && len(cfg.SSHAuthorizedKeys) == 0 {
		return fieldError("passwordAuth", "Password login can only be disabled with SSH keys"), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		cfg.OS.SSHD.SFTP = sftp
		cfg.OS.SSHD.DisablePasswordAuth = len(cfg.SSHAuthorizedKeys) > 0 && !passwordAuth
	}), nil
}
