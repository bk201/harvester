package engine

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/harvester/harvester/pkg/installer/config"
)

func TestRoleSetupLonghornDefaultDiskLabel(t *testing.T) {
	testCases := []struct {
		name      string
		install   config.Install
		labels    map[string]string
		wantLabel string
	}{
		{
			name:      "default node creates a Longhorn default disk",
			install:   config.Install{Role: config.RoleDefault},
			wantLabel: "true",
		},
		{
			name:      "skipped node marks the Longhorn default disk label false",
			install:   config.Install{Role: config.RoleDefault, SkipLonghornDefaultDisk: true},
			wantLabel: "false",
		},
		{
			name:      "skipped node overrides a configured Longhorn default disk label",
			install:   config.Install{Role: config.RoleDefault, SkipLonghornDefaultDisk: true},
			labels:    map[string]string{"node.longhorn.io/create-default-disk": "true"},
			wantLabel: "false",
		},
		{
			name:      "witness node never creates a Longhorn default disk",
			install:   config.Install{Role: config.RoleWitness},
			wantLabel: "",
		},
		{
			name:      "empty role defaults to default, creates disk label",
			install:   config.Install{Role: ""},
			wantLabel: "true",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := &config.HarvesterConfig{OS: config.OS{Labels: testCase.labels}, Install: testCase.install}

			err := roleSetup(cfg)

			require.NoError(t, err)
			assert.Equal(t, testCase.wantLabel, cfg.Labels["node.longhorn.io/create-default-disk"])

			// The label reaches the Node via kubelet node-labels; the VMI mutator defaults to CDI on "false".
			args, err := cfg.GetKubeletArgs()
			require.NoError(t, err)
			if testCase.wantLabel == "" {
				assert.NotContains(t, strings.Join(args, " "), "node.longhorn.io/create-default-disk")
			} else {
				assert.Contains(t, strings.Join(args, " "), "node.longhorn.io/create-default-disk="+testCase.wantLabel)
			}
		})
	}
}

func TestAdditionalKernelArguments(t *testing.T) {
	testCases := []struct {
		name            string
		externalStorage bool
		userArgs        string
		want            string
	}{
		{name: "defaults", want: "multipath=off"},
		{name: "user arguments keep multipath=off", userArgs: "console=ttyS0 quiet", want: "multipath=off console=ttyS0 quiet"},
		{name: "external storage", externalStorage: true, want: ""},
		{name: "external storage with user arguments", externalStorage: true, userArgs: "quiet", want: "quiet"},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c := config.NewHarvesterConfig()
			c.OS.ExternalStorage.Enabled = tc.externalStorage
			c.OS.AdditionalKernelArguments = tc.userArgs
			assert.Equal(t, tc.want, additionalKernelArguments(c))
		})
	}
}

func TestSaveTempDoesNotLogSecrets(t *testing.T) {
	var logs bytes.Buffer
	logrus.SetOutput(&logs)
	t.Cleanup(func() { logrus.SetOutput(os.Stderr) })

	c := config.NewHarvesterConfig()
	c.Token = "secret-token-value"
	c.Password = "secret-password-value"
	name, err := saveTemp(c, "hvst-test")
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(name) })

	assert.Contains(t, logs.String(), name)
	assert.NotContains(t, logs.String(), c.Token)
	assert.NotContains(t, logs.String(), c.Password)

	saved, err := os.ReadFile(name)
	require.NoError(t, err)
	assert.Contains(t, string(saved), c.Token)
}
