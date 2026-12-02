package session

import (
	"fmt"
	"os"

	"github.com/sirupsen/logrus"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/preflight"
)

// Mode is what the installer shows when it starts.
type Mode string

const (
	// ModeInstall is the install wizard, also used to configure a node
	// where Harvester is installed but not configured yet.
	ModeInstall Mode = "install"
	// ModeDashboard is the status dashboard of an installed node.
	ModeDashboard Mode = "dashboard"
)

// State is the installer state that is not part of the Harvester config.
type State struct {
	// AlreadyInstalled is true when Harvester is installed and only needs
	// to be configured.
	AlreadyInstalled bool
	// InstallModeOnly is true when only the Harvester binaries are
	// installed, without configuring a cluster.
	InstallModeOnly bool
	// PreflightWarnings are the warnings of the hardware checks.
	PreflightWarnings []string
	// PreflightAck is true when the user accepted the preflight warnings.
	PreflightAck bool
}

// Start decides the mode at start-up. dashboard is true when the installer
// runs on an installed node (HARVESTER_DASHBOARD=true); the config of an
// installed node then replaces cfg, and the dashboard is shown if the node
// joined or created a cluster. On a node where Harvester is installed but
// not configured, st.AlreadyInstalled is set. Otherwise the hardware
// preflight checks run and their warnings are added to st.
func Start(cfg *config.HarvesterConfig, dashboard bool, st *State) (*config.HarvesterConfig, Mode, error) {
	mode := ModeInstall
	preflightCheck := true

	if dashboard {
		installed, err := LoadInstalledConfig()
		if err != nil {
			return nil, "", err
		}
		if installed != nil {
			cfg = installed
		}
		if cfg.Install.Mode == config.ModeCreate || cfg.Install.Mode == config.ModeJoin {
			mode = ModeDashboard
			// no need to do preflight check after the node is installed, it runs the dashboard directly
			preflightCheck = false
		}
	}

	// installModeBoot is used to control options in the install wizard
	if cfg.Install.Mode == config.ModeInstall {
		logrus.Info("harvester already installed")
		st.AlreadyInstalled = true
		cfg.Install.Mode = ""
		preflightCheck = false
	}

	if preflightCheck {
		st.PreflightWarnings = append(st.PreflightWarnings, PreflightWarnings()...)
	}
	return cfg, mode, nil
}

// PreflightWarnings runs the hardware preflight checks and returns their
// warnings. Checks that fail to run are logged.
func PreflightWarnings() []string {
	var warnings []string
	checks := []preflight.Check{
		preflight.BIOSCheck{},
		preflight.CPUCheck{},
		preflight.MemoryCheck{},
		preflight.VirtCheck{},
		preflight.KVMHostCheck{},
	}
	for _, c := range checks {
		msg, err := c.Run()
		if err != nil {
			// Preflight checks that fail to run at all are
			// logged, rather than killing the installer
			logrus.Error(err)
			continue
		}
		if len(msg) > 0 {
			warnings = append(warnings, msg)
		}
	}
	return warnings
}

