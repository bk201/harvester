package session

import (
	"testing"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSSHD(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := describePart(w, cfg, st, StepSSHD)
	require.NoError(t, err)
	assert.Equal(t, []string{"sftp", "passwordAuth"}, fieldIDs(step))
	assert.Equal(t, "false", step.Fields[0].Value, "SFTP is off by default")

	assert.Equal(t, "Password login can only be disabled with SSH keys",
		submit(t, w, cfg, st, StepSSHD, map[string]string{"sftp": "true", "passwordAuth": "false"})["passwordAuth"])
	require.Nil(t, submit(t, w, cfg, st, StepSSHD, map[string]string{"sftp": "true", "passwordAuth": "true"}))
	assert.True(t, cfg.OS.SSHD.SFTP)
	assert.False(t, cfg.OS.SSHD.DisablePasswordAuth)

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": "https://example.com/keys"}))
	step, err = describePart(w, cfg, st, StepSSHD)
	require.NoError(t, err)
	assert.Equal(t, []string{"sftp", "passwordAuth"}, fieldIDs(step))
	assert.Equal(t, "true", step.Fields[0].Value, "the step shows what was submitted before")

	require.Nil(t, submit(t, w, cfg, st, StepSSHD, map[string]string{"sftp": "true", "passwordAuth": "false"}))
	assert.True(t, cfg.OS.SSHD.DisablePasswordAuth)

	confirm, err := describePart(w, cfg, st, StepConfirm)
	require.NoError(t, err)
	assert.Contains(t, confirm.Summary, v1.SummarySection{Title: "SSH", Items: []v1.SummaryItem{
		{Label: "SSH keys", Value: "1 imported"}, {Label: "SFTP", Value: "enabled"}, {Label: "Password login", Value: "disabled"},
	}})

	require.Nil(t, submit(t, w, cfg, st, StepSSHKeys, map[string]string{"sshKeyUrl": ""}))
	assert.False(t, cfg.OS.SSHD.DisablePasswordAuth, "removing the keys turns password login back on")
	assert.True(t, cfg.OS.SSHD.SFTP)
}
