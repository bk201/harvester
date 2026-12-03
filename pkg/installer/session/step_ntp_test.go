package session

import (
	"errors"
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNTP(t *testing.T) {
	f := &fakeHost{ntpErr: errors.New("timeout")}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := describePart(w, cfg, st, StepNTP)
	require.NoError(t, err)
	assert.Equal(t, defaultNTPServers, step.Fields[0].Value)

	errs := submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": "ntp.example.com"})
	assert.Contains(t, errs[""], "Failed to reach NTP servers")
	require.Nil(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": "ntp.example.com"}), "submitting the same servers again continues")
	assert.Equal(t, []string{"ntp.example.com"}, cfg.OS.NTPServers)

	assert.Contains(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": ""})["ntpServers"], "Empty NTP Server")
	require.Nil(t, submit(t, w, cfg, st, StepNTP, map[string]string{"ntpServers": ""}))
}
