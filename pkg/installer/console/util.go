package console

import (
	"bufio"
	"fmt"
	"os/exec"
	"strings"

	"github.com/jroimartin/gocui"
	"github.com/sirupsen/logrus"
	"gopkg.in/yaml.v3"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/widgets"
)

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

func showNext(c *Console, names ...string) error {
	for _, name := range names {
		v, err := c.GetElement(name)
		if err != nil {
			return err
		}
		if err := v.Show(); err != nil {
			return err
		}
	}

	validatorV, err := c.GetElement(validatorPanel)
	if err != nil {
		return err
	}
	if err := validatorV.Close(); err != nil {
		return err
	}
	return nil
}

func doUpgrade(g *gocui.Gui) error {
	// TODO(kiefer): to cOS upgrade method
	cmd := exec.Command("/k3os/system/k3os/current/harvester-upgrade.sh")
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		printToPanel(g, scanner.Text(), upgradePanel)
	}
	scanner = bufio.NewScanner(stderr)
	for scanner.Scan() {
		printToPanel(g, scanner.Text(), upgradePanel)
	}
	return nil
}

func printToPanel(g *gocui.Gui, message string, panelName string) {
	// block printToPanel call in the same goroutine.
	// This ensures messages are printed out in the calling order.
	ch := make(chan struct{})

	g.Update(func(g *gocui.Gui) error {
		defer func() {
			ch <- struct{}{}
		}()

		v, err := g.View(panelName)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(v, message)
		return err
	})

	<-ch
}

func createVerticalLocator(c *Console) func(elem widgets.Element, height int) {
	maxX, maxY := c.Gui.Size()
	lastY := maxY / 8
	return func(elem widgets.Element, height int) {
		if height <= 0 {
			panic("element height must be > 0")
		}

		var (
			x0 = maxX / 8
			y0 = lastY
			x1 = maxX / 8 * 7
			y1 = lastY + height
		)
		lastY += height
		elem.SetLocation(x0, y0, x1, y1)
	}
}

func createVerticalLocatorWithName(c *Console) func(elemName string, height int) error {
	maxX, maxY := c.Gui.Size()
	lastY := maxY / 8
	return func(elemName string, height int) error {
		if height <= 0 {
			panic(fmt.Sprintf("height of element %q must be > 0", elemName))
		}

		elem, err := c.GetElement(elemName)
		if err != nil {
			return err
		}

		var (
			x0 = maxX / 8
			y0 = lastY
			x1 = maxX / 8 * 7
			y1 = lastY + height
		)
		lastY += height
		elem.SetLocation(x0, y0, x1, y1)
		return nil
	}
}

func needToGetVIPFromDHCP(mode, vip, hwAddr string) bool {
	return strings.ToLower(mode) == config.NetworkMethodDHCP && (vip == "" || hwAddr == "")
}

type DiskOptionsCache struct {
	diskOptions              []widgets.Option
	hvstInstalledDiskOptions []widgets.Option
	// listDisks lists the disks; tests replace it.
	listDisks func() (all, installed []host.Disk, err error)
}

func NewDiskOptionsCache() *DiskOptionsCache {
	return &DiskOptionsCache{listDisks: host.ListDisks}
}

func (d *DiskOptionsCache) refresh() error {
	disks, installed, err := d.listDisks()
	if err != nil {
		return err
	}
	d.diskOptions = diskWidgetOptions(disks)
	d.hvstInstalledDiskOptions = diskWidgetOptions(installed)
	return nil
}

func diskWidgetOptions(disks []host.Disk) []widgets.Option {
	if len(disks) == 0 {
		return nil
	}
	options := make([]widgets.Option, 0, len(disks))
	for _, disk := range disks {
		options = append(options, widgets.Option{Value: disk.Path, Text: disk.Text})
	}
	return options
}

func (d *DiskOptionsCache) getAllValidDiskOptions() []widgets.Option {
	return d.diskOptions
}

func (d *DiskOptionsCache) getDataDiskOptions(hvstConfig *config.HarvesterConfig) []widgets.Option {
	// Show the OS disk as "Use the installation disk (<Disk Name>)"

	const newTextTemplate = "Use the installation disk (%s)"
	deviceForOS := hvstConfig.Install.Device
	diskOpts := make([]widgets.Option, len(d.diskOptions))
	copy(diskOpts, d.diskOptions)
	if deviceForOS == "" {
		diskOpts[0].Text = fmt.Sprintf(newTextTemplate, diskOpts[0].Text)
		return diskOpts
	}

	for i, diskOpt := range diskOpts {
		if diskOpt.Value == deviceForOS {
			osDiskOpt := widgets.Option{
				Text:  fmt.Sprintf(newTextTemplate, diskOpt.Text),
				Value: diskOpt.Value,
			}
			diskOpts = append(diskOpts[:i], diskOpts[i+1:]...)
			diskOpts = append([]widgets.Option{osDiskOpt}, diskOpts...)
			return diskOpts
		}
	}
	logrus.Warnf("device '%s' not found in disk options", deviceForOS)
	return nil
}

func (d *DiskOptionsCache) getWipeDisksOptions(hvstConfig *config.HarvesterConfig) []widgets.Option {
	// filter disks to ignore disks which may be used as base install device
	// or an additional data disk, and rest can be used for generation of option
	var filterDisks []widgets.Option
	for _, v := range d.hvstInstalledDiskOptions {
		if v.Value != hvstConfig.Device && v.Value != hvstConfig.DataDisk {
			filterDisks = append(filterDisks, v)
		}
	}
	return filterDisks
}

// listValidDiskPaths refreshes the disk options cache and returns the
// paths of the disks, for validate.ConfigValidator.
func listValidDiskPaths() ([]string, error) {
	if err := diskOptionsCache.refresh(); err != nil {
		return nil, err
	}
	var paths []string
	for _, option := range diskOptionsCache.getAllValidDiskOptions() {
		paths = append(paths, option.Value)
	}
	return paths, nil
}

// installOutput prints install messages to the install panel.
func installOutput(g *gocui.Gui) engine.Output {
	return engine.OutputFunc(func(msg string) {
		printToPanel(g, msg, installPanel)
	})
}

// installOptions returns the engine.Install options from the console state.
func (c *Console) installOptions() engine.InstallOptions {
	return engine.InstallOptions{
		InstallModeOnly: installModeOnly,
		WipeDisks: func(cfg *config.HarvesterConfig) []string {
			options := diskOptionsCache.getWipeDisksOptions(cfg)
			paths := make([]string, 0, len(options))
			for _, option := range options {
				paths = append(paths, option.Value)
			}
			return paths
		},
		// Enable CTRL-C to stop system from rebooting after installation
		OnInstalled: func(cancelReboot func()) error {
			return c.Gui.SetKeybinding("", gocui.KeyCtrlC, gocui.ModNone,
				func(g *gocui.Gui, v *gocui.View) error {
					logrus.Info("Auto-reboot cancelled")
					cancelReboot()
					return quit(g, v)
				})
		},
	}
}
