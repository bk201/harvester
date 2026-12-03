package session

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
)

func TestDiskPageState(t *testing.T) {
	testCases := []struct {
		name      string
		install   config.Install
		diskCount int
		want      DiskPage
	}{
		{
			name:      "changing installation disk to a separate data disk hides persistent size",
			install:   config.Install{Device: "/dev/vdb", DataDisk: "/dev/vda"},
			diskCount: 2,
			want:      DiskPage{Fields: []DiskField{DiskFieldInstallationDisk, DiskFieldSkipLonghornDefaultDisk, DiskFieldDataDisk}, Note: DiskNoteCreateLonghorn},
		},
		{
			name:      "returning to create reloads the skip selector from the cleared setting",
			install:   config.Install{Device: "/dev/vda", DataDisk: "/dev/vda"},
			diskCount: 2,
			want:      DiskPage{Fields: []DiskField{DiskFieldInstallationDisk, DiskFieldSkipLonghornDefaultDisk, DiskFieldDataDisk, DiskFieldPersistentSize}, Note: DiskNotePersistentSize},
		},
		{
			name:      "witness suppresses a stale skip note",
			install:   config.Install{Role: config.RoleWitness, Device: "/dev/vda", SkipLonghornDefaultDisk: true},
			diskCount: 2,
			want:      DiskPage{Fields: []DiskField{DiskFieldInstallationDisk}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, DiskPageState(testCase.install, testCase.diskCount))
		})
	}
}

func TestDiskNote(t *testing.T) {
	assert.Equal(t, DiskNotePersistentSize, DiskPageState(config.Install{Device: "/dev/sda", DataDisk: "/dev/sda"}, 2).Note)
	assert.Equal(t, "", DiskPageState(config.Install{Role: config.RoleWitness, Device: "/dev/sda", SkipLonghornDefaultDisk: true}, 2).Note)
}

func TestDataDiskShown(t *testing.T) {
	assert.True(t, DataDiskShown(config.Install{Device: "/dev/sdb", DataDisk: "/dev/sda"}, 2))
	assert.False(t, DataDiskShown(config.Install{Device: "/dev/sdb", SkipLonghornDefaultDisk: true}, 2))
	assert.False(t, DataDiskShown(config.Install{Role: config.RoleWitness, Device: "/dev/sdb"}, 2))
}

func TestJoinNeedsDiskSelection(t *testing.T) {
	assert.True(t, JoinNeedsDiskSelection(false))
	assert.False(t, JoinNeedsDiskSelection(true))
}

func TestRestoredDataDisk(t *testing.T) {
	testCases := []struct {
		name         string
		previousData string
		installation string
		wantDataDisk string
	}{
		{
			name:         "restores a previously selected separate disk",
			previousData: "/dev/sdb",
			installation: "/dev/sda",
			wantDataDisk: "/dev/sdb",
		},
		{
			name:         "defaults to the installation disk when no previous choice exists",
			installation: "/dev/sda",
			wantDataDisk: "/dev/sda",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.wantDataDisk, RestoredDataDisk(testCase.previousData, testCase.installation))
		})
	}
}

func TestNextFieldAfterDataDiskSelection(t *testing.T) {
	testCases := []struct {
		name             string
		installationDisk string
		dataDisk         string
		want             DiskField
	}{
		{
			name:             "same disk continues forward to persistent size",
			installationDisk: "/dev/sda",
			dataDisk:         "/dev/sda",
			want:             DiskFieldPersistentSize,
		},
		{
			name:             "separate disk has no additional disk field",
			installationDisk: "/dev/sda",
			dataDisk:         "/dev/sdb",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, NextFieldAfterDataDiskSelection(testCase.installationDisk, testCase.dataDisk))
		})
	}
}

func TestDataDisksForLonghornDefaultDiskSelection(t *testing.T) {
	testCases := []struct {
		name               string
		wasSkipping        bool
		isSkipping         bool
		currentDataDisk    string
		rememberedDataDisk string
		installationDisk   string
		wantDataDisk       string
		wantRememberedDisk string
	}{
		{
			name:               "entering skip remembers and clears a separate data disk",
			isSkipping:         true,
			currentDataDisk:    "/dev/sdb",
			installationDisk:   "/dev/sda",
			wantRememberedDisk: "/dev/sdb",
		},
		{
			name:               "confirming skip again retains the remembered data disk",
			wasSkipping:        true,
			isSkipping:         true,
			rememberedDataDisk: "/dev/sdb",
			installationDisk:   "/dev/sda",
			wantRememberedDisk: "/dev/sdb",
		},
		{
			name:               "leaving skip restores the remembered data disk",
			wasSkipping:        true,
			rememberedDataDisk: "/dev/sdb",
			installationDisk:   "/dev/sda",
			wantDataDisk:       "/dev/sdb",
			wantRememberedDisk: "/dev/sdb",
		},
		{
			name:               "confirming create retains the current data disk",
			currentDataDisk:    "/dev/sdc",
			rememberedDataDisk: "/dev/sdb",
			installationDisk:   "/dev/sda",
			wantDataDisk:       "/dev/sdc",
			wantRememberedDisk: "/dev/sdb",
		},
		{
			name:             "leaving skip without a prior choice defaults to the installation disk",
			wasSkipping:      true,
			installationDisk: "/dev/sda",
			wantDataDisk:     "/dev/sda",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			dataDisk, rememberedDataDisk := DataDisksForLonghornDefaultDiskSelection(
				testCase.wasSkipping,
				testCase.isSkipping,
				testCase.currentDataDisk,
				testCase.rememberedDataDisk,
				testCase.installationDisk,
			)

			assert.Equal(t, testCase.wantDataDisk, dataDisk)
			assert.Equal(t, testCase.wantRememberedDisk, rememberedDataDisk)
		})
	}
}

