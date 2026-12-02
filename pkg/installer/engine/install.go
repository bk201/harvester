package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	yipSchema "github.com/rancher/yip/pkg/schema"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/retry"

	longhornTypes "github.com/longhorn/longhorn-manager/types"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/util"
)

const (
	// LogFilePath is the installer log.
	LogFilePath = "/var/log/console.log"
	// HarvesterConfigPath is where an installed node keeps its Harvester config.
	HarvesterConfigPath = "/oem/harvester.config"
	// CustomConfigPath is where an installed node keeps its cOS config.
	CustomConfigPath = "/oem/99_custom.yaml"
	// NtpSettingName is the Harvester setting for the NTP servers.
	NtpSettingName = "ntp-servers"

	ElementalConfigDir  = "/tmp/elemental"
	ElementalConfigFile = "config.yaml"
	multipathOff        = "multipath=off"

	installFailureMessage = `
** Installation Failed **
You can see the full installation log by:
  - Press CTRL + ALT + F2 to switch to a different TTY console.
  - Login with user "rancher" (password is "rancher").
  - Run the command: sudo less %s.
`
)

func execute(ctx context.Context, out Output, env []string, cmdName string) error {
	cmd := exec.CommandContext(ctx, cmdName)
	cmd.Env = env
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	defer stderr.Close() //nolint:errcheck

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close() //nolint:errcheck

	var wg sync.WaitGroup
	var writeLock sync.Mutex

	wg.Add(2)
	go func() {
		defer wg.Done()
		printAndLog(out, "[stderr]", stderr, &writeLock)
	}()

	go func() {
		defer wg.Done()
		printAndLog(out, "[stdout]", stdout, &writeLock)
	}()

	if err := cmd.Start(); err != nil {
		return err
	}

	wg.Wait()
	return cmd.Wait()
}

func dropCR(data []byte) []byte {
	if len(data) > 0 && data[len(data)-1] == '\r' {
		return data[0 : len(data)-1]
	}
	return data
}

func ScanLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}

	if i := bytes.IndexByte(data, '\r'); i >= 0 {
		// We have a full CR-terminated line.
		return i + 1, dropCR(data[0:i]), nil
	}

	if i := bytes.IndexByte(data, '\n'); i >= 0 {
		// We have a full newline-terminated line.
		return i + 1, dropCR(data[0:i]), nil
	}

	// If we're at EOF, we have a final, non-terminated line. Return it.
	if atEOF {
		return len(data), dropCR(data), nil
	}
	// Request more data.
	return 0, nil, nil
}

// printAndLog logs each line from reader and prints it to out.
func printAndLog(out Output, logPrefix string, reader io.Reader, lock *sync.Mutex) {
	scanner := bufio.NewScanner(reader)
	scanner.Split(ScanLines)

	for scanner.Scan() {
		logrus.Infof("%s: %s", logPrefix, scanner.Text())
		lock.Lock()
		out.Println(scanner.Text())
		lock.Unlock()
	}
}

func saveElementalConfig(obj interface{}) (string, string, error) {
	err := os.MkdirAll(ElementalConfigDir, os.ModePerm) //nolint:gosec
	if err != nil {
		return "", "", err
	}

	bytes, err := yaml.Marshal(obj)
	if err != nil {
		return "", "", err
	}

	elementalConfigFile := filepath.Join(ElementalConfigDir, ElementalConfigFile)
	err = os.WriteFile(elementalConfigFile, bytes, 0o600)
	if err != nil {
		return "", "", err
	}

	return ElementalConfigDir, elementalConfigFile, nil
}

// additionalKernelArguments returns the extra kernel arguments for the
// installed system: multipath=off unless external storage is enabled,
// followed by the user's arguments. They are passed to harv-install in
// one variable; if the variable were set twice, only the last value
// would reach the command.
func additionalKernelArguments(hvstConfig *config.HarvesterConfig) string {
	var args []string
	if !hvstConfig.OS.ExternalStorage.Enabled {
		args = append(args, multipathOff)
	}
	if hvstConfig.OS.AdditionalKernelArguments != "" {
		args = append(args, hvstConfig.OS.AdditionalKernelArguments)
	}
	return strings.Join(args, " ")
}

func saveTemp(obj interface{}, prefix string) (string, error) {
	tempFile, err := os.CreateTemp("/tmp", fmt.Sprintf("%s.", prefix))
	if err != nil {
		return "", err
	}

	bytes, err := yaml.Marshal(obj)
	if err != nil {
		return "", err
	}
	if _, err := tempFile.Write(bytes); err != nil {
		return "", err
	}
	if err := tempFile.Close(); err != nil {
		return "", err
	}

	// The content can hold the cluster token and passwords, so only the
	// path is logged. The file is created with mode 0600.
	logrus.Infof("Saved %s", tempFile.Name())

	return tempFile.Name(), nil
}