// LoadInstalledConfig loads the Harvester config of an installed node. It
// returns nil if there is none.
func LoadInstalledConfig() (*config.HarvesterConfig, error) {
	content, err := os.ReadFile(engine.HarvesterConfigPath)
	if err != nil {
		if os.IsNotExist(err) {
			logrus.Infof("no existing harvester config detected in %s", engine.HarvesterConfigPath)
			return nil, nil
		}
		return nil, fmt.Errorf("unable to read default harvester.config file %s: %v", engine.HarvesterConfigPath, err)
	}

	/*
		Previously, we used yaml.Unmarshal to parse the Harvester configuration.
		We have now switched to using LoadHarvesterConfig for parsing.
		However, there is an inconsistency issue with struct tags when using LoadHarvesterConfig.

		For example:

		In /oem/harvester.config:
		```
		os:
		  externalstorage:
		    enabled: true
		kubeovnoperatorchartversion: 1.13.13
		```

		With yaml.Unmarshal:
		- the field `ExternalStorage.Enabled` resolves to true
		- the field `KubeovnOperatorChartVersion` resolves to "1.13.13"

		With LoadHarvesterConfig:
		- the field `ExternalStorage.Enabled` resolves to false
		- the field `KubeovnOperatorChartVersion` resolves to ""

		LoadHarvesterConfig expects field names like "kubeovnChartVersion" and "externalStorageConfig".
		This case occurs because the yaml and json tags are inconsistent in the HarvesterConfig struct.
		However, we want the configuration to be loaded in a consistent way, so we choose LoadHarvesterConfig here.
		Additionally, this code is only used in the Harvester console and should not affect other components.

		Reference: https://github.com/harvester/harvester-installer/pull/1160
	*/

	conf, err := config.LoadHarvesterConfig(content)
	if err != nil {
		return nil, fmt.Errorf("failed to load harvester config from %s: %v", engine.HarvesterConfigPath, err)
	}
	return conf, nil
}

// ApplyBootConfig sets the default kernel modules and merges the configs
// given at boot into cfg: the cloud-init user data on a node that is
// installed but not configured, and the harvester.* kernel parameters. It
// returns true when the install should start without the wizard: for an
// automatic configuration of an installed node, or for an automatic install
// on the first console. Merging the kernel parameters can fail; the error is
// returned and cfg is then incomplete. Other errors are logged.
// firstConsole reports whether this installer runs on the first console; it
// is only called for an automatic install, which starts on the first
// console only.
func ApplyBootConfig(cfg *config.HarvesterConfig, st *State, firstConsole func() bool) (bool, error) {
	startInstall := false
	cfg.OS.Modules = []string{"kvm", "vhost_net"}

	// if already installed then lets check if cloud init allows us to provision
	if st.AlreadyInstalled {
		if err := mergeCloudInit(cfg); err != nil {
			logrus.Errorf("error merging cloud-config")
		}
		logrus.Infof("already install value post config merge: %v", cfg.Automatic)
		// if already installed and automatic installation is set to true
		// configure node directly
		if cfg.Automatic {
			startInstall = true
		}
	}

	if bootConfig, err := config.ReadConfig(); err == nil {
		if err := cfg.Merge(bootConfig); err != nil {
			return false, err
		}
		if bootConfig.Install.Automatic && firstConsole() {
			logrus.Info("Start automatic installation...")
			// setup InstallMode to ensure that during automatic install
			// we are only copying binaries and ignoring network / rancherd setup
			// needed for generating pre-installed qcow2 image
			if cfg.Install.Mode == config.ModeInstall && !st.AlreadyInstalled {
				st.InstallModeOnly = true
			}
			startInstall = true
		}
	} else {
		logrus.Errorf("automatic install failed: %v\n", err)
	}

	// add SchemeVersion in non-automatic mode
	// in automatic mode, SchemeVersion should be from config.yaml directly
	if !cfg.Install.Automatic {
		cfg.SchemeVersion = config.SchemeVersion
	}
	return startInstall, nil
}

func mergeCloudInit(c *config.HarvesterConfig) error {
	cloudConfig, err := config.ReadUserDataConfig()
	if err != nil {
		return err
	}
	if cloudConfig.Install.Automatic {
		if err = c.Merge(cloudConfig); err != nil {
			return err
		}
		if cloudConfig.OS.Hostname != "" {
			c.OS.Hostname = cloudConfig.OS.Hostname
		}
		if cloudConfig.OS.Password != "" {
			c.OS.Password = cloudConfig.OS.Password
		}
	}

	return nil
}

// RunOptions returns the engine.Run options from the state.
func (st *State) RunOptions() engine.RunOptions {
	return engine.RunOptions{
		InstallOptions:    engine.InstallOptions{InstallModeOnly: st.InstallModeOnly},
		AlreadyInstalled:  st.AlreadyInstalled,
		PreflightWarnings: st.PreflightWarnings,
		PreflightAck:      st.PreflightAck,
	}
}