func TestRequiresPersistentSizeValidation(t *testing.T) {
	testCases := []struct {
		name    string
		install config.Install
		want    bool
	}{
		{
			name:    "normal node validates the persistent size",
			install: config.Install{Role: config.RoleDefault},
			want:    true,
		},
		{
			name:    "skipped default disk does not validate a hidden persistent size",
			install: config.Install{Role: config.RoleDefault, SkipLonghornDefaultDisk: true},
		},
		{
			name:    "witness node does not validate a persistent size",
			install: config.Install{Role: config.RoleWitness},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, RequiresPersistentSizeValidation(testCase.install))
		})
	}
}

func TestDiskSelectionCompleteAfterInstallationDiskConfirmation(t *testing.T) {
	testCases := []struct {
		name    string
		install config.Install
		want    bool
	}{
		{
			name:    "normal node continues to persistent-size selection",
			install: config.Install{Role: config.RoleDefault},
		},
		{
			name:    "skipped default disk completes selection without a persistent size",
			install: config.Install{Role: config.RoleDefault, SkipLonghornDefaultDisk: true},
			want:    true,
		},
		{
			name:    "witness completes selection without a persistent size",
			install: config.Install{Role: config.RoleWitness},
			want:    true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			assert.Equal(t, testCase.want, DiskSelectionCompleteAfterInstallationDiskConfirmation(testCase.install))
		})
	}
}

func TestDisks(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	st := &State{}

	step, err := describePart(w, cfg, st, StepDisks)
	require.NoError(t, err)
	ids := fieldIDs(step)
	assert.Equal(t, []string{"installationDisk", "skipLonghornDefaultDisk", "dataDisk", "persistentSize"}, ids)
	assert.Equal(t, "/dev/vda", step.Fields[0].Value, "the first disk is the default")
	assert.Equal(t, "vda (system disk)", step.Fields[2].Options[0].Text)
	assert.Equal(t, "500G    ", step.Fields[2].Options[0].Detail, "size, kind and model columns")
	assert.Equal(t, "150Gi", step.Fields[3].Value)

	preview, err := previewPart(w, cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "skipLonghornDefaultDisk": "true"})
	require.NoError(t, err)
	assert.Equal(t, []string{"installationDisk", "skipLonghornDefaultDisk"}, fieldIDs(preview), "skipping hides the data disk")
	assert.Equal(t, DiskNoteSkipLonghorn, preview.Note)

	errs := submit(t, w, cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "dataDisk": "/dev/vda", "persistentSize": "1Gi"})
	assert.Contains(t, errs["persistentSize"], "too small")

	require.Nil(t, submit(t, w, cfg, st, StepDisks, map[string]string{"installationDisk": "/dev/vda", "dataDisk": "/dev/vdb"}))
	assert.Equal(t, "/dev/vdb", cfg.Install.DataDisk)
	assert.Empty(t, cfg.Install.PersistentPartitionSize, "a separate data disk has no persistent size field")
}

func TestDiskDescription(t *testing.T) {
	assert.Equal(t, "ST2000NM0055-1V4, serial ZA1, SATA, 2 partitions: COS_OEM, sda2, holds an earlier Harvester installation.",
		diskDescription(host.Disk{Model: "ST2000NM0055-1V4", Serial: "ZA1", Transport: "sata", Partitions: []string{"COS_OEM", "sda2"}, HasHarvester: true}))
	assert.Equal(t, "no partitions.", diskDescription(host.Disk{}))
	assert.Equal(t, "6 partitions: a, b, c, d and 2 more.",
		diskDescription(host.Disk{Partitions: []string{"a", "b", "c", "d", "e", "f"}}), "long partition lists are cut")
	assert.Equal(t, "virtual disk (virtio), no partitions.", diskDescription(host.Disk{Transport: "virtio", Rotational: true}))
	assert.Empty(t, host.Disk{Transport: "virtio", Rotational: true}.Kind(), "a virtio disk is neither SSD nor HDD")
	o := diskOption(host.Disk{Path: "/dev/nvme0n1", Text: "nvme0n1 1.8T", Model: "Samsung SSD 980", Transport: "nvme"})
	assert.Equal(t, v1.WizardOption{Value: "/dev/nvme0n1", Text: "nvme0n1", Detail: "1.8T  NVMe  Samsung SSD 980",
		Description: "Samsung SSD 980, NVMe, no partitions."}, o)
}
