package session

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/util"
)

// StepDisks chooses the installation disk, the data disk and the size of
// the persistent partition.
const StepDisks = "disks"

type disksStep struct {
	w *Wizard
	// lastDataDisk is restored when the user leaves the witness role or
	// stops skipping the Longhorn default disk.
	lastDataDisk string
}

func (s *disksStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	options, err := s.diskOptions()
	if err != nil {
		return nil, err
	}
	install := cfg.Install
	if install.Device == "" && len(options) > 0 {
		install.Device = options[0].Value
	}
	if install.DataDisk == "" && !install.SkipLonghornDefaultDisk && install.Role != config.RoleWitness {
		install.DataDisk = RestoredDataDisk(s.lastDataDisk, install.Device)
	}
	page := DiskPageState(install, len(options))

	desc := &v1.WizardStep{ID: StepDisks, Title: "Choose installation target and data disk. Device will be formatted", Note: page.Note}
	for _, field := range page.Fields {
		switch field {
		case DiskFieldInstallationDisk:
			desc.Fields = append(desc.Fields, v1.WizardField{ID: string(field), Label: "Installation disk", Kind: v1.FieldSelect,
				Value: install.Device, Options: options, Preview: true})
		case DiskFieldSkipLonghornDefaultDisk:
			desc.Fields = append(desc.Fields, v1.WizardField{ID: string(field), Label: "Longhorn disk", Kind: v1.FieldSelect,
				Value: strconv.FormatBool(install.SkipLonghornDefaultDisk), Preview: true, Options: []v1.WizardOption{
					{Value: "false", Text: "Create default disk"},
					{Value: "true", Text: "Skip default disk"},
				}})
		case DiskFieldDataDisk:
			dataOptions := slices.Clone(options)
			for i := range dataOptions {
				if dataOptions[i].Value == install.Device {
					dataOptions[i].Text += " (system disk)"
				}
			}
			desc.Fields = append(desc.Fields, v1.WizardField{ID: string(field), Label: "Data disk", Kind: v1.FieldSelect,
				Value: install.DataDisk, Options: dataOptions, Preview: true})
		case DiskFieldPersistentSize:
			size := install.PersistentPartitionSize
			if size == "" {
				size = s.defaultPersistentSize(install.Device)
			}
			desc.Fields = append(desc.Fields, v1.WizardField{ID: string(field), Label: "Persistent size", Kind: v1.FieldText, Value: size})
		}
	}
	return desc, nil
}

func (s *disksStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	options, err := s.diskOptions()
	if err != nil {
		return nil, err
	}
	isDisk := func(path string) bool {
		return slices.ContainsFunc(options, func(o v1.WizardOption) bool { return o.Value == path })
	}
	draft, err := cfg.DeepCopy()
	if err != nil {
		return nil, err
	}
	setDisks(draft, values)
	install := draft.Install
	if !isDisk(install.Device) {
		return fieldError(string(DiskFieldInstallationDisk), "Choose an installation disk"), nil
	}
	if install.DataDisk != "" && !isDisk(install.DataDisk) {
		return fieldError(string(DiskFieldDataDisk), "Choose a data disk"), nil
	}
	if install.DataDisk == "" && !install.SkipLonghornDefaultDisk && install.Role != config.RoleWitness {
		install.DataDisk = install.Device
	}
	if !cfg.SkipChecks {
		if err := s.w.deps.CheckDiskSizes(install); err != nil {
			return fieldError(string(DiskFieldInstallationDisk), err.Error()), nil
		}
	}
	persistentSize := ""
	if slices.Contains(DiskFields(install, len(options)), DiskFieldPersistentSize) {
		persistentSize = strings.TrimSpace(values[string(DiskFieldPersistentSize)])
		if RequiresPersistentSizeValidation(install) && (install.DataDisk == "" || install.DataDisk == install.Device) {
			diskSize, err := s.w.deps.DiskSizeBytes(install.Device)
			if err != nil {
				return nil, err
			}
			if _, err := util.ParsePartitionSize(diskSize, persistentSize, cfg.SkipChecks); err != nil {
				return fieldError(string(DiskFieldPersistentSize), err.Error()), nil
			}
		}
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		if cfg.Install.DataDisk != "" && install.DataDisk == "" {
			// Restored if the user leaves the witness role or skip.
			s.w.mu.Lock()
			s.lastDataDisk = cfg.Install.DataDisk
			s.w.mu.Unlock()
		}
		cfg.Install.Device = install.Device
		cfg.Install.DataDisk = install.DataDisk
		cfg.Install.SkipLonghornDefaultDisk = install.SkipLonghornDefaultDisk
		cfg.Install.PersistentPartitionSize = persistentSize
		// Wiping the chosen disks is not allowed.
		cfg.Install.WipeDisksList = slices.DeleteFunc(slices.Clone(cfg.Install.WipeDisksList), func(d string) bool {
			return d == install.Device || d == install.DataDisk
		})
	}), nil
}

