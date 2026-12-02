package host

import (
	"os"

	"github.com/sirupsen/logrus"

	"github.com/harvester/harvester/pkg/installer/config"
)

// liveHostname is the hostname of the live installer system.
const liveHostname = "rancher"

// CheckDHCPHostname sets the hostname in c, if it is empty, to the system
// hostname when the DHCP server provided one, or else to a generated name
// when generate is true.
func CheckDHCPHostname(c *config.HarvesterConfig, generate bool) {
	if c.Hostname == "" {
		hostname, err := os.Hostname()
		if err != nil {
			logrus.Errorf("error fetching hostname from underlying OS: %v", err)
		}

		if hostname != liveHostname && hostname != "" {
			c.Hostname = hostname
		} else {
			if generate {
				c.Hostname = GenerateHostName()
			}
		}
	}
}
