package session

import (
	"fmt"
	"slices"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepAddons chooses the built-in addons to enable when a new cluster is
// created (install.addons).
const StepAddons = "addons"

// addon is a built-in addon, from addons/built-in in this repository.
type addon struct {
	// key is the addon's key in install.addons, as its template reads it.
	key  string
	name string
	// stage is the maturity from the addon's metadata.yaml.
	stage       string
	description string
}

// builtinAddons are the addons in the ISO; a test keeps them in line with
// addons/built-in.
var builtinAddons = []addon{
	{key: "rancher_monitoring", name: "rancher-monitoring", stage: "ga",
		description: "Collects metrics with Prometheus and shows dashboards in Grafana."},
	{key: "rancher_logging", name: "rancher-logging", stage: "ga",
		description: "Collects and forwards the logs and events of the cluster."},
	{key: "harvester_vm_import_controller", name: "vm-import-controller", stage: "ga",
		description: "Imports virtual machines from VMware and OpenStack."},
	{key: "harvester_pcidevices_controller", name: "pcidevices-controller", stage: "ga",
		description: "Passes PCI devices, USB devices and vGPUs through to virtual machines."},
	{key: "nvidia_driver_toolkit", name: "nvidia-driver-toolkit", stage: "ga",
		description: "Installs the NVIDIA driver for vGPU support."},
	{key: "harvester_seeder", name: "harvester-seeder", stage: "ga",
		description: "Manages the power of nodes through IPMI and Redfish, and finds hardware events."},
	{key: "descheduler", name: "descheduler", stage: "experimental",
		description: "Moves virtual machines to balance the load of the nodes."},
	{key: "kubeovn_operator", name: "kubeovn-operator", stage: "experimental",
		description: "Deploys Kube-OVN for overlay networks."},
}

type addonsStep struct{}

func (addonsStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	options := make([]v1.WizardOption, 0, len(builtinAddons))
	var enabled []string
	for _, a := range builtinAddons {
		stage := "GA"
		if a.stage != "ga" {
			stage = a.stage
		}
		options = append(options, v1.WizardOption{Value: a.key, Text: a.name, Detail: stage, Description: a.description})
		if cfg.Install.Addons[a.key].Enabled {
			enabled = append(enabled, a.key)
		}
	}
	return &v1.WizardStep{ID: StepAddons, Title: "Addons", Fields: []v1.WizardField{
		{ID: "addons", Label: "Enabled addons", Kind: v1.FieldMultiSelect, Value: strings.Join(enabled, ","), Options: options},
	}, Note: "Addons can also be enabled or disabled later in the Harvester UI, under Advanced > Add-ons."}, nil
}

func (addonsStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	selected := splitList(values["addons"])
	for _, key := range selected {
		if !slices.ContainsFunc(builtinAddons, func(a addon) bool { return a.key == key }) {
			return fieldError("addons", fmt.Sprintf("Unknown addon %s", key)), nil
		}
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		if cfg.Install.Addons == nil {
			cfg.Install.Addons = map[string]config.Addon{}
		}
		// Keep the values of addons that a remote config may have set.
		for _, a := range builtinAddons {
			addon := cfg.Install.Addons[a.key]
			addon.Enabled = slices.Contains(selected, a.key)
			if !addon.Enabled && addon.ValuesContent == "" {
				delete(cfg.Install.Addons, a.key)
				continue
			}
			cfg.Install.Addons[a.key] = addon
		}
	}), nil
}

// enabledAddons returns the names of the enabled built-in addons.
func enabledAddons(cfg *config.HarvesterConfig) []string {
	var names []string
	for _, a := range builtinAddons {
		if cfg.Install.Addons[a.key].Enabled {
			names = append(names, a.name)
		}
	}
	return names
}
