package session

import (
	"fmt"
	"slices"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepWipeDisks chooses disks with an earlier Harvester installation to
// wipe. It only applies when there are such disks.
const StepWipeDisks = "wipeDisks"

type wipeDisksStep struct {
	w *Wizard
}

func (s wipeDisksStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepWipeDisks, Title: "Wipe disks",
		Note: "Note: These disks hold an earlier Harvester installation. Selected disks are wiped.",
		Fields: []v1.WizardField{{ID: "wipeDisks", Label: "Wipe Disks", Kind: v1.FieldMultiSelect,
			Value: strings.Join(cfg.Install.WipeDisksList, ","), Options: s.w.wipeDiskOptions(cfg)}},
	}, nil
}

func (s wipeDisksStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	selected := splitList(values["wipeDisks"])
	options := s.w.wipeDiskOptions(cfg)
	for _, d := range selected {
		if !slices.ContainsFunc(options, func(o v1.WizardOption) bool { return o.Value == d }) {
			return fieldError("wipeDisks", fmt.Sprintf("%s can't be wiped", d)), nil
		}
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Install.WipeDisksList = selected }), nil
}

// wipeDiskOptions returns the disks with a Harvester installation other
// than the installation and data disks.
func (w *Wizard) wipeDiskOptions(cfg *config.HarvesterConfig) []v1.WizardOption {
	_, installed, err := w.deps.ListDisks()
	if err != nil {
		return nil
	}
	var options []v1.WizardOption
	for _, d := range installed {
		if d.Path != cfg.Install.Device && d.Path != cfg.Install.DataDisk {
			options = append(options, v1.WizardOption{Value: d.Path, Text: d.Text, Detail: d.Model})
		}
	}
	return options
}
