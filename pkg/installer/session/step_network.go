package session

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/validate"
)

// StepNetwork configures the management network and applies it to the
// live system.
const StepNetwork = "network"

const (
	networkTypeIPv4  = "IPv4"
	networkTypeDual  = "IPv4,IPv6"
	dualStackWarning = "WARNING: Dual-stack networking (IPv4,IPv6) is an experimental feature and may behave unexpectedly in production. Submit again to confirm."
)

var bondModes = []string{
	config.BondModeBalanceRR, config.BondModeActiveBackup, config.BondModeBalnaceXOR, config.BondModeBroadcast,
	config.BondModeIEEE802_3ad, config.BondModeBalanceTLB, config.BondModeBalanceALB,
}

type networkStep struct {
	w *Wizard
	// dualStackAck is true after the dual-stack warning was shown once.
	dualStackAck bool
}

func (s *networkStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	nics, err := s.w.deps.ListNICs()
	if err != nil {
		return nil, err
	}
	nicOptions := make([]v1.WizardOption, 0, len(nics))
	for _, nic := range nics {
		nicOptions = append(nicOptions, v1.WizardOption{Value: nic.Name, Text: nic.Name, Detail: nic.HwAddr + "  " + nicStateText(nic.State)})
	}
	network := cfg.ManagementInterface
	names := make([]string, 0, len(network.Interfaces))
	for _, iface := range network.Interfaces {
		names = append(names, iface.Name)
	}
	bondMode := network.BondOptions["mode"]
	if bondMode == "" {
		bondMode = config.BondModeActiveBackup
	}
	method := network.Method
	if method == "" {
		method = config.NetworkMethodDHCP
	}
	vlan := ""
	if network.VlanID != 0 {
		vlan = strconv.Itoa(network.VlanID)
	}
	networkType := networkTypeIPv4
	if cfg.Install.IsIPv6Enabled() {
		networkType = networkTypeDual
	}
	bondOptions := make([]v1.WizardOption, 0, len(bondModes))
	for _, m := range bondModes {
		bondOptions = append(bondOptions, v1.WizardOption{Value: m, Text: m})
	}

	fields := []v1.WizardField{
		{ID: "interfaces", Label: "Management NICs", Kind: v1.FieldMultiSelect, Value: strings.Join(names, ","), Options: nicOptions,
			Help: "Select one or more NICs; more than one NIC forms a bond."},
		{ID: "vlanId", Label: "VLAN ID", Kind: v1.FieldText, Value: vlan, Placeholder: "none", Help: "1-4094, or empty for no VLAN."},
		{ID: "bondMode", Label: "Bond mode", Kind: v1.FieldSelect, Value: bondMode, Options: bondOptions},
		{ID: "method", Label: "IPv4 method", Kind: v1.FieldSelect, Value: method, Preview: true, Options: []v1.WizardOption{
			{Value: config.NetworkMethodDHCP, Text: "Automatic (DHCP)"},
			{Value: config.NetworkMethodStatic, Text: "Static"},
		}},
	}
	if method == config.NetworkMethodStatic {
		mtu := ""
		if network.MTU != 0 {
			mtu = strconv.Itoa(network.MTU)
		}
		fields = append(fields,
			v1.WizardField{ID: "address", Label: "IPv4 address", Kind: v1.FieldText, Value: network.IP,
				Help: "An address, or an address with a prefix such as 10.0.0.5/24."},
			v1.WizardField{ID: "mask", Label: "Netmask", Kind: v1.FieldText, Value: network.SubnetMask, Placeholder: "from the prefix"},
			v1.WizardField{ID: "gateway", Label: "Gateway", Kind: v1.FieldText, Value: network.Gateway},
			v1.WizardField{ID: "mtu", Label: "MTU", Kind: v1.FieldText, Value: mtu, Placeholder: "default"},
		)
	}
	fields = append(fields, v1.WizardField{ID: "networkType", Label: "Network type", Kind: v1.FieldSelect, Value: networkType,
		Options: []v1.WizardOption{{Value: networkTypeIPv4, Text: "IPv4 only"}, {Value: networkTypeDual, Text: "Dual-stack (IPv4,IPv6)"}}})
	return &v1.WizardStep{ID: StepNetwork, Title: "Management network", Fields: fields}, nil
}