func (s *disksStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	setDisks(draft, values)
}

func (s *disksStep) diskOptions() ([]v1.WizardOption, error) {
	all, _, err := s.w.deps.ListDisks()
	if err != nil {
		return nil, err
	}
	options := make([]v1.WizardOption, 0, len(all))
	for _, d := range all {
		options = append(options, diskOption(d))
	}
	return options, nil
}

func (s *disksStep) defaultPersistentSize(dev string) string {
	bytes, err := s.w.deps.DiskSizeBytes(dev)
	if err != nil {
		return ""
	}
	size := util.ByteToGi(uint64(float64(bytes) * config.DefaultPersistentPercentageNum))
	if size < config.PersistentSizeMinGiB {
		size = config.PersistentSizeMinGiB
	}
	return fmt.Sprintf("%dGi", size)
}

// setDisks sets the disk choices in cfg, for a preview or a commit.
func setDisks(cfg *config.HarvesterConfig, values map[string]string) {
	cfg.Install.Device = values[string(DiskFieldInstallationDisk)]
	cfg.Install.SkipLonghornDefaultDisk = values[string(DiskFieldSkipLonghornDefaultDisk)] == "true"
	cfg.Install.DataDisk = values[string(DiskFieldDataDisk)]
	if cfg.Install.Role == config.RoleWitness || cfg.Install.SkipLonghornDefaultDisk {
		cfg.Install.DataDisk = ""
	}
}

// The rules of the disk page: which fields it shows and how the data disk
// follows the other choices.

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

// diskOption is a disk as a choice: its name, with its size, kind and
// model as the detail (columns separated by two spaces), and the rest of
// what is known about it as the description.
func diskOption(d host.Disk) v1.WizardOption {
	name, size, _ := strings.Cut(d.Text, " ")
	return v1.WizardOption{
		Value:       d.Path,
		Text:        name,
		Detail:      strings.Join([]string{size, d.Kind(), d.Model}, "  "),
		Description: diskDescription(d),
	}
}

// transportText names how a disk is attached.
func transportText(transport string) string {
	switch transport {
	case "nvme":
		return "NVMe"
	case "iscsi":
		return "iSCSI"
	case "virtio":
		return "virtual disk (virtio)"
	}
	return strings.ToUpper(transport)
}

// diskDescription describes a disk: model, serial number, how it is
// attached, its partitions and whether it holds Harvester.
func diskDescription(d host.Disk) string {
	var parts []string
	if d.Model != "" {
		parts = append(parts, d.Model)
	}
	if d.Serial != "" {
		parts = append(parts, "serial "+d.Serial)
	}
	if t := transportText(d.Transport); t != "" {
		parts = append(parts, t)
	}
	switch n := len(d.Partitions); {
	case n == 0:
		parts = append(parts, "no partitions")
	case n <= 4:
		parts = append(parts, fmt.Sprintf("%d partitions: %s", n, strings.Join(d.Partitions, ", ")))
	default:
		parts = append(parts, fmt.Sprintf("%d partitions: %s and %d more", n, strings.Join(d.Partitions[:4], ", "), n-4))
	}
	if d.HasHarvester {
		parts = append(parts, "holds an earlier Harvester installation")
	}
	return strings.Join(parts, ", ") + "."
}
