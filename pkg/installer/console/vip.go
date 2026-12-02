package console

import (
	"context"
	"net"
	"strconv"

	gocommon "github.com/harvester/go-common/common"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/vishvananda/netlink"
)

const tempMacvlanPrefix = "macvlan-"

type vipAddr struct {
	hwAddr   string
	ipv4Addr string
}

func createMacvlan(name, hwAddr string) (netlink.Link, error) {
	l, err := netlink.LinkByName(name)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to fetch %s", name)
	}
	randNum, err := gocommon.GenRandNumber(100)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to generate random number")
	}
	macvlanName := tempMacvlanPrefix + strconv.Itoa(int(randNum))
	macvlan := &netlink.Macvlan{
		LinkAttrs: netlink.LinkAttrs{
			Name:        macvlanName,
			ParentIndex: l.Attrs().Index,
		},
	}
	if hwAddr != "" {
		parsed, err := net.ParseMAC(hwAddr)
		if err != nil {
			return nil, errors.Wrapf(err, "failed to parse %s", hwAddr)
		}
		macvlan.HardwareAddr = parsed
	}

	if err = netlink.LinkAdd(macvlan); err != nil {
		return nil, errors.Wrapf(err, "failed to add %s", macvlanName)
	}
	if err = netlink.LinkSetUp(macvlan); err != nil {
		removeMacvlan(macvlan)
		return nil, errors.Wrapf(err, "failed to set %s up", macvlanName)
	}

	link, err := netlink.LinkByName(macvlanName)
	if err != nil {
		removeMacvlan(macvlan)
		return nil, errors.Wrapf(err, "failed to fetch %s", macvlanName)
	}
	return link, nil
}

// removeMacvlan deletes a macvlan on an error path, where the original
// error is returned and a failure to delete is only logged.
func removeMacvlan(l netlink.Link) {
	if err := deleteMacvlan(l); err != nil {
		logrus.Warnf("failed to remove temporary macvlan %s: %v", l.Attrs().Name, err)
	}
}

func deleteMacvlan(l netlink.Link) error {
	// It's necessary to set macvlan down at first to notify the network stack to clear the related files automatically.
	if err := netlink.LinkSetDown(l); err != nil {
		return errors.Wrapf(err, "failed to set %s down", l.Attrs().Name)
	}
	if err := netlink.LinkDel(l); err != nil {
		return errors.Wrapf(err, "failed to del %s", l.Attrs().Name)
	}

	return nil
}

func getVipThroughDHCP(iface, hwAddr string) (*vipAddr, error) {
	l, err := createMacvlan(iface, hwAddr)
	if err != nil {
		return nil, err
	}

	ip, err := getIPThroughDHCP(l.Attrs().Name)
	if err != nil {
		removeMacvlan(l)
		return nil, err
	}

	if err := deleteMacvlan(l); err != nil {
		return nil, err
	}

	return &vipAddr{
		hwAddr:   l.Attrs().HardwareAddr.String(),
		ipv4Addr: ip.String(),
	}, nil
}

func getIPThroughDHCP(iface string) (net.IP, error) {
	broadcast, err := nclient4.New(iface)
	if err != nil {
		return nil, err
	}
	defer broadcast.Close() //nolint:errcheck

	lease, err := broadcast.Request(context.TODO())
	if err != nil {
		return nil, err
	}

	logrus.Info(lease)

	return lease.Offer.YourIPAddr, nil
}