func (s *networkStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	nics, err := s.w.deps.ListNICs()
	if err != nil {
		return nil, err
	}
	network, errs, networkType := parseNetwork(values, s.w.deps.NICHwAddr)
	if len(network.Interfaces) == 0 {
		errs["interfaces"] = "Must select at least one interface"
	}
	for _, iface := range network.Interfaces {
		i := slices.IndexFunc(nics, func(n v1.NIC) bool { return n.Name == iface.Name })
		switch {
		case i < 0 || nics[i].State == v1.NICStateNotFound:
			errs["interfaces"] = fmt.Sprintf("NIC %s not found", iface.Name)
		case nics[i].State == v1.NICStateDown:
			errs["interfaces"] = fmt.Sprintf("NIC %s is down", iface.Name)
		case nics[i].State == v1.NICStateLowerDown:
			errs["interfaces"] = fmt.Sprintf("NIC %s is down\nNetwork cable isn't plugged in", iface.Name)
		}
	}
	if network.Method != config.NetworkMethodDHCP && network.Method != config.NetworkMethodStatic {
		errs["method"] = "Choose an IPv4 method"
	}
	if networkType != networkTypeIPv4 && networkType != networkTypeDual {
		errs["networkType"] = "Choose a network type"
	}
	if len(errs) > 0 {
		return &Submission{Errors: errs}, nil
	}
	ipv6 := networkType == networkTypeDual
	if ipv6 && !s.dualStackAck {
		s.dualStackAck = true
		return fieldError("networkType", dualStackWarning), nil
	}
	s.dualStackAck = false
	families := []string{config.IPFamilyIPv4}
	if ipv6 {
		families = []string{config.IPFamilyIPv4, config.IPFamilyIPv6}
	}
	hostname := cfg.Hostname
	return &Submission{Async: true, Run: func() (Commit, error) {
		if err := s.w.deps.SetUpNetwork(network, hostname, ipv6); err != nil {
			return nil, err
		}
		return func(cfg *config.HarvesterConfig, _ *State) {
			if !slices.Equal(cfg.Install.IPFamilies, families) {
				// Defaults of the cluster network depend on the IP family.
				cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS = "", "", ""
			}
			cfg.ManagementInterface = network
			cfg.Install.IPFamilies = families
		}, nil
	}}, nil
}

func (s *networkStep) preview(draft *config.HarvesterConfig, values map[string]string) {
	network, _, _ := parseNetwork(values, func(string) (string, error) { return "", nil })
	draft.ManagementInterface = network
}

// parseNetwork reads the management network from the values. It returns
// the network, the field errors and the network type.
func parseNetwork(values map[string]string, hwAddr func(string) (string, error)) (config.Network, map[string]string, string) {
	errs := map[string]string{}
	network := config.Network{
		DefaultRoute: true,
		Method:       values["method"],
		BondOptions:  map[string]string{"mode": values["bondMode"], "miimon": "100"},
	}
	if network.BondOptions["mode"] == "" {
		network.BondOptions["mode"] = config.BondModeActiveBackup
	}
	for _, name := range splitList(values["interfaces"]) {
		mac, err := hwAddr(name)
		if err != nil {
			errs["interfaces"] = err.Error()
		}
		network.Interfaces = append(network.Interfaces, config.NetworkInterface{Name: name, HwAddr: mac})
	}
	if vlan := strings.TrimSpace(values["vlanId"]); vlan != "" {
		id, err := strconv.Atoi(vlan)
		// 0 is unset
		if err != nil || id < 0 || id > 4094 {
			errs["vlanId"] = validate.ErrMsgVLANShouldBeANumberInRange
		}
		network.VlanID = id
	}
	if network.Method == config.NetworkMethodStatic {
		address := strings.TrimSpace(values["address"])
		if err := validate.RequiredString("address", address); err != nil {
			errs["address"] = err.Error()
		} else if ip, ipNet, err := net.ParseCIDR(address); err == nil {
			network.IP = ip.String()
			m := ipNet.Mask
			network.SubnetMask = fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3])
		} else if ip := net.ParseIP(address); ip != nil {
			network.IP = ip.String()
		} else {
			errs["address"] = fmt.Sprintf("%s is not a valid IP address", address)
		}
		if network.SubnetMask == "" {
			mask := strings.TrimSpace(values["mask"])
			if err := validate.RequiredString("mask", mask); err != nil {
				errs["mask"] = err.Error()
			} else if m, err := validate.ParseMask(mask); err != nil {
				errs["mask"] = err.Error()
			} else {
				network.SubnetMask = fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3])
			}
		}
		gateway := strings.TrimSpace(values["gateway"])
		if err := validate.RequiredString("gateway", gateway); err != nil {
			errs["gateway"] = err.Error()
		} else if err := validate.IP(gateway); err != nil {
			errs["gateway"] = err.Error()
		}
		network.Gateway = gateway
		if mtu := strings.TrimSpace(values["mtu"]); mtu != "" {
			n, err := strconv.Atoi(mtu)
			if err != nil {
				errs["mtu"] = "MTU should be a number."
			} else if err := validate.MTU(n); err != nil {
				errs["mtu"] = err.Error()
			}
			network.MTU = n
		}
	}
	return network, errs, values["networkType"]
}

// nicStateText describes the state of a NIC for the user.
func nicStateText(state string) string {
	switch state {
	case v1.NICStateUp:
		return "up"
	case v1.NICStateDown:
		return "down"
	case v1.NICStateLowerDown:
		return "no link"
	}
	return "not found"
}
