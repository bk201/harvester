package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sirupsen/logrus"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/preflight"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// ErrMsgNoDefaultRoute is shown when DHCP gave no default route.
const ErrMsgNoDefaultRoute string = "No default route found. Please check the router setting on the DHCP server."

// RunOptions are the inputs of Run that come from the session rather than
// the config.
type RunOptions struct {
	InstallOptions
	// AlreadyInstalled is true when Harvester is installed and only needs
	// to be configured.
	AlreadyInstalled bool
	// PreflightWarnings are the warnings of the hardware checks. Run adds
	// the network speed warnings.
	PreflightWarnings []string
	// PreflightAck is true when the user accepted the preflight warnings.
	PreflightAck bool
	// ListDisks returns the paths of the disks the config may use.
	ListDisks func() ([]string, error)
}

// Run completes the config and checks it, then installs Harvester or
// configures the installed node. It fetches and merges the remote config,
// applies the management network for automatic installs, gets the VIP
// through DHCP, fills in the hostname and console, and runs the preflight,
// default route and config checks. Every error is printed to out before it
// is returned.
func Run(out Output, cfg *config.HarvesterConfig, opts RunOptions) error {
	fail := func(msg string) error {
		out.Println(msg)
		return errors.New(msg)
	}

	// Legacy BIOS systems are no longer supported
	biosCheck := preflight.BIOSCheck{}
	if msg, _ := biosCheck.Run(); len(msg) > 0 {
		logrus.Error(msg)
		return fail(msg)
	}

	// in alreadyInstalled mode and auto configuration, the network is not available
	if opts.AlreadyInstalled && cfg.Automatic && cfg.ManagementInterface.Method == "dhcp" {
		configureInstallModeDHCP(out, cfg)
	}

	// Need to merge remote config first
	logrus.Info("Local config: ", cfg)
	if cfg.Install.ConfigURL != "" {
		out.Println(fmt.Sprintf("Fetching %s...", cfg.Install.ConfigURL))
		remoteConfig, err := RetryRemoteConfig(cfg.Install.ConfigURL, out)
		if err != nil {
			logrus.Error(err)
			return fail(err.Error())
		}
		logrus.Info("Remote config: ", remoteConfig)
		if err := cfg.Merge(*remoteConfig); err != nil {
			return fail(fmt.Sprintf("fail to merge config: %s", err))
		}
		logrus.Info("Local config (merged): ", cfg)
	}

	// case insensitive for network method and vip mode
	cfg.ManagementInterface.Method = strings.ToLower(cfg.ManagementInterface.Method)
	cfg.VipMode = strings.ToLower(cfg.VipMode)

	// lookup MAC Address to populate device names where needed
	// lookup device name to populate MAC Address
	// This needs to happen early, before a possible call to
	// host.ApplyNetworks() in the DHCP case.
	for i := range cfg.ManagementInterface.Interfaces {
		if err := cfg.ManagementInterface.Interfaces[i].FindNetworkInterfaceNameAndHwAddr(); err != nil {
			logrus.Error(err)
			return fail(err.Error())
		}
	}

	if cfg.Automatic && cfg.Install.ManagementInterface.Method == config.NetworkMethodDHCP {
		// Only need to do this for automatic installs, as manual installs will
		// have already run host.ApplyNetworks()
		out.Println("Configuring network...")
		if err := host.ApplyNetworks(cfg.ManagementInterface, cfg.Hostname, cfg.Install.IsIPv6Enabled()); err != nil {
			return fail(fmt.Sprintf("Can't apply networks: %s", err))
		}
	}

	if needToGetVIPFromDHCP(cfg.VipMode, cfg.Vip, cfg.VipHwAddr) {
		vip, err := host.GetVIPThroughDHCP(host.ManagementInterfaceName(cfg.ManagementInterface), "")
		if err != nil {
			return fail(fmt.Sprintf("fail to get vip: %s", err))
		}
		cfg.Vip = vip.IPv4Addr
		cfg.VipHwAddr = vip.HwAddr
	}

	// If no hostname was provided in the config, this function will
	// default the hostname to either what's supplied by the DHCP sever,
	// or a randomly generated name.
	host.CheckDHCPHostname(cfg, true)

	if cfg.TTY == "" {
		cfg.TTY = host.FirstConsoleTTY()
	}
	if cfg.ServerURL != "" {
		formatted, err := validate.ServerURL(cfg.ServerURL)
		if err != nil {
			return fail(fmt.Sprintf("server url invalid: %s", err))
		}
		cfg.ServerURL = formatted
	}

	if !opts.AlreadyInstalled {
		// Have to handle preflight warnings here because we can't check
		// the NIC speed until we've got the correct set of interfaces.
		preflightWarnings := slices.Concat(opts.PreflightWarnings, NetworkSpeedWarnings(cfg.ManagementInterface.Interfaces))
		if len(preflightWarnings) > 0 {
			if cfg.SkipChecks || opts.PreflightAck {
				// User is happy to skip checks so let installation proceed,
				// but still log the warning messages (this happens for both
				// interactive and automatic/PXE install)
				for _, warning := range preflightWarnings {
					logrus.Warning(warning)
				}
				logrus.Info("Installation will proceed (harvester.install.skipchecks = true)")
			} else {
				// Checks were not explicitly skipped, fail the install
				// (this will happen when PXE booted if checks fail and
				// you don't set harvester.install.skipcheck=true)
				for _, warning := range preflightWarnings {
					logrus.Error(warning)
					out.Println(warning)
				}
				return errors.New("preflight checks failed")
			}
		}
	}

	isDefaultRouteExist, err := host.CheckDefaultRoute()
	if err != nil {
		logrus.Error(err)
		return fail("Failed to check default route.")
	}
	if !opts.InstallModeOnly && !isDefaultRouteExist && cfg.Install.ManagementInterface.Method == config.NetworkMethodDHCP {
		logrus.Error(ErrMsgNoDefaultRoute)
		return fail(ErrMsgNoDefaultRoute)
	}

	// We need ForceGPT because cOS only supports ForceGPT (--force-gpt) flag, not ForceMBR!
	cfg.ForceGPT = !cfg.ForceMBR

	// Clear the DataDisk field if it's identical to the installation disk
	if cfg.DataDisk == cfg.Device {
		cfg.DataDisk = ""
	}

	if err := validate.Config(validate.ConfigValidator{ListDisks: opts.ListDisks}, cfg, opts.AlreadyInstalled); err != nil {
		msg := fmt.Sprintf("Invalid configuration: %s", err)
		logrus.Error(msg)
		return fail(msg)
	}

	webhooks, err := PrepareWebhooks(cfg.Webhooks, WebhookContext(cfg))
	if err != nil {
		msg := fmt.Sprintf("Invalid webhook: %s", err)
		logrus.Error(msg)
		out.Println(msg)
	}

	if opts.AlreadyInstalled {
		err = ConfigureInstalledNode(out, cfg, webhooks)
	} else {
		err = Install(out, cfg, webhooks, opts.InstallOptions)
	}
	if err != nil {
		msg := fmt.Sprintf("Install failed: %s", err)
		logrus.Error(msg)
		return fail(msg)
	}
	return nil
}

