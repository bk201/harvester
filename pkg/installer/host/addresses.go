package host

import (
	"net"
	"slices"
)

// Addresses returns the addresses that other machines can reach this one
// at: the global unicast addresses of the interfaces that are up, IPv4
// first.
func Addresses() ([]net.IP, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var ips []net.IP
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if ipNet, ok := a.(*net.IPNet); ok && ipNet.IP.IsGlobalUnicast() {
				ips = append(ips, ipNet.IP)
			}
		}
	}
	return SortAddresses(ips), nil
}

// SortAddresses puts IPv4 addresses before IPv6 ones, keeping their order
// otherwise.
func SortAddresses(ips []net.IP) []net.IP {
	slices.SortStableFunc(ips, func(a, b net.IP) int {
		switch {
		case a.To4() != nil && b.To4() == nil:
			return -1
		case a.To4() == nil && b.To4() != nil:
			return 1
		}
		return 0
	})
	return ips
}
