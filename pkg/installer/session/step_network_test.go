package session

import (
	"errors"
	"testing"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNetwork(t *testing.T) {
	f := &fakeHost{}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	errs := submit(t, w, cfg, st, StepNetwork, map[string]string{"method": "dhcp", "networkType": networkTypeIPv4})
	assert.Equal(t, "Must select at least one interface", errs["interfaces"])
	errs = submit(t, w, cfg, st, StepNetwork, map[string]string{"interfaces": "eth1", "method": "dhcp", "networkType": networkTypeIPv4})
	assert.Contains(t, errs["interfaces"], "Network cable isn't plugged in")

	static := map[string]string{"interfaces": "eth0", "vlanId": "5000", "method": "static", "address": "10.0.0.5", "gateway": "x", "networkType": networkTypeIPv4}
	errs = submit(t, w, cfg, st, StepNetwork, static)
	assert.Contains(t, errs, "vlanId")
	assert.Contains(t, errs, "mask")
	assert.Contains(t, errs, "gateway")

	static = map[string]string{"interfaces": "eth0", "method": "static", "address": "10.0.0.5/24", "gateway": "10.0.0.1", "mtu": "1500", "networkType": networkTypeIPv4}
	require.Nil(t, submit(t, w, cfg, st, StepNetwork, static))
	require.NotNil(t, f.network, "the network is applied")
	assert.Equal(t, "255.255.255.0", cfg.ManagementInterface.SubnetMask, "a CIDR address gives the mask")
	assert.Equal(t, "52:54:00:00:00:01", cfg.ManagementInterface.Interfaces[0].HwAddr)
	assert.Equal(t, []string{config.IPFamilyIPv4}, cfg.Install.IPFamilies)

	f.networkErr = errors.New(engineNoDefaultRoute)
	errs = submit(t, w, cfg, st, StepNetwork, map[string]string{"interfaces": "eth0", "method": "dhcp", "networkType": networkTypeIPv4})
	assert.Equal(t, engineNoDefaultRoute, errs[""])
	assert.Equal(t, "static", cfg.ManagementInterface.Method, "a failed step changes nothing")

	f.networkErr = nil
	dual := map[string]string{"interfaces": "eth0", "method": "dhcp", "networkType": networkTypeDual}
	assert.Equal(t, dualStackWarning, submit(t, w, cfg, st, StepNetwork, dual)["networkType"])
	require.Nil(t, submit(t, w, cfg, st, StepNetwork, dual), "submitting again confirms dual-stack")
	assert.True(t, cfg.Install.IsIPv6Enabled())
}

const engineNoDefaultRoute = "No default route found. Please check the router setting on the DHCP server."

func TestNetworkNICOptions(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	step, err := w.Step(cfg, &State{}, StepNetwork)
	require.NoError(t, err)
	assert.Equal(t, []v1.WizardOption{
		{Value: "eth0", Text: "eth0", Detail: "52:54:00:00:00:01  up"},
		{Value: "eth1", Text: "eth1", Detail: "52:54:00:00:00:02  no link"},
	}, step.Fields[0].Options)
}
