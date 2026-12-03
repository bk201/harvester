package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

func summaryTitles(step *v1.WizardStep) []string {
	titles := make([]string, 0, len(step.Summary))
	for _, s := range step.Summary {
		titles = append(titles, s.Title)
	}
	return titles
}

func TestSummary(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := newCreateConfig()
	cfg.Install.Device = "/dev/vda"
	cfg.Install.DataDisk = "/dev/vdb"
	cfg.Hostname = "node1"
	cfg.Token = "secret-token"
	cfg.Vip, cfg.VipMode = "10.0.0.100", config.NetworkMethodStatic
	cfg.ManagementInterface = config.Network{Method: config.NetworkMethodDHCP, Interfaces: []config.NetworkInterface{{Name: "eth0"}}}

	step, err := w.Step(cfg, &State{}, StepConfirm)
	require.NoError(t, err)
	assert.Equal(t, "Summary", step.Name)
	assert.Equal(t, []string{"Installation", "Disks", "Network", "Cluster", "Addons", "Services", "SSH"}, summaryTitles(step))
	assert.Contains(t, step.Summary[1].Items, v1.SummaryItem{Label: "Data disk", Value: "/dev/vdb"})
	assert.Contains(t, step.Summary[2].Items, v1.SummaryItem{Label: "IPv4 address", Value: "DHCP"})
	assert.Contains(t, step.Summary[3].Items, v1.SummaryItem{Label: "Token", Value: "set"}, "the token is not shown")
	assert.NotContains(t, step.Note, "secret-token")
	assert.Contains(t, step.Note, "formatted")

	onlyBinaries, err := w.Step(cfg, &State{InstallModeOnly: true}, StepConfirm)
	require.NoError(t, err)
	assert.Equal(t, []string{"Installation", "Disks"}, summaryTitles(onlyBinaries))

	installed, err := w.Step(cfg, &State{AlreadyInstalled: true}, StepConfirm)
	require.NoError(t, err)
	assert.NotContains(t, summaryTitles(installed), "Disks", "an installed node keeps its disks")
}
