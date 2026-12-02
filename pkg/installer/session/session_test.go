package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harvester/harvester/pkg/installer/config"
)

func TestStartInstalledNotConfigured(t *testing.T) {
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeInstall
	st := &State{}

	got, mode, err := Start(cfg, false, st)
	require.NoError(t, err)

	assert.Equal(t, ModeInstall, mode)
	assert.True(t, st.AlreadyInstalled)
	assert.Empty(t, got.Install.Mode, "the install mode is cleared so the wizard asks for create or join")
	assert.Empty(t, st.PreflightWarnings, "preflight checks are skipped on an installed node")
}

func TestRunOptions(t *testing.T) {
	st := &State{
		AlreadyInstalled:  true,
		InstallModeOnly:   true,
		PreflightWarnings: []string{"warning"},
		PreflightAck:      true,
	}
	opts := st.RunOptions()
	assert.True(t, opts.AlreadyInstalled)
	assert.True(t, opts.InstallModeOnly)
	assert.Equal(t, []string{"warning"}, opts.PreflightWarnings)
	assert.True(t, opts.PreflightAck)
}
