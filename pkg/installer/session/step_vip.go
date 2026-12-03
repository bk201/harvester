package session

import (
	"fmt"
	"net"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
)

// StepVIP sets the virtual IP of a new cluster, static or through DHCP.
const StepVIP = "vip"

type vipStep struct {
	w *Wizard
}

func (vipStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	mode := cfg.VipMode
	if mode == "" {
		mode = config.NetworkMethodDHCP
	}
	fields := []v1.WizardField{
		{ID: "vipMode", Label: "VIP mode", Kind: v1.FieldSelect, Value: mode, Preview: true, Options: []v1.WizardOption{
			{Value: config.NetworkMethodDHCP, Text: "DHCP"},
			{Value: config.NetworkMethodStatic, Text: "Static"},
		}},
	}
	fields[0].Help = "The address of the cluster's management interface, moved to another node when this one fails."
	if mode == config.NetworkMethodDHCP {
		help := "The MAC address the VIP is requested for. Empty: a random one."
		if cfg.Vip != "" && cfg.VipMode == config.NetworkMethodDHCP {
			help = fmt.Sprintf("DHCP gave the VIP %s. %s", cfg.Vip, help)
		}
		fields = append(fields, v1.WizardField{ID: "vipHwAddr", Label: "VIP MAC address", Kind: v1.FieldText, Value: cfg.VipHwAddr,
			Placeholder: "random", Help: help})
	} else {
		fields = append(fields, v1.WizardField{ID: "vip", Label: "VIP", Kind: v1.FieldText, Value: cfg.Vip,
			Help: "An unused IPv4 address in the management network."})
	}
	return &v1.WizardStep{ID: StepVIP, Title: "Virtual IP", Fields: fields}, nil
}

func (s vipStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	switch values["vipMode"] {
	case config.NetworkMethodDHCP:
		hwAddr := strings.TrimSpace(values["vipHwAddr"])
		if hwAddr != "" {
			if _, err := net.ParseMAC(hwAddr); err != nil {
				return fieldError("vipHwAddr", fmt.Sprintf("Invalid MAC address: %s", hwAddr)), nil
			}
		}
		iface := host.ManagementInterfaceName(cfg.ManagementInterface)
		return &Submission{Async: true, Run: func() (Commit, error) {
			vip, err := s.w.deps.VIPThroughDHCP(iface, hwAddr)
			if err != nil {
				return nil, err
			}
			return func(cfg *config.HarvesterConfig, _ *State) {
				cfg.Vip, cfg.VipHwAddr, cfg.VipMode = vip.IPv4Addr, vip.HwAddr, config.NetworkMethodDHCP
			}, nil
		}}, nil
	case config.NetworkMethodStatic:
		vip := strings.TrimSpace(values["vip"])
		if net.ParseIP(vip) == nil {
			return fieldError("vip", fmt.Sprintf("Invalid VIP: %s", vip)), nil
		}
		if vip == cfg.ManagementInterface.IP {
			return fieldError("vip", "VIP must not be the same as management NIC's IP"), nil
		}
		return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
			cfg.Vip, cfg.VipHwAddr, cfg.VipMode = vip, "", config.NetworkMethodStatic
		}), nil
	}
	return fieldError("vipMode", "Choose a VIP mode"), nil
}

func (vipStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	draft.VipMode = values["vipMode"]
	if draft.VipMode == config.NetworkMethodStatic {
		draft.Vip = strings.TrimSpace(values["vip"])
	}
}
