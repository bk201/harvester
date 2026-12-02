package dashboard

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/util"
)

// Status values of the cluster and the node.
const (
	StatusReady         = "Ready"
	StatusNotReady      = "NotReady"
	StatusSettingUpNode = "Setting up node"
	StatusSettingUpHarv = "Setting up Harvester"
)

// Collector gathers what the console dashboard shows. It keeps whether this
// is the first node of the cluster, whether Harvester is installed and the
// last management URL between calls.
type Collector struct {
	mu            sync.Mutex
	installed     bool
	firstHost     bool
	managementURL string
}

// State is a copy of the state of a Collector.
type State struct {
	Installed     bool
	FirstHost     bool
	ManagementURL string
}

// State returns a copy of the collector's state.
func (c *Collector) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{Installed: c.installed, FirstHost: c.firstHost, ManagementURL: c.managementURL}
}

// NodeInfo is the hostname and IPv4 address of the node.
type NodeInfo struct {
	Hostname string
	Address  string
}

// ManagementURL returns the management URL, or "" if the VIP is not known
// yet. The last known URL is kept for the API readiness check.
func (c *Collector) ManagementURL() string {
	managementIP := c.getVIP()
	if managementIP == "" {
		return ""
	}
	managementURL := fmt.Sprintf("https://%s", managementIP)
	c.mu.Lock()
	c.managementURL = managementURL
	c.mu.Unlock()
	return managementURL
}

// ValidateAdminPassword checks passwd against the rancher user's password.
func ValidateAdminPassword(passwd string) bool {
	file, err := os.Open("/etc/shadow")
	if err != nil {
		return false
	}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "rancher:") {
			return util.CompareByShadow(passwd, line)
		}
	}
	return false
}

// Init reads the rancherd config to find whether this is the first node of
// the cluster. On other nodes it points kubectl at the kubelet kubeconfig.
func (c *Collector) Init() error {
	envFile := config.RancherdConfigFile
	if _, err := os.Stat(envFile); os.IsNotExist(err) {
		return err
	}
	content, err := os.ReadFile(envFile) //nolint:gosec
	if err != nil {
		return err
	}
	serverURL, err := getServerURLFromRancherdConfig(content)
	if err != nil {
		return err
	}

	if serverURL != "" {
		return os.Setenv("KUBECONFIG", "/var/lib/rancher/rke2/agent/kubelet.kubeconfig")
	} else {
		c.mu.Lock()
		c.firstHost = true
		c.mu.Unlock()
	}

	return nil
}

func (c *Collector) getVIP() string {
	var cmd string
	if c.State().FirstHost {
		cmd = `kubectl get configmap -n harvester-system vip -o jsonpath='{.data.ip}'`
	} else {
		cmd = `kubectl get svc -n kube-system rke2-traefik -o jsonpath='{.status.loadBalancer.ingress[*].ip}'`
	}

	out, err := exec.Command("/bin/sh", "-c", cmd).Output()
	if err != nil {
		var stderr []byte
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			stderr = exitErr.Stderr
		}
		logrus.Errorf("failed to get the VIP: %v: %s", err, strings.TrimSpace(string(stderr)))
		return ""
	}

	return string(out)
}

// GetNodeInfo returns the hostname of the node and the IPv4 address of the
// interface with the default route, or of harvester-mgmt.
func GetNodeInfo() NodeInfo {
	var (
		cmd      string
		address  string
		hostname string
		out      []byte
		err      error
		device   string
	)

	// find node hostname
	cmd = `hostname | tr -d '\r\n'`
	out, err = exec.Command("/bin/sh", "-c", cmd).Output()
	hostname = string(out)
	if err != nil || hostname == "" {
		logrus.Warnf("node didn't have a hostname")
		hostname = ""
	}

	// find the IP from default route
	cmd = `ip -4 -json route show default | jq -e -j '.[0]["dev"]'`
	out, err = exec.Command("/bin/sh", "-c", cmd).Output()
	device = string(out)
	if err != nil || device == "" {
		logrus.Infof("default gateway is not existing. Fallback to harvester-mgmt")
		// find the IP from harvester-mgmt
		device = "harvester-mgmt"
	}

	// get device primary/first IPv4 address
	cmd = fmt.Sprintf(`ip -4 -json address show dev %s | jq -e -j '.[0]["addr_info"][0]["local"]'`, device)
	out, err = exec.Command("/bin/sh", "-c", cmd).Output()
	address = string(out)
	if err != nil || address == "" {
		logrus.Warnf("Device %s didn't have IP address", device)
		address = ""
	}

	return NodeInfo{Hostname: hostname, Address: address}
}

