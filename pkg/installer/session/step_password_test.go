package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPassword(t *testing.T) {
	f := &fakeHost{}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	st := &State{}

	assert.Equal(t, "Password is required", submit(t, w, cfg, st, StepPassword, map[string]string{})["password"])
	assert.Equal(t, "Password mismatching", submit(t, w, cfg, st, StepPassword,
		map[string]string{"password": "a", "passwordConfirm": "b"})["passwordConfirm"])
	require.Nil(t, submit(t, w, cfg, st, StepPassword, map[string]string{"password": "secret", "passwordConfirm": "secret"}))
	assert.NotEmpty(t, cfg.OS.Password)
	assert.NotEqual(t, "secret", cfg.OS.Password, "the password is stored encrypted")
	assert.Equal(t, cfg.OS.Password, f.appliedPass, "the live system gets the password")
}
