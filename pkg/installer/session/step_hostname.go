package session

import (
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"k8s.io/apimachinery/pkg/util/validation"
)

// StepHostname sets the hostname of the node.
const StepHostname = "hostname"

type hostnameStep struct {
	w *Wizard
}

func (s hostnameStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	hostname := cfg.Hostname
	if hostname == "" {
		suggested := config.NewHarvesterConfig()
		s.w.deps.SuggestHostname(suggested)
		hostname = suggested.Hostname
	}
	return &v1.WizardStep{ID: StepHostname, Title: "Hostname", Fields: []v1.WizardField{
		{ID: "hostname", Label: "Hostname", Kind: v1.FieldText, Value: hostname, Placeholder: "from DHCP, or generated",
			Help: "A lowercase name of letters, digits, '-' and '.'. Empty: the name from DHCP, or a generated one."},
	}}, nil
}

func (s hostnameStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	hostname := strings.TrimSpace(values["hostname"])
	if hostname == "" {
		// The network is set up first on the same page, so DHCP may have
		// given a name by the time this runs.
		return &Submission{Run: func() (Commit, error) {
			suggested := config.NewHarvesterConfig()
			s.w.deps.SuggestHostname(suggested)
			name := suggested.Hostname
			if name == "" {
				name = s.w.deps.GenerateHostname()
			}
			return func(cfg *config.HarvesterConfig, _ *State) { cfg.Hostname = name }, nil
		}}, nil
	}
	if errs := validation.IsDNS1123Subdomain(hostname); len(errs) > 0 {
		return fieldError("hostname", "Invalid hostname. A lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.'."), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Hostname = hostname }), nil
}

func (hostnameStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	draft.Hostname = strings.TrimSpace(values["hostname"])
}
