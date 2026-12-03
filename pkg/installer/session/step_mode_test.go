package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMode(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	st := &State{}

	step, err := describePart(w, cfg, st, StepMode)
	require.NoError(t, err)
	assert.Equal(t, config.ModeCreate, step.Fields[0].Value, "create is the default")
	assert.Len(t, step.Fields[0].Options, 3)

	require.Nil(t, submit(t, w, cfg, st, StepMode, map[string]string{"mode": config.ModeInstall}))
	assert.True(t, st.InstallModeOnly)
	require.Nil(t, submit(t, w, cfg, st, StepMode, map[string]string{"mode": config.ModeCreate}))
	assert.False(t, st.InstallModeOnly, "changing the mode resets install-only")
	assert.Equal(t, config.RoleDefault, cfg.Install.Role)
}

func TestModeOptionsDescribed(t *testing.T) {
	step, err := NewWizard((&fakeHost{}).deps()).Step(config.NewHarvesterConfig(), &State{}, StepMode)
	require.NoError(t, err)
	for _, o := range step.Fields[0].Options {
		assert.NotEmpty(t, o.Description, o.Value)
	}
}
