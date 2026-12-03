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
		{ID: "vipMode", Label: "VIP Mode", Kind: v1.FieldSelect, Value: mode, Preview: true, Options: []v1.WizardOption{
			{Value: config.NetworkMethodDHCP, Text: "DHCP"},
			{Value: config.NetworkMethodStatic, Text: "Static"},
		}},
	}
	note := ""
	if mode == config.NetworkMethodDHCP {
		fields = append(fields, v1.WizardField{ID: "vipHwAddr", Label: "MAC Address", Kind: v1.FieldText, Value: cfg.VipHwAddr})
		note = "Note: Optionally, the MAC address of the VIP. A random one is used if empty."
		if cfg.Vip != "" && cfg.VipMode == config.NetworkMethodDHCP {
			note = fmt.Sprintf("VIP %s was obtained through DHCP. %s", cfg.Vip, note)
		}
	} else {
		fields = append(fields, v1.WizardField{ID: "vip", Label: "VIP", Kind: v1.FieldText, Value: cfg.Vip})
	}
	return &v1.WizardStep{ID: StepVIP, Title: "Configure VIP", Note: note, Fields: fields}, nil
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
}
