package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVIP(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	cfg.ManagementInterface.IP = "10.0.0.5"
	st := &State{}

	assert.Equal(t, "VIP must not be the same as management NIC's IP",
		submit(t, w, cfg, st, StepVIP, map[string]string{"vipMode": "static", "vip": "10.0.0.5"})["vip"])
	require.Nil(t, submit(t, w, cfg, st, StepVIP, map[string]string{"vipMode": "dhcp"}))
	assert.Equal(t, "10.0.0.100", cfg.Vip)
	assert.Equal(t, config.NetworkMethodDHCP, cfg.VipMode)

	preview, err := previewPart(w, cfg, st, StepVIP, map[string]string{"vipMode": "static"})
	require.NoError(t, err)
	assert.Equal(t, []string{"vipMode", "vip"}, fieldIDs(preview))
}
