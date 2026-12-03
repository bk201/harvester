package session

import (
	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/util"
)

// StepPassword sets the password of the default login user.
const StepPassword = "password"

// loginUser is the default login user of the node.
const loginUser = "rancher"

type passwordStep struct {
	w *Wizard
}

func (passwordStep) describe(_ *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepPassword, Title: "Login password", Fields: []v1.WizardField{
		{ID: "password", Label: "Password", Kind: v1.FieldPassword,
			Help: "The password of the rancher user. It is also set on this live system right away."},
		{ID: "passwordConfirm", Label: "Confirm password", Kind: v1.FieldPassword},
	}}, nil
}

func (s passwordStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	password := values["password"]
	if password == "" {
		return fieldError("password", "Password is required"), nil
	}
	if password != values["passwordConfirm"] {
		return fieldError("passwordConfirm", "Password mismatching"), nil
	}
	encrypted, err := util.GetEncryptedPasswd(password)
	if err != nil {
		return nil, err
	}
	return &Submission{Run: func() (Commit, error) {
		// The live system gets the password too, as in the console.
		if err := s.w.deps.ApplyPassword(loginUser, encrypted); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.Password = encrypted }, nil
	}}, nil
}
