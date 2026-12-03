package session

import (
	"fmt"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepNTP sets the NTP servers, checks that they answer and enables them
// on the live system.
const StepNTP = "ntp"

const defaultNTPServers = "0.suse.pool.ntp.org"

type ntpStep struct {
	w *Wizard
	// checked is the last value checked; submitting it again keeps it even
	// when the servers can't be reached.
	checked *string
}

func (s *ntpStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	value := strings.Join(cfg.OS.NTPServers, ",")
	if value == "" && s.checked == nil {
		value = defaultNTPServers
	}
	return &v1.WizardStep{ID: StepNTP, Title: "NTP servers",
		Fields: []v1.WizardField{{ID: "ntpServers", Label: "NTP servers", Kind: v1.FieldText, Value: value,
			Help: "Separate servers with commas. The servers are checked before the next page."}}}, nil
}

func (s *ntpStep) submit(_ *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	servers := values["ntpServers"]
	list := splitList(servers)
	commit := func(cfg *config.HarvesterConfig, _ *State) { cfg.OS.NTPServers = list }
	// When the servers can't be reached and the user submits them again,
	// continue with them.
	if s.checked != nil && *s.checked == servers {
		return commitOnly(commit), nil
	}
	if strings.TrimSpace(servers) != servers {
		return fieldError("ntpServers", "There is space in input."), nil
	}
	checked := servers
	s.checked = &checked
	if servers == "" {
		return fieldError("ntpServers", "Empty NTP Server is not recommended. Submit again to use current configuration anyway."), nil
	}
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := s.w.deps.CheckNTP(list); err != nil {
			return nil, fmt.Errorf("Failed to reach NTP servers: %v. Submit again to use current configuration anyway, or change the value to revalidate.", err) //nolint:staticcheck // shown to the user as is
		}
		if err := s.w.deps.EnableNTP(list); err != nil {
			return nil, fmt.Errorf("Failed to enable NTP servers: %v. Submit again to proceed.", err) //nolint:staticcheck // shown to the user as is
		}
		return commit, nil
	}}, nil
}