// configureInstallModeDHCP applies the management network with DHCP and
// gets the VIP through DHCP if needed, for an automatic configuration of
// an installed node, where the network is not configured yet.
func configureInstallModeDHCP(out Output, cfg *config.HarvesterConfig) {
	netDef := cfg.Install.ManagementInterface
	// copy settings before application //
	mgmtNetwork := config.Network{
		DefaultRoute: true,
		Interfaces:   netDef.Interfaces,
		BondOptions:  netDef.BondOptions,
		Method:       netDef.Method,
		VlanID:       netDef.VlanID,
	}
	if netDef.BondOptions == nil {
		mgmtNetwork.BondOptions = map[string]string{
			"mode":   config.BondModeActiveBackup,
			"miimon": "100",
		}
	}

	err := host.ApplyNetworks(
		mgmtNetwork,
		cfg.Hostname,
		cfg.Install.IsIPv6Enabled(),
	)
	if err != nil {
		logrus.Error(err)
		out.Println(fmt.Sprintf("error applying network configuration: %s", err.Error()))
	}

	_, err = host.GetIPThroughDHCP(host.ManagementInterfaceName(cfg.ManagementInterface))
	if err != nil {
		out.Println(fmt.Sprintf("error getting DHCP address: %s", err.Error()))
	}

	// if need vip via dhcp
	if cfg.Install.VipMode == config.NetworkMethodDHCP {
		vip, err := host.GetVIPThroughDHCP(host.ManagementInterfaceName(cfg.ManagementInterface), "")
		if err != nil {
			out.Println(fmt.Sprintf("fail to get vip: %s", err))
			return
		}
		cfg.Vip = vip.IPv4Addr
		cfg.VipHwAddr = vip.HwAddr
	}
}

func needToGetVIPFromDHCP(mode, vip, hwAddr string) bool {
	return strings.ToLower(mode) == config.NetworkMethodDHCP && (vip == "" || hwAddr == "")
}

// NetworkSpeedWarnings returns the preflight warnings about the speed of the
// given NICs.
func NetworkSpeedWarnings(interfaces []config.NetworkInterface) (warnings []string) {
	for _, iface := range interfaces {
		msg, err := preflight.NetworkSpeedCheck{Dev: iface.Name}.Run()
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
	return
}
