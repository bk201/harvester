package session

import (
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepProxy sets the HTTP proxy that the installer uses.
const StepProxy = "proxy"

type proxyStep struct {
	w *Wizard
}

func (s proxyStep) describe(_ *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	return &v1.WizardStep{ID: StepProxy, Title: "Optional: configure proxy", Note: `Note: In the form of "http://[[user][:pass]@]host[:port]/".`,
		Fields: []v1.WizardField{{ID: "proxy", Label: "Proxy address", Kind: v1.FieldText, Value: s.w.deps.Proxy()}}}, nil
}

func (s proxyStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	proxy := strings.TrimSpace(values["proxy"])
	return &Submission{Run: func() (Commit, error) {
		return func(*config.HarvesterConfig, *State) {}, s.w.deps.SetProxy(proxy)
	}}, nil
}
