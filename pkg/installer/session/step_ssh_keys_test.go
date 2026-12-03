package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSHKeys(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": "https://example.com/keys"}))
	assert.Equal(t, []string{"ssh-ed25519 AAAA test"}, cfg.SSHAuthorizedKeys)

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": ""}))
	assert.Empty(t, cfg.SSHAuthorizedKeys)
}
