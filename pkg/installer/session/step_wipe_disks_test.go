package session

import (
	"testing"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWipeDisksStep(t *testing.T) {
	f := &fakeHost{installed: []host.Disk{{Path: "/dev/vdb", Text: "vdb 500G"}}}
	w := NewWizard(f.deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	cfg.Install.Device = "/dev/vda"
	st := &State{}
	page, err := w.Step(cfg, st, StepDisks)
	require.NoError(t, err)
	assert.Contains(t, fieldIDs(page), "wipeDisks", "the disks page offers the earlier installs")

	assert.Equal(t, "/dev/vdx can't be wiped", submit(t, w, cfg, st, StepWipeDisks, map[string]string{"wipeDisks": "/dev/vdx"})["wipeDisks"])
	require.Nil(t, submit(t, w, cfg, st, StepWipeDisks, map[string]string{"wipeDisks": "/dev/vdb"}))
	assert.Equal(t, []string{"/dev/vdb"}, cfg.Install.WipeDisksList)

	cfg.Install.Device = "/dev/vdb"
	page, err = w.Step(cfg, st, StepDisks)
	require.NoError(t, err)
	assert.NotContains(t, fieldIDs(page), "wipeDisks", "the installation disk is not offered for wiping")
}