func roleSetup(c *config.HarvesterConfig) error {
	if c.Role == "" {
		c.Role = config.RoleDefault
	}
	if c.Labels == nil {
		c.Labels = make(map[string]string)
	}
	switch c.Role {
	case config.RoleMgmt:
		c.Labels[util.HarvesterMgmtNodeLabelKey] = "true"
	case config.RoleWorker:
		c.Labels[util.HarvesterWorkerNodeLabelKey] = "true"
	case config.RoleWitness:
		c.Labels[util.HarvesterWitnessNodeLabelKey] = "true"
		// Witness nodes have no Longhorn disk and must not carry the label in either direction.
		delete(c.Labels, longhornTypes.NodeCreateDefaultDiskLabelKey)
		return nil
	case config.RoleDefault:
		// do not set any role label
	default:
		return fmt.Errorf("unknown role %s, please correct it", c.Role)
	}

	c.Labels[longhornTypes.NodeCreateDefaultDiskLabelKey] = "true"
	if c.SkipLonghornDefaultDisk {
		c.Labels[longhornTypes.NodeCreateDefaultDiskLabelKey] = "false"
	}

	return nil
}

// InstallOptions are the inputs of Install that come from the session
// rather than the config.
type InstallOptions struct {
	// InstallModeOnly is true when only the Harvester binaries are
	// installed, without configuring a cluster.
	InstallModeOnly bool
	// WipeDisks returns the disks with a Harvester installation that are
	// wiped when install.wipeAllDisks is set.
	WipeDisks func(*config.HarvesterConfig) []string
	// OnInstalled is called after a successful installation, before the
	// system reboots. Calling cancelReboot stops the reboot.
	OnInstalled func(cancelReboot func()) error
}

// Install installs Harvester to disk with harv-install and reboots.
func Install(out Output, hvstConfig *config.HarvesterConfig, webhooks RendererWebhooks, opts InstallOptions) error {
	ctx := context.TODO()
	webhooks.Handle(EventInstallStarted)

	err := updateSystemSettings(hvstConfig)
	if err != nil {
		return err
	}

	// specific the node label for the specific node role
	if err := roleSetup(hvstConfig); err != nil {
		return err
	}

	env, elementalConfig, err := generateEnvAndConfig(out, hvstConfig)
	if err != nil {
		return err
	}

	if hvstConfig.Install.Automatic && hvstConfig.Install.Mode == config.ModeInstall && hvstConfig.Install.RawDiskImagePath != "" {
		return streamImageToDisk(ctx, out, env, *hvstConfig)
	}

	if hvstConfig.ShouldCreateDataPartitionOnOsDisk() {
		// Use custom layout (which also creates Longhorn partition) when needed
		elementalConfig, err = config.CreateRootPartitioningLayoutSharedDataDisk(elementalConfig, hvstConfig)
		if err != nil {
			return err
		}
	} else {
		elementalConfig = config.CreateRootPartitioningLayoutSeparateDataDisk(elementalConfig)
	}

	if hvstConfig.DataDisk != "" && !hvstConfig.Install.SkipLonghornDefaultDisk {
		env = append(env, fmt.Sprintf("HARVESTER_DATA_DISK=%s", hvstConfig.DataDisk))
	}

	if args := additionalKernelArguments(hvstConfig); args != "" {
		env = append(env, fmt.Sprintf("HARVESTER_ADDITIONAL_KERNEL_ARGUMENTS=%s", args))
	}

	// when WipeAllDisks is enabled then find all non installation disks with COS_ prefixed labels
	// and add them to a list for wiping
	if hvstConfig.Install.WipeAllDisks && opts.WipeDisks != nil {
		hvstConfig.Install.WipeDisksList = append(hvstConfig.Install.WipeDisksList, opts.WipeDisks(hvstConfig)...)
	}

	// prepare to wipe disks
	for _, disk := range hvstConfig.Install.WipeDisksList {
		if _, err := os.Stat(disk); os.IsNotExist(err) {
			logrus.Warnf("disk %s does not exist, skipping wipe", disk)
			continue
		}
		logrus.Infof("wiping disk %s", disk)
		if err := host.ExecuteWipeDisks(ctx, disk); err != nil {
			return fmt.Errorf("error wiping disk %s: %w", disk, err)
		}
	}

	elementalConfigDir, elementalConfigFile, err := saveElementalConfig(elementalConfig)
	if err != nil {
		return err
	}
	env = append(env, fmt.Sprintf("ELEMENTAL_CONFIG=%s", elementalConfigFile))
	env = append(env, fmt.Sprintf("ELEMENTAL_CONFIG_DIR=%s", elementalConfigDir))

	// Apply a dummy route to ensure rke2 can extract the images
	if opts.InstallModeOnly {
		if err := host.ApplyDummyRoute(); err != nil {
			out.Println(fmt.Sprintf("error applying a fake default route during installOnlyMode: %v", err))
			return err
		}
	}

	if err := execute(ctx, out, env, "/usr/sbin/harv-install"); err != nil {
		webhooks.Handle(EventInstallFailed)
		out.Println(fmt.Sprintf(installFailureMessage, LogFilePath))
		if hvstConfig.Debug {
			out.Println("support config is being generated as running in debug mode, this can take a few minutes...")
			fileSuffix := fmt.Sprintf("harvester_%s", rand.String(5))
			scErr := host.ExecuteSupportconfig(ctx, fileSuffix)
			if scErr != nil {
				out.Println(fmt.Sprintf("support config collection failed %v", err))
			}
			out.Println(fmt.Sprintf("support config is available at /var/log/scc_%s.txz", fileSuffix))
		}
		return err
	}
	webhooks.Handle(EventInstallSuceeded)

	// Let the caller stop the system from rebooting after installation
	cancellableCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	if opts.OnInstalled != nil {
		if err := opts.OnInstalled(cancel); err != nil {
			return err
		}
	}

	if err := execute(cancellableCtx, out, env, "/usr/sbin/cos-installer-shutdown"); err != nil {
		webhooks.Handle(EventInstallFailed)
		return err
	}

	return nil
}