func k8sIsReady() bool {
	cmd := exec.Command("/bin/sh", "-c", `kubectl get no -o jsonpath='{.items[*].metadata.name}'`)
	cmd.Env = os.Environ()
	output, err := cmd.CombinedOutput()
	if err != nil {
		logrus.Error(err, string(output))
		return false
	}
	if string(output) == "" {
		//no node is added
		return false
	}
	return true
}

func chartIsInstalled() bool {
	cmd := exec.Command("/bin/sh", "-c", `kubectl -n fleet-local get ManagedChart harvester -o jsonpath='{.status.conditions}' | jq 'map(select(.type == "Ready" and .status == "True")) | length'`)
	cmd.Env = os.Environ()
	output, err := cmd.Output()
	outStr := string(output)
	if err != nil {
		logrus.Error(err, outStr)
		return false
	}
	if len(outStr) == 0 {
		return false
	}
	processed, err := strconv.Atoi(strings.Trim(outStr, "\n"))
	if err != nil {
		logrus.Error(err, outStr)
		return false
	}

	return processed >= 1
}

func (c *Collector) isAPIReady(path string) bool {
	managementURL := c.State().ManagementURL
	if !strings.HasPrefix(managementURL, "https://") {
		return false
	}
	command := fmt.Sprintf(`curl -fk %s%s`, managementURL, path)
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Env = os.Environ()
	_, err := cmd.CombinedOutput()
	return err == nil
}

func nodeIsPresent() bool {
	hostname, err := os.Hostname()
	if err != nil {
		logrus.Errorf("failed to get hostname: %v", err)
		return false
	}

	kcmd := fmt.Sprintf("kubectl get no %s", hostname)
	cmd := exec.Command("/bin/sh", "-c", kcmd)
	cmd.Env = os.Environ()
	output, err := cmd.CombinedOutput()
	if err != nil {
		logrus.Error(err, string(output))
		return false
	}

	return true
}

// HarvesterStatus returns the status of the cluster.
func (c *Collector) HarvesterStatus() string {
	if c.settingUp() {
		if !k8sIsReady() || !chartIsInstalled() {
			return StatusSettingUpHarv
		}
		c.setInstalled()
	}

	if !nodeIsPresent() {
		return StatusNotReady
	}

	harvesterAPIReady := c.isAPIReady("/v1/harvester/cluster/local")
	if harvesterAPIReady {
		return StatusReady
	}
	return StatusNotReady
}

// NodeStatus returns the status of the node.
func (c *Collector) NodeStatus() string {
	if c.settingUp() {
		if !k8sIsReady() || !chartIsInstalled() {
			return StatusSettingUpNode
		}
		c.setInstalled()
	}

	if !nodeIsPresent() {
		return StatusNotReady
	}

	return StatusReady
}

func getServerURLFromRancherdConfig(data []byte) (string, error) {
	rancherdConf := make(map[string]interface{})
	err := yaml.Unmarshal(data, rancherdConf)
	if err != nil {
		return "", err
	}

	if server, ok := rancherdConf["server"]; ok {
		serverURL, typeOK := server.(string)
		if typeOK {
			return serverURL, nil
		}
	}
	return "", nil
}

// settingUp is true on the first node until Harvester is installed.
func (c *Collector) settingUp() bool {
	st := c.State()
	return st.FirstHost && !st.Installed
}

func (c *Collector) setInstalled() {
	c.mu.Lock()
	c.installed = true
	c.mu.Unlock()
}
