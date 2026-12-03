package session

import (
	"fmt"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// StepDNS sets the DNS servers and applies them to the live system.
const StepDNS = "dns"

type dnsStep struct {
	w *Wizard
}

func (dnsStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepDNS, Title: "DNS servers",
		Fields: []v1.WizardField{
			{ID: "dnsServers", Label: "DNS servers", Kind: v1.FieldText, Value: strings.Join(cfg.OS.DNSNameservers, ","), Placeholder: "from DHCP",
				Help: "Separate servers with commas. Required with a static address; empty with DHCP uses the DHCP servers."},
		}}, nil
}

func (s dnsStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	servers := strings.TrimSpace(values["dnsServers"])
	if cfg.ManagementInterface.Method == config.NetworkMethodStatic && servers == "" {
		return fieldError("dnsServers", "DNS servers are required for static IP address"), nil
	}
	if servers == "" {
		return commitOnly(func(*config.HarvesterConfig, *State) {}), nil
	}
	list := strings.Split(servers, ",")
	if err := validate.IPList(list); err != nil {
		return fieldError("dnsServers", err.Error()), nil
	}
	vlan := cfg.ManagementInterface.VlanID
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := s.w.deps.UpdateDNS(list, vlan); err != nil {
			return nil, fmt.Errorf("Failed to update DNS servers: %v.", err) //nolint:staticcheck // shown to the user as is
		}
		return func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.DNSNameservers = list }, nil
	}}, nil
}

func (dnsStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	draft.OS.DNSNameservers = splitList(values["dnsServers"])
}