// RetryRemoteConfig fetches and loads a Harvester config from configURL,
// retrying for up to five minutes.
func RetryRemoteConfig(configURL string, out Output) (*config.HarvesterConfig, error) {
	var confData []byte
	client := host.NewProxyClient()

	const interval = 10 * time.Second
	remaining := 30
	err := retry.OnError(wait.Backoff{Duration: interval, Factor: 1, Steps: remaining}, func(error) bool { return true }, func() error {
		var e error
		confData, e = host.GetURL(client, configURL)
		if e != nil {
			remaining--
			logrus.Error(e)
			out.Println(e.Error())
			if remaining > 0 {
				out.Println(fmt.Sprintf("Retry after %.0f seconds (Remaining: %d)...", interval.Seconds(), remaining))
			}
		}
		return e
	})
	if err != nil {
		return nil, fmt.Errorf("fail to fetch config: %w", err)
	}

	harvestCfg, err := config.LoadHarvesterConfig(confData)
	if err != nil {
		return nil, fmt.Errorf("fail to load config: %w", err)
	}
	return harvestCfg, nil
}

func updateSystemSettings(harvConfig *config.HarvesterConfig) error {
	if len(harvConfig.OS.NTPServers) == 0 {
		return nil
	}

	if harvConfig.SystemSettings == nil {
		harvConfig.SystemSettings = make(map[string]string)
	}
	content := config.NTPSettings{NTPServers: harvConfig.OS.NTPServers}
	ntpSettingBytes, err := json.Marshal(content)
	if err != nil {
		return err
	}
	harvConfig.SystemSettings[NtpSettingName] = string(ntpSettingBytes)
	return nil
}

// ConfigureInstalledNode configures a node where Harvester is already
// installed, without installing to disk.
func ConfigureInstalledNode(out Output, hvstConfig *config.HarvesterConfig, webhooks RendererWebhooks) error {
	// copy cosConfigFile
	// copy hvstConfigFile and break execution here
	ctx := context.TODO()
	webhooks.Handle(EventInstallStarted)

	// specific the node label for the specific node role
	if err := roleSetup(hvstConfig); err != nil {
		return err
	}

	// skip rancherd and network config in the cos config
	cosConfig, cosConfigFile, hvstConfigFile, err := generateTempConfigFiles(hvstConfig)
	if err != nil {
		out.Println(err.Error())
		return err
	}

	defer os.Remove(cosConfigFile)  //nolint:errcheck
	defer os.Remove(hvstConfigFile) //nolint:errcheck

	if err := applyRancherdConfig(ctx, out, hvstConfig, cosConfig); err != nil {
		out.Println(fmt.Sprintf("error applying rancherd config :%v", err))
		return err
	}

	if err := host.RestartCoreServices(); err != nil {
		out.Println(fmt.Sprintf("error restarting core services: %v", err))
	}

	return nil
}

