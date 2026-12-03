package session

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// StepConfirm shows the choices of the other steps. Submitting it starts
// the install.
const StepConfirm = "confirm"

type confirmStep struct {
	w *Wizard
}

func (s confirmStep) describe(cfg *config.HarvesterConfig, st *State) (*v1.WizardStep, error) {
	var sections []v1.SummarySection
	add := func(title string, items ...v1.SummaryItem) {
		var kept []v1.SummaryItem
		for _, item := range items {
			if item.Value != "" {
				kept = append(kept, item)
			}
		}
		if len(kept) > 0 {
			sections = append(sections, v1.SummarySection{Title: title, Items: kept})
		}
	}
	item := func(label, value string) v1.SummaryItem { return v1.SummaryItem{Label: label, Value: value} }

	install := cfg.Install
	mode := modeText(install.Mode)
	if st.InstallModeOnly {
		mode = modeText(config.ModeInstall)
	}
	role := ""
	if install.Mode == config.ModeJoin {
		role = optionText(roleOptions, install.Role)
	}
	add("Installation", item("Mode", mode), item("Role", role))

	if !st.AlreadyInstalled {
		dataDisk := install.DataDisk
		switch {
		case install.Role == config.RoleWitness:
			dataDisk = ""
		case install.SkipLonghornDefaultDisk:
			dataDisk = "none (no Longhorn default disk)"
		case dataDisk == "" || dataDisk == install.Device:
			dataDisk = "the installation disk"
		}
		add("Disks",
			item("Installation disk", install.Device),
			item("Data disk", dataDisk),
			item("Persistent size", install.PersistentPartitionSize),
			item("Disks to wipe", strings.Join(install.WipeDisksList, ", ")),
		)
	}

	if !st.InstallModeOnly {
		network := cfg.ManagementInterface
		nics := make([]string, 0, len(network.Interfaces))
		for _, iface := range network.Interfaces {
			nics = append(nics, iface.Name)
		}
		address := "DHCP"
		if network.Method == config.NetworkMethodStatic {
			address = fmt.Sprintf("%s/%s, gateway %s", network.IP, network.SubnetMask, network.Gateway)
		}
		bond := ""
		if len(nics) > 1 {
			bond = network.BondOptions["mode"]
		}
		vlan, mtu := "", ""
		if network.VlanID != 0 {
			vlan = strconv.Itoa(network.VlanID)
		}
		if network.MTU != 0 {
			mtu = strconv.Itoa(network.MTU)
		}
		dns := strings.Join(cfg.OS.DNSNameservers, ", ")
		if dns == "" {
			dns = "from DHCP"
		}
		add("Network",
			item("Hostname", cfg.Hostname),
			item("Management NICs", strings.Join(nics, ", ")),
			item("Bond mode", bond),
			item("VLAN ID", vlan),
			item("IPv4 address", address),
			item("MTU", mtu),
			item("IP families", strings.Join(install.IPFamilies, ", ")),
			item("DNS servers", dns),
		)

		token := ""
		if cfg.Token != "" {
			token = "set"
		}
		if install.Mode == config.ModeJoin {
			add("Cluster", item("Management address", cfg.ServerURL), item("Token", token))
		} else {
			vip := cfg.Vip
			if cfg.VipMode == config.NetworkMethodDHCP {
				vip = strings.TrimSpace(vip + " (DHCP)")
			}
			add("Cluster",
				item("VIP", vip),
				item("Token", token),
				item("Pod CIDR", cfg.ClusterPodCIDR),
				item("Service CIDR", cfg.ClusterServiceCIDR),
				item("Cluster DNS IP", cfg.ClusterDNS),
			)
		}

		if install.Mode != config.ModeJoin {
			add("Addons", item("Enabled", orNone(strings.Join(enabledAddons(cfg), ", "))))
		}

		add("Services",
			item("NTP servers", orNone(strings.Join(cfg.OS.NTPServers, ", "))),
			item("HTTP proxy", orNone(s.w.deps.Proxy())),
			item("Config URL", install.ConfigURL),
		)

		keys := ""
		if n := len(cfg.SSHAuthorizedKeys); n > 0 {
			keys = fmt.Sprintf("%d imported", n)
		}
		add("SSH",
			item("SSH keys", keys),
			item("SFTP", onOff(cfg.OS.SSHD.SFTP)),
			item("Password login", onOff(!cfg.OS.SSHD.DisablePasswordAuth)),
		)
	}

	var note string
	switch {
	case st.AlreadyInstalled:
		note = "Harvester is already installed. It will be configured with these settings."
	case st.InstallModeOnly:
		note = "Harvester will be copied to the installation disk and configured on the first boot."
	default:
		note = "The disks will be formatted and Harvester will be installed with these settings."
	}
	return &v1.WizardStep{ID: StepConfirm, Title: "Summary", Summary: sections, Note: note}, nil
}

func (confirmStep) submit(_ *config.HarvesterConfig, _ *State, _ map[string]string) (*Submission, error) {
	return commitOnly(func(*config.HarvesterConfig, *State) {}), nil
}

func modeText(mode string) string {
	switch mode {
	case config.ModeCreate:
		return "Create a new cluster"
	case config.ModeJoin:
		return "Join a cluster"
	case config.ModeInstall:
		return "Install binaries only"
	}
	return mode
}

func optionText(options []v1.WizardOption, value string) string {
	if i := slices.IndexFunc(options, func(o v1.WizardOption) bool { return o.Value == value }); i >= 0 {
		return options[i].Text
	}
	return value
}

func onOff(on bool) string {
	if on {
		return "enabled"
	}
	return "disabled"
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
