package session

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
)

// submitPage submits a page and applies it, as the server does.
func submitPage(t *testing.T, w *Wizard, cfg *config.HarvesterConfig, st *State, id string, values map[string]string) (map[string]string, bool) {
	t.Helper()
	sub, err := w.Submit(cfg, st, id, values)
	require.NoError(t, err)
	if len(sub.Errors) > 0 {
		return sub.Errors, false
	}
	commit, err := sub.Run()
	if err != nil {
		return map[string]string{"": err.Error()}, sub.Async
	}
	commit(cfg, st)
	return nil, sub.Async
}

func newCreateConfig() *config.HarvesterConfig {
	cfg := config.NewHarvesterConfig()
	cfg.Install.Mode = config.ModeCreate
	return cfg
}

func TestNetworkPage(t *testing.T) {
	f := &fakeHost{}
	w := NewWizard(f.deps())
	cfg := newCreateConfig()
	st := &State{}

	page, err := w.Step(cfg, st, StepNetwork)
	require.NoError(t, err)
	ids := fieldIDs(page)
	assert.Equal(t, []string{"interfaces", "vlanId", "bondMode", "method", "networkType", "hostname", "dnsServers"}, ids)
	assert.Equal(t, "Host", page.Fields[5].Section, "the hostname starts a section")

	static := map[string]string{"interfaces": "eth0", "method": "static", "address": "10.0.0.5/24", "gateway": "10.0.0.1",
		"networkType": networkTypeIPv4, "hostname": "Bad_Name"}
	errs, _ := submitPage(t, w, cfg, st, StepNetwork, static)
	assert.Contains(t, errs["hostname"], "Invalid hostname", "errors of every part are returned")
	assert.Contains(t, errs["dnsServers"], "required for static", "DNS sees the static method of the same page")
	assert.Nil(t, f.network, "nothing is applied with errors")

	static["hostname"] = ""
	static["dnsServers"] = "10.0.0.2"
	errs, async := submitPage(t, w, cfg, st, StepNetwork, static)
	require.Nil(t, errs)
	assert.True(t, async, "applying the network runs in the background")
	require.NotNil(t, f.network)
	assert.Equal(t, "10.0.0.5", cfg.ManagementInterface.IP)
	assert.Equal(t, []string{"10.0.0.2"}, cfg.OS.DNSNameservers)
	assert.Equal(t, "harvester-abcde", cfg.Hostname, "an empty hostname is generated without one from DHCP")

	f.dhcpHostname = "from-dhcp"
	cfg.Hostname = ""
	static["method"], static["dnsServers"] = config.NetworkMethodDHCP, ""
	errs, _ = submitPage(t, w, cfg, st, StepNetwork, static)
	require.Nil(t, errs)
	assert.Equal(t, "from-dhcp", cfg.Hostname, "an empty hostname comes from DHCP")

	f.networkErr = errors.New("no carrier")
	cfg.Hostname = "before"
	errs, _ = submitPage(t, w, cfg, st, StepNetwork, map[string]string{"interfaces": "eth0", "method": "dhcp",
		"networkType": networkTypeIPv4, "hostname": "after"})
	assert.Equal(t, "Network: no carrier", errs[""], "a failed part is named")
	assert.Equal(t, "before", cfg.Hostname, "a failed page commits nothing")
}

func TestModePage(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := config.NewHarvesterConfig()
	st := &State{}

	page, err := w.Step(cfg, st, StepMode)
	require.NoError(t, err)
	assert.Equal(t, []string{"mode"}, fieldIDs(page))
	assert.Equal(t, "Mode", page.Name)

	preview, err := w.Preview(cfg, st, StepMode, map[string]string{"mode": config.ModeJoin})
	require.NoError(t, err)
	assert.Equal(t, []string{"mode", "role"}, fieldIDs(preview), "joining asks for the role")
	assert.Equal(t, "mode", preview.Fields[1].Under, "the role is shown under the join mode")

	errs, _ := submitPage(t, w, cfg, st, StepMode, map[string]string{"mode": config.ModeJoin, "role": config.RoleWitness})
	require.Nil(t, errs)
	assert.Equal(t, config.ModeJoin, cfg.Install.Mode)
	assert.Equal(t, config.RoleWitness, cfg.Install.Role)
}

func TestClusterPage(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	st := &State{}

	cfg := newCreateConfig()
	page, err := w.Step(cfg, st, StepCluster)
	require.NoError(t, err)
	assert.Equal(t, []string{"vipMode", "vipHwAddr", "token", "podCIDR", "serviceCIDR", "clusterDNS"}, fieldIDs(page))
	assert.Equal(t, "Cluster network", page.Fields[3].Section)

	errs, _ := submitPage(t, w, cfg, st, StepCluster, map[string]string{"vipMode": "static", "vip": "10.0.0.100", "token": "",
		"podCIDR": config.DefaultPodCIDR, "serviceCIDR": config.DefaultServiceCIDR, "clusterDNS": config.DefaultClusterDNS})
	assert.Equal(t, "Cluster token is required", errs["token"])

	cfg.Install.Mode = config.ModeJoin
	page, err = w.Step(cfg, st, StepCluster)
	require.NoError(t, err)
	assert.Equal(t, []string{"serverUrl", "token"}, fieldIDs(page), "a joining node asks for the cluster to join")
}

// services adds the other values of the services page: NTP servers that
// answer, no proxy and no remote config.
func services(values map[string]string) map[string]string {
	values["ntpServers"] = "ntp.example.com"
	return values
}

func TestServicesPage(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	page, err := w.Step(newCreateConfig(), &State{}, StepServices)
	require.NoError(t, err)
	assert.Equal(t, []string{"ntpServers", "proxy", "sshKeyUrl", "sftp", "passwordAuth", "configUrl"}, fieldIDs(page))
	assert.Equal(t, "SSH", page.Fields[2].Section, "the SSH settings are a section of the services page")
}

func TestServicesPageSSH(t *testing.T) {
	w := NewWizard((&fakeHost{}).deps())
	cfg := newCreateConfig()
	st := &State{}

	errs, _ := submitPage(t, w, cfg, st, StepServices, services(map[string]string{"sshKeyUrl": "", "sftp": "false", "passwordAuth": "false"}))
	assert.Contains(t, errs["passwordAuth"], "only be disabled with SSH keys")

	errs, async := submitPage(t, w, cfg, st, StepServices, services(map[string]string{"sshKeyUrl": "https://example.com/keys", "sftp": "true", "passwordAuth": "false"}))
	require.Nil(t, errs)
	assert.True(t, async, "fetching the keys runs in the background")
	assert.Equal(t, []string{"ssh-ed25519 AAAA test"}, cfg.SSHAuthorizedKeys)
	assert.True(t, cfg.OS.SSHD.DisablePasswordAuth, "keys of the same page allow disabling password login")
	assert.True(t, cfg.OS.SSHD.SFTP)
}

func TestDisksPageWipeSection(t *testing.T) {
	w := NewWizard((&fakeHost{installed: []host.Disk{{Path: "/dev/vdb", Text: "vdb 500G"}}}).deps())
	cfg := newCreateConfig()
	cfg.Install.Device = "/dev/vda"
	page, err := w.Step(cfg, &State{}, StepDisks)
	require.NoError(t, err)
	last := page.Fields[len(page.Fields)-1]
	assert.Equal(t, "wipeDisks", last.ID)
	assert.Equal(t, "Earlier installations", last.Section)
}
