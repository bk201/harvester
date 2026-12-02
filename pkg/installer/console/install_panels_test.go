package console

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/widgets"
)

func TestDiskPageVisiblePanels(t *testing.T) {
	testCases := []struct {
		name      string
		install   config.Install
		diskCount int
		want      []string
	}{
		{
			name:      "default node shows the skip decision before its dependent disk fields",
			install:   config.Install{Role: config.RoleDefault, Device: "/dev/sda", DataDisk: "/dev/sda"},
			diskCount: 2,
			want:      []string{diskPanel, skipLonghornDefaultDiskPanel, dataDiskPanel, persistentSizePanel},
		},
		{
			name:      "local skip selection keeps the selector available",
			install:   config.Install{Role: config.RoleDefault, Device: "/dev/sda", SkipLonghornDefaultDisk: true},
			diskCount: 2,
			want:      []string{diskPanel, skipLonghornDefaultDiskPanel},
		},
		{
			name:      "joining node keeps its local skip selector",
			install:   config.Install{Mode: config.ModeJoin, Role: config.RoleDefault, Device: "/dev/sda", SkipLonghornDefaultDisk: true},
			diskCount: 2,
			want:      []string{diskPanel, skipLonghornDefaultDiskPanel},
		},
		{
			name:      "separate data disk does not show persistent size",
			install:   config.Install{Role: config.RoleDefault, Device: "/dev/sda", DataDisk: "/dev/sdb"},
			diskCount: 2,
			want:      []string{diskPanel, skipLonghornDefaultDiskPanel, dataDiskPanel},
		},
		{
			name:      "single disk keeps the existing persistent size flow",
			install:   config.Install{Role: config.RoleDefault, Device: "/dev/sda", DataDisk: "/dev/sda"},
			diskCount: 1,
			want:      []string{diskPanel, skipLonghornDefaultDiskPanel, persistentSizePanel},
		},
		{
			name:      "witness does not display Longhorn disk options",
			install:   config.Install{Role: config.RoleWitness, Device: "/dev/sda"},
			diskCount: 2,
			want:      []string{diskPanel},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, diskPageVisiblePanels(testCase.install, testCase.diskCount))
		})
	}
}

func TestDiskReviewPanels(t *testing.T) {
	install := config.Install{Role: config.RoleDefault, Device: "/dev/sda", DataDisk: "/dev/sda"}

	assert.Equal(t,
		[]string{persistentSizePanel, skipLonghornDefaultDiskPanel},
		diskReviewPanels(install, 1),
	)
}

func TestPresetConfigDisksDoesNotSetDataDiskWhenSkipping(t *testing.T) {
	console := &Console{config: &config.HarvesterConfig{Install: config.Install{SkipLonghornDefaultDisk: true}}}

	presetConfigDisks(console, []widgets.Option{{Value: "/dev/sda"}})

	assert.Equal(t, "/dev/sda", console.config.Install.Device)
	assert.Empty(t, console.config.Install.DataDisk)
}

func TestPresetConfigDisksRestoresDataDiskClearedByWitness(t *testing.T) {
	t.Cleanup(func() { lastDataDisk = "" })
	disks := []widgets.Option{{Value: "/dev/vda"}, {Value: "/dev/vdb"}}

	// Witness cleared DataDisk after the user picked vdb in Create mode.
	lastDataDisk = "/dev/vdb"
	console := &Console{config: &config.HarvesterConfig{Install: config.Install{Device: "/dev/vda"}}}
	presetConfigDisks(console, disks)
	assert.Equal(t, "/dev/vdb", console.config.Install.DataDisk)
	assert.NotContains(t, diskPageVisiblePanels(console.config.Install, len(disks)), persistentSizePanel)

	// Nothing remembered: fall back to sharing the installation disk.
	lastDataDisk = ""
	console = &Console{config: &config.HarvesterConfig{Install: config.Install{Device: "/dev/vda"}}}
	presetConfigDisks(console, disks)
	assert.Equal(t, "/dev/vda", console.config.Install.DataDisk)
}
