package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServerURL(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeJoin
	st := &State{}

	assert.Equal(t, "Management address is required", submit(t, w, cfg, st, StepServerURL, map[string]string{})["serverUrl"])
	require.Nil(t, submit(t, w, cfg, st, StepServerURL, map[string]string{"serverUrl": "10.0.0.100"}))
	assert.Equal(t, "https://10.0.0.100:443", cfg.ServerURL)
}