func apply(ctx context.Context, out Output, configFile string, stage string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/yip", "-s", stage, configFile)
	cmd.Env = os.Environ()
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	defer stderr.Close() //nolint:errcheck

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer stdout.Close() //nolint:errcheck

	var wg sync.WaitGroup
	var writeLock sync.Mutex

	wg.Add(2)
	go func() {
		defer wg.Done()
		printAndLog(out, "[stderr]", stderr, &writeLock)
	}()

	go func() {
		defer wg.Done()
		printAndLog(out, "[stdout]", stdout, &writeLock)
	}()

	if err := cmd.Start(); err != nil {
		return err
	}

	wg.Wait()
	return cmd.Wait()
}

func applyRancherdConfig(ctx context.Context, out Output, hvstConfig *config.HarvesterConfig, cosConfig *yipSchema.YipConfig) error {
	conf, err := config.GenerateRancherdConfig(hvstConfig)
	if err != nil {
		return err
	}

	cosConfig.Stages["initramfs"] = append(cosConfig.Stages["initramfs"], conf.Stages["live"]...)

	// additional config to copy files over to persist the new changes
	cosConfigFile, err := saveTemp(cosConfig, "cos")
	if err != nil {
		return err
	}

	hvstConfigFile, err := saveTemp(hvstConfig, "hvst")
	if err != nil {
		return err
	}

	copyFiles := yipSchema.Stage{
		Name: "copy files",
		Commands: []string{
			fmt.Sprintf("cp %s %s", cosConfigFile, CustomConfigPath),
			fmt.Sprintf("cp %s %s", hvstConfigFile, HarvesterConfigPath),
		},
	}

	conf.Stages["finalise"] = append(conf.Stages["finalise"], copyFiles)

	liveCosConfig, err := saveTemp(conf, "live")
	if err != nil {
		return err
	}

	// apply live stage to configure node
	if err := apply(ctx, out, liveCosConfig, "live"); err != nil {
		return err
	}

	// apply finalise stage to copy contents
	// this will persist content across reboots
	return apply(ctx, out, liveCosConfig, "finalise")
}

func generateTempConfigFiles(hvstConfig *config.HarvesterConfig) (*yipSchema.YipConfig, string, string, error) {
	cosConfig, err := config.ConvertToCOS(hvstConfig)
	if err != nil {
		return nil, "", "", err
	}
	cosConfigFile, err := saveTemp(cosConfig, "cos")
	if err != nil {
		return nil, "", "", err
	}

	hvstConfigFile, err := saveTemp(hvstConfig, "harvester")
	if err != nil {
		return nil, "", "", err
	}

	return cosConfig, cosConfigFile, hvstConfigFile, err
}

func streamImageToDisk(ctx context.Context, out Output, env []string, cfg config.HarvesterConfig) error {
	out.Println(fmt.Sprintf("streaming disk image %s to device %s", cfg.Install.RawDiskImagePath, cfg.Install.Device))
	if err := execute(ctx, out, env, "/usr/sbin/stream-disk"); err != nil {
		out.Println(fmt.Sprintf("stream to disk failed %v", err))
		return err
	}

	return execute(ctx, out, env, "/usr/sbin/cos-installer-shutdown")
}

// generateEnvAndConfig encapsulates logic to generate elementalConfig and env variables
// to simplify code execution and address codecov complexity failures
func generateEnvAndConfig(out Output, hvstConfig *config.HarvesterConfig) ([]string, *config.ElementalConfig, error) {
	cosConfig, err := config.ConvertToCOS(hvstConfig)
	if err != nil {
		out.Println(err.Error())
		return nil, nil, err
	}
	cosConfigFile, err := saveTemp(cosConfig, "cos")
	if err != nil {
		return nil, nil, err
	}

	hvstConfigFile, err := saveTemp(hvstConfig, "harvester")
	if err != nil {
		return nil, nil, err
	}

	userDataURL := hvstConfig.Install.ConfigURL
	hvstConfig.Install.ConfigURL = cosConfigFile
	elementalConfig, err := config.ConvertToElementalConfig(hvstConfig)
	if err != nil {
		return nil, nil, err
	}

	// provide HARVESTER_ISO_URL, DEBUG, SILENT
	ev, err := hvstConfig.ToCosInstallEnv()
	if err != nil {
		return nil, nil, err
	}
	env := append(os.Environ(), ev...)
	env = append(env, fmt.Sprintf("HARVESTER_CONFIG=%s", hvstConfigFile))
	env = append(env, fmt.Sprintf("HARVESTER_INSTALLATION_LOG=%s", LogFilePath))
	env = append(env, fmt.Sprintf("HARVESTER_STREAMDISK_CLOUDINIT_URL=%s", userDataURL))
	return env, elementalConfig, nil
}
