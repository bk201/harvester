package session

import (
	"fmt"
	"strings"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/util"
)

// StepClusterNetwork sets the pod and service CIDRs and the cluster DNS
// address of a new cluster.
const StepClusterNetwork = "clusterNetwork"

const clusterNetworkNote = "Note: Defaults are pre-filled. For dual-stack, use comma-separated IPv4,IPv6 values (pod 10.52.0.0/16,fd52::/56; service 10.53.0.0/16,fd53::/112; DNS 10.53.0.10,fd53::a), with IPv4 first. DNS must be within the service CIDR; pod and service CIDRs must not overlap."

type clusterNetworkStep struct{}

func (clusterNetworkStep) describe(cfg *config.HarvesterConfig, _ *State) (*v1.WizardStep, error) {
	pod, service, dns := cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS
	ipv6 := cfg.Install.IsIPv6Enabled()
	if pod == "" {
		pod = config.DefaultPodCIDR
		if ipv6 {
			pod = config.DefaultDualStackPodCIDR
		}
	}
	if service == "" {
		service = config.DefaultServiceCIDR
		if ipv6 {
			service = config.DefaultDualStackServiceCIDR
		}
	}
	if dns == "" {
		dns = config.DefaultClusterDNS
		if ipv6 {
			dns = config.DefaultDualStackClusterDNS
		}
	}
	return &v1.WizardStep{ID: StepClusterNetwork, Title: "Configure cluster network", Note: clusterNetworkNote, Fields: []v1.WizardField{
		{ID: "podCIDR", Label: "Pod CIDR", Kind: v1.FieldText, Value: pod},
		{ID: "serviceCIDR", Label: "Service CIDR", Kind: v1.FieldText, Value: service},
		{ID: "clusterDNS", Label: "Cluster DNS IP", Kind: v1.FieldText, Value: dns},
	}}, nil
}

func (clusterNetworkStep) submit(cfg *config.HarvesterConfig, _ *State, values map[string]string) (*Submission, error) {
	ipv6 := cfg.Install.IsIPv6Enabled()
	pod := strings.TrimSpace(values["podCIDR"])
	service := strings.TrimSpace(values["serviceCIDR"])
	dns := strings.TrimSpace(values["clusterDNS"])
	if err := util.ValidateCIDR(pod); err != nil {
		return fieldError("podCIDR", fmt.Sprintf("Invalid pod CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRMatchesIPFamilies(pod, ipv6); err != nil {
		return fieldError("podCIDR", fmt.Sprintf("Invalid pod CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDR(service); err != nil {
		return fieldError("serviceCIDR", fmt.Sprintf("Invalid service CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRMatchesIPFamilies(service, ipv6); err != nil {
		return fieldError("serviceCIDR", fmt.Sprintf("Invalid service CIDR: %s", err)), nil
	}
	if err := util.ValidateCIDRConsistency(pod, service); err != nil {
		return fieldError("serviceCIDR", err.Error()), nil
	}
	if err := util.ValidateDNSIP(dns, service); err != nil {
		return fieldError("clusterDNS", err.Error()), nil
	}
	if err := util.ValidateDNSMatchesIPFamilies(dns, ipv6); err != nil {
		return fieldError("clusterDNS", err.Error()), nil
	}
	return commitOnly(func(cfg *config.HarvesterConfig, _ *State) {
		cfg.ClusterPodCIDR, cfg.ClusterServiceCIDR, cfg.ClusterDNS = pod, service, dns
	}), nil
}
