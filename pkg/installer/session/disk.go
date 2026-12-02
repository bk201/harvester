package session

import (
	"slices"

	"github.com/harvester/harvester/pkg/installer/config"
)

// DiskField is a field of the disk step of the wizard.
type DiskField string

const (
	DiskFieldInstallationDisk        DiskField = "installationDisk"
	DiskFieldSkipLonghornDefaultDisk DiskField = "skipLonghornDefaultDisk"
	DiskFieldDataDisk                DiskField = "dataDisk"
	DiskFieldPersistentSize          DiskField = "persistentSize"
)

// Notes of the disk step.
const (
	DiskNotePersistentSize = "Note: persistent partition stores data like system package and container images, not the VM data. \nYou can specify a size like 200Gi or 153600Mi. \nLeave it blank to use the default value."
	DiskNoteSkipLonghorn   = "Note: No Longhorn default disk will be created on this node. All remaining space stays in COS_PERSISTENT.\nYou can add a Longhorn disk after install."
	DiskNoteCreateLonghorn = "Note: The remaining space on the data disk is used as the Longhorn default disk."
)

// DiskFields returns the fields of the disk step, in order, for the install
// settings and the number of disks.
func DiskFields(install config.Install, diskCount int) []DiskField {
	if install.Role == config.RoleWitness {
		return []DiskField{DiskFieldInstallationDisk}
	}

	fields := []DiskField{DiskFieldInstallationDisk, DiskFieldSkipLonghornDefaultDisk}
	if diskCount > 1 && !install.SkipLonghornDefaultDisk {
		fields = append(fields, DiskFieldDataDisk)
	}
	if !install.SkipLonghornDefaultDisk && (diskCount == 1 || install.DataDisk == install.Device) {
		fields = append(fields, DiskFieldPersistentSize)
	}
	return fields
}

// DiskPage is the fields and the note of the disk step.
type DiskPage struct {
	Fields []DiskField
	Note   string
}

// DiskPageState returns the fields of the disk step and the note that
// explains what the current choices do to the installation disk.
func DiskPageState(install config.Install, diskCount int) DiskPage {
	state := DiskPage{Fields: DiskFields(install, diskCount)}
	if install.Role == config.RoleWitness {
		return state
	}
	if install.SkipLonghornDefaultDisk {
		state.Note = DiskNoteSkipLonghorn
	} else if slices.Contains(state.Fields, DiskFieldPersistentSize) {
		state.Note = DiskNotePersistentSize
	} else {
		state.Note = DiskNoteCreateLonghorn
	}
	return state
}

// DataDiskShown is true when the disk step shows the data disk field.
func DataDiskShown(install config.Install, diskCount int) bool {
	return slices.Contains(DiskFields(install, diskCount), DiskFieldDataDisk)
}

// DiskReviewFields returns the fields to show again after the Longhorn
// default disk selection changed, ending with that selector so it keeps the
// focus.
func DiskReviewFields(install config.Install, diskCount int) []DiskField {
	visible := DiskFields(install, diskCount)
	if len(visible) <= 2 {
		return []DiskField{DiskFieldSkipLonghornDefaultDisk}
	}
	return append(visible[2:], DiskFieldSkipLonghornDefaultDisk)
}

// JoinNeedsDiskSelection is true when joining a cluster needs the disk
// step, which is when Harvester is not installed yet.
func JoinNeedsDiskSelection(installed bool) bool {
	return !installed
}

// RestoredDataDisk returns the data disk to restore: the previous choice,
// or else the installation disk.
func RestoredDataDisk(previousDataDisk, installationDisk string) string {
	if previousDataDisk != "" {
		return previousDataDisk
	}
	return installationDisk
}

// NextFieldAfterDataDiskSelection returns the field that follows the data
// disk selection, or "" if there is none.
func NextFieldAfterDataDiskSelection(installationDisk, dataDisk string) DiskField {
	if installationDisk == dataDisk {
		return DiskFieldPersistentSize
	}
	return ""
}

// DataDisksForLonghornDefaultDiskSelection returns the data disk and the
// remembered data disk after the Longhorn default disk selection changed
// from wasSkipping to isSkipping. Skipping clears the data disk and
// remembers it; leaving skip restores it.
func DataDisksForLonghornDefaultDiskSelection(wasSkipping, isSkipping bool, currentDataDisk, rememberedDataDisk, installationDisk string) (string, string) {
	if isSkipping {
		if !wasSkipping {
			rememberedDataDisk = currentDataDisk
		}
		return "", rememberedDataDisk
	}
	if wasSkipping {
		return RestoredDataDisk(rememberedDataDisk, installationDisk), rememberedDataDisk
	}
	return currentDataDisk, rememberedDataDisk
}

// RequiresPersistentSizeValidation is true when the persistent size is
// shown and must be validated.
func RequiresPersistentSizeValidation(install config.Install) bool {
	return install.Role != config.RoleWitness && !install.SkipLonghornDefaultDisk
}

// DiskSelectionCompleteAfterInstallationDiskConfirmation is true when
// confirming the installation disk completes the disk step.
func DiskSelectionCompleteAfterInstallationDiskConfirmation(install config.Install) bool {
	return install.Role == config.RoleWitness || install.SkipLonghornDefaultDisk
}
