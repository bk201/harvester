package session

import (
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepSSHKeys imports SSH public keys from a URL.
const StepSSHKeys = "sshKeys"

type sshKeysStep struct {
	w *Wizard
	// url is where the imported keys came from.
	url string
}

func (s *sshKeysStep) describe(_ *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepSSHKeys, Title: "Optional: import SSH keys", Note: "For example: https://github.com/<username>.keys",
		Fields: []v1.WizardField{{ID: "sshKeyUrl", Label: "HTTP URL", Kind: v1.FieldText, Value: s.url}}}, nil
}

func (s *sshKeysStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	url := strings.TrimSpace(values["sshKeyUrl"])
	commit := func(keys []string) Commit {
		return func(cfg *config.HarvesterConfig, _ *State) {
			cfg.SSHAuthorizedKeys = keys
			// Password authentication can only be disabled with keys.
			if len(keys) == 0 {
				cfg.OS.SSHD.DisablePasswordAuth = false
			}
		}
	}
	if url == "" {
		s.url = ""
		return commitOnly(commit([]string{})), nil
	}
	if url == s.url && len(cfg.SSHAuthorizedKeys) > 0 {
		return commitOnly(commit(cfg.SSHAuthorizedKeys)), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		keys, err := s.w.deps.FetchSSHKeys(url)
		if err != nil {
			return nil, err
		}
		s.w.mu.Lock()
		s.url = url
		s.w.mu.Unlock()
		return commit(keys), nil
	}}, nil
}
