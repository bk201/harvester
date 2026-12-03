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
	return &v1.WizardStep{ID: StepSSHKeys, Title: "SSH keys",
		Fields: []v1.WizardField{{ID: "sshKeyUrl", Label: "SSH key URL", Kind: v1.FieldText, Value: s.url,
			Placeholder: "https://github.com/<user>.keys", Help: "Public keys at this URL can log in as rancher. Optional."}}}, nil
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

// preview stands in for the keys of a new URL, so the SSH server step on
// the same page knows keys are coming; the keys are fetched on submit.
func (s *sshKeysStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	url := strings.TrimSpace(values["sshKeyUrl"])
	switch {
	case url == "":
		draft.SSHAuthorizedKeys = nil
	case url != s.url || len(draft.SSHAuthorizedKeys) == 0:
		draft.SSHAuthorizedKeys = []string{url}
	}
}
