package session

import (
	"fmt"
	"os"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepConfirm shows the choices of the other steps. Submitting it starts
// the install.
const StepConfirm = "confirm"

type confirmStep struct{}

func (confirmStep) describe(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	installBytes, err := config.PrintInstall(*cfg)
	if err != nil {
		return nil, err
	}
	options := fmt.Sprintf("install mode: %v\n", cfg.Install.Mode)
	if !st.InstallModeOnly {
		options += fmt.Sprintf("install role: %v\n", cfg.Install.Role)
	}
	options += fmt.Sprintf("hostname: %v\n", cfg.OS.Hostname)
	if len(cfg.OS.DNSNameservers) > 0 {
		options += fmt.Sprintf("dns servers: %v\n", strings.Join(cfg.OS.DNSNameservers, ","))
	}
	if len(cfg.OS.NTPServers) > 0 {
		options += fmt.Sprintf("ntp servers: %v\n", strings.Join(cfg.OS.NTPServers, ","))
	}
	if proxy := os.Getenv("HTTP_PROXY"); proxy != "" {
		options += fmt.Sprintf("proxy address: %v\n", proxy)
	}
	if cfg.OS.SSHD.SFTP {
		options += "SFTP: enabled\n"
	}
	if cfg.OS.SSHD.DisablePasswordAuth {
		options += "disable SSH password auth: yes\n"
	}
	options += string(installBytes)
	switch {
	case st.AlreadyInstalled:
		options += "\nHarvester is already installed. It will be configured with the above configuration. Continue?"
	case st.InstallModeOnly:
		options += "\nHarvester will be copied to local disk. No configuration will be performed. Continue?"
	default:
		options += "\nYour disk will be formatted and Harvester will be installed with the above configuration. Continue?"
	}
	return &v1.WizardStep{ID: StepConfirm, Title: "Confirm installation options", Note: options}, nil
}

func (confirmStep) submit(_ *config.HarvesterConfig, _ *State, _ map[string]string) (*Submission, error) {
	return commitOnly(func(*config.HarvesterConfig, *State) {}), nil
}
