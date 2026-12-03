package session

import (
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
	return &v1.WizardStep{ID: StepHostname, Title: "Configure hostname for this instance", Fields: []v1.WizardField{
		{ID: "hostname", Label: "HostName", Kind: v1.FieldText, Value: hostname},
	}}, nil
}

func (hostnameStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	hostname := values["hostname"]
	if hostname == "" {
		return fieldError("hostname", "Must specify hostname."), nil
	}
	if errs := validation.IsDNS1123Subdomain(hostname); len(errs) > 0 {
		return fieldError("hostname", "Invalid hostname. A lowercase RFC 1123 subdomain must consist of lower case alphanumeric characters, '-' or '.'."), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) { cfg.Hostname = hostname }), nil
}
