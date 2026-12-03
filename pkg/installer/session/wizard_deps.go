package session

import (
	"errors"
	"fmt"
	"os"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/util"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// WizardDeps are the host operations of the wizard. Tests replace them.
type WizardDeps struct {
	ListDisks     func() (all, installed []host.Disk, err error)
	ListNICs      func() ([]v1.NIC, error)
	NICHwAddr     func(name string) (string, error)
	DiskSizeBytes func(path string) (uint64, error)
	// CheckDiskSizes checks the installation and data disk sizes.
	CheckDiskSizes func(install config.Install) error
	// SuggestHostname fills in the hostname the DHCP server gave, if any.
	SuggestHostname func(cfg *config.HarvesterConfig)
	// GenerateHostname returns a random hostname.
	GenerateHostname func() string
	ApplyPassword    func(user, hash string) error
	// SetUpNetwork applies the management network and checks it works.
	SetUpNetwork   func(network config.Network, hostname string, ipv6Enabled bool) error
	UpdateDNS      func(servers []string, vlanID int) error
	VIPThroughDHCP func(iface, hwAddr string) (*host.VIPAddr, error)
	PingServerURL  func(url string) error
	CheckNTP       func(servers []string) error
	EnableNTP      func(servers []string) error
	FetchSSHKeys   func(url string) ([]string, error)
	Proxy          func() string
	SetProxy       func(proxy string) error
}

// DefaultWizardDeps returns the WizardDeps that act on the live system.
func DefaultWizardDeps() WizardDeps {
	return WizardDeps{
		ListDisks: host.ListDisks,
		ListNICs:  ListNICs,
		NICHwAddr: func(name string) (string, error) {
			iface := config.NetworkInterface{Name: name}
			if err := iface.FindNetworkInterfaceHwAddr(); err != nil {
				return "", err
			}
			return iface.HwAddr, nil
		},
		DiskSizeBytes:  util.GetDiskSizeBytes,
		CheckDiskSizes: checkDiskSizes,
		SuggestHostname: func(cfg *config.HarvesterConfig) {
			host.CheckDHCPHostname(cfg, false)
		},
		GenerateHostname: host.GenerateHostName,
		ApplyPassword: func(user, hash string) error {
			out, err := host.ApplyPassword(user, hash)
			if err != nil {
				return fmt.Errorf("%w: %s", err, out)
			}
			return nil
		},
		SetUpNetwork:   setUpNetwork,
		UpdateDNS:      host.UpdateDNSServersAndReloadNetConfig,
		VIPThroughDHCP: host.GetVIPThroughDHCP,
		PingServerURL:  host.ValidatePingServerURL,
		CheckNTP:       host.ValidateNTPServers,
		EnableNTP:      host.EnableNTPServers,
		FetchSSHKeys:   host.GetRemoteSSHKeys,
		Proxy:          func() string { return os.Getenv("HTTP_PROXY") },
		SetProxy:       setProxy,
	}
}

// checkDiskSizes checks the disk sizes like the console's disk page.
func checkDiskSizes(install config.Install) error {
	installDisk, dataDisk := install.Device, install.DataDisk
	switch {
	case install.Role == config.RoleWitness:
		return validate.DiskSize(installDisk, false)
	case dataDisk == "" || installDisk == dataDisk:
		return validate.DiskSize(installDisk, !install.SkipLonghornDefaultDisk)
	}
	if err := validate.DiskSize(installDisk, false); err != nil {
		return err
	}
	return validate.DataDiskSize(dataDisk)
}

// setUpNetwork applies the management network and checks that it works,
// like the console's network page.
func setUpNetwork(network config.Network, hostname string, ipv6Enabled bool) error {
	if err := host.ApplyNetworks(network, hostname, ipv6Enabled); err != nil {
		return fmt.Errorf("Configure network failed: %s", err) //nolint:staticcheck // shown to the user as is
	}
	if network.Method == config.NetworkMethodDHCP {
		if _, err := host.GetIPThroughDHCP(host.ManagementInterfaceName(network)); err != nil {
			return fmt.Errorf("Requesting IP through DHCP failed: %s", err) //nolint:staticcheck // shown to the user as is
		}
	}
	defaultRoute, err := host.CheckDefaultRoute()
	if err != nil {
		return fmt.Errorf("Failed to check default route: %s.", err) //nolint:staticcheck // shown to the user as is
	}
	if !defaultRoute && network.Method == config.NetworkMethodDHCP {
		return errors.New(engine.ErrMsgNoDefaultRoute) //nolint:staticcheck // shown to the user as is
	}
	// For dual-stack mode, verify the management bridge has acquired a
	// non-link-local IPv6 address (via SLAAC or DHCPv6) before proceeding.
	if ipv6Enabled {
		return host.CheckIPv6Address(config.MgmtInterfaceName, 15*time.Second, time.Second)
	}
	return nil
}

func setProxy(proxy string) error {
	if proxy == "" {
		if err := os.Unsetenv("HTTP_PROXY"); err != nil {
			return err
		}
		return os.Unsetenv("HTTPS_PROXY")
	}
	if err := os.Setenv("HTTP_PROXY", proxy); err != nil {
		return err
	}
	return os.Setenv("HTTPS_PROXY", proxy)
}

// ListNICs lists the network interfaces that can be used for the
// management network, with their state.
func ListNICs() ([]v1.NIC, error) {
	links, err := host.GetNICs()
	if err != nil {
		return nil, err
	}
	nics := make([]v1.NIC, 0, len(links))
	for _, l := range links {
		name := l.Attrs().Name
		nics = append(nics, v1.NIC{
			Name:   name,
			HwAddr: l.Attrs().HardwareAddr.String(),
			State:  nicState(host.GetNICState(name)),
		})
	}
	return nics, nil
}

func nicState(state int) string {
	switch state {
	case host.NICStateUP:
		return v1.NICStateUp
	case host.NICStateDown:
		return v1.NICStateDown
	case host.NICStateLowerDown:
		return v1.NICStateLowerDown
	}
	return v1.NICStateNotFound
}
