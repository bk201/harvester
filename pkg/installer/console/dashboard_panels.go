package console

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jroimartin/gocui"
	"github.com/sirupsen/logrus"

	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/dashboard"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/version"
	"github.com/harvester/harvester/pkg/installer/widgets"
)

const (
	colorBlack = iota
	colorRed
	colorGreen
	colorYellow
	colorBlue

	logo string = `
██╗░░██╗░█████╗░██████╗░██╗░░░██╗███████╗░██████╗████████╗███████╗██████╗░
██║░░██║██╔══██╗██╔══██╗██║░░░██║██╔════╝██╔════╝╚══██╔══╝██╔════╝██╔══██╗
███████║███████║█████╔╝╚██╗░░██╔╝█████╗░░╚█████╗░░░░██║░░░█████╗░░██████╔╝
██╔══██║██╔══██║██╔══██╗░╚████╔╝░██╔══╝░░░╚═══██╗░░░██║░░░██╔══╝░░██╔══██╗
██║░░██║██║░░██║██║░░██║░░╚██╔╝░░███████╗██████╔╝░░░██║░░░███████╗██║░░██║
╚═╝░░╚═╝╚═╝░░╚═╝╚═╝░░╚═╝░░░╚═╝░░░╚══════╝╚═════╝░░░░╚═╝░░░╚══════╝╚═╝░░╚═╝`
)

// dashboardCollector gathers the dashboard status.
var dashboardCollector = &dashboard.Collector{}

func (c *Console) layoutDashboard(g *gocui.Gui) error {
	once.Do(func() {
		if err := dashboardCollector.Init(); err != nil {
			logrus.Error(err)
		}
		if err := g.SetKeybinding("", gocui.KeyF12, gocui.ModNone, toShell); err != nil {
			logrus.Error(err)
		}
		logrus.Infof("state: %+v", dashboardCollector.State())
	})

	if err := clusterPanel(g); err != nil {
		return err
	}

	if err := nodePanel(g); err != nil {
		return err
	}

	if err := footer(g); err != nil {
		return err
	}

	if err := logoPanel(g); err != nil {
		return err
	}
	return nil
}

func clusterPanel(g *gocui.Gui) error {
	maxX, _ := g.Size()
	if v, err := g.SetView("clusterPanel", maxX/2-40, 10, maxX/2+35, 15); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Title = " Harvester Cluster "
	}
	if v, err := g.SetView("managementUrl", maxX/2-39, 10, maxX/2+34, 13); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		v.Wrap = true
		if _, err = fmt.Fprintln(v, "* Management URL:\n  loading..."); err != nil {
			return err
		}
		go syncManagementURL(context.Background(), g)
	}
	if v, err := g.SetView("clusterStatus", maxX/2-39, 13, maxX/2+34, 15); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		v.Wrap = true
		if _, err = fmt.Fprintln(v, "* Status: loading..."); err != nil {
			return err
		}
		go syncHarvesterStatus(context.Background(), g)
	}
	return nil
}

func nodePanel(g *gocui.Gui) error {
	maxX, _ := g.Size()
	if v, err := g.SetView("nodePanel", maxX/2-40, 16, maxX/2+35, 21); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Title = " Node "
	}
	if v, err := g.SetView("nodeInfo", maxX/2-39, 16, maxX/2+34, 19); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		v.Wrap = true
		if _, err = fmt.Fprintln(v, "* Hostname: loading...\n* IP Address: loading..."); err != nil {
			return err
		}
		go syncNodeInfo(context.Background(), g)
	}
	if v, err := g.SetView("nodeStatus", maxX/2-39, 19, maxX/2+34, 21); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		v.Wrap = true
		if _, err = fmt.Fprintln(v, "* Status: loading..."); err != nil {
			return err
		}
		go syncNodeStatus(context.Background(), g)
	}
	return nil
}

func footer(g *gocui.Gui) error {
	maxX, maxY := g.Size()
	if v, err := g.SetView("footer", 0, maxY-2, maxX, maxY); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		if _, err = fmt.Fprintf(v, "<Use F12 to switch between Harvester console and Shell>"); err != nil {
			return err
		}
	}
	return nil
}

func logoPanel(g *gocui.Gui) error {
	maxX, _ := g.Size()
	if v, err := g.SetView("logo", maxX/2-40, 1, maxX/2+40, 9); err != nil {
		if err != gocui.ErrUnknownView {
			return err
		}
		v.Frame = false
		if _, err = fmt.Fprint(v, logo); err != nil {
			return err
		}
		versionStr := "version: " + version.HarvesterVersion
		logoLength := 74
		nSpace := logoLength - len(versionStr)
		if _, err = fmt.Fprintf(v, "\n%*s", nSpace, ""); err != nil {
			return err
		}
		if _, err = fmt.Fprintf(v, "%s", versionStr); err != nil {
			return err
		}
	}
	return nil
}

func toShell(g *gocui.Gui, _ *gocui.View) error {
	g.Cursor = true
	maxX, _ := g.Size()
	adminPasswordFrameV := widgets.NewPanel(g, "adminPasswordFrame")
	adminPasswordFrameV.Frame = true
	adminPasswordFrameV.SetLocation(maxX/2-35, 10, maxX/2+35, 17)
	if err := adminPasswordFrameV.Show(); err != nil {
		return err
	}
	adminPasswordV, err := widgets.NewInput(g, "adminPassword", "Input password: ", true)
	if err != nil {
		return err
	}
	adminPasswordV.SetLocation(maxX/2-30, 12, maxX/2+30, 14)
	validatorV := widgets.NewPanel(g, validatorPanel)
	validatorV.SetLocation(maxX/2-30, 14, maxX/2+30, 16)
	validatorV.FgColor = gocui.ColorRed
	validatorV.Focus = false

	adminPasswordV.KeyBindings = map[gocui.Key]func(*gocui.Gui, *gocui.View) error{
		gocui.KeyEnter: func(_ *gocui.Gui, _ *gocui.View) error {
			passwd, err := adminPasswordV.GetData()
			if err != nil {
				return err
			}
			if dashboard.ValidateAdminPassword(passwd) {
				return gocui.ErrQuit
			}
			if err := validatorV.Show(); err != nil {
				return err
			}
			validatorV.SetContent("Invalid credential or password hash algorithm not supported.")
			return nil
		},
		gocui.KeyEsc: func(g *gocui.Gui, _ *gocui.View) error {
			g.Cursor = false
			if err := adminPasswordFrameV.Close(); err != nil {
				return err
			}
			if err := adminPasswordV.Close(); err != nil {
				return err
			}
			return validatorV.Close()
		},
	}
	return adminPasswordV.Show()
}

func syncManagementURL(ctx context.Context, g *gocui.Gui) {
	// sync url at the beginning
	doSyncManagementURL(g)

	syncDuration := 30 * time.Second
	ticker := time.NewTicker(syncDuration)
	go func() {
		<-ctx.Done()
		ticker.Stop()
	}()
	for range ticker.C {
		doSyncManagementURL(g)
	}
}

func doSyncManagementURL(g *gocui.Gui) {
	managementURL := "Unavailable"
	if url := dashboardCollector.ManagementURL(); url != "" {
		managementURL = url
	}

	g.Update(func(g *gocui.Gui) error {
		v, err := g.View("managementUrl")
		if err != nil {
			return err
		}
		v.Clear()
		_, err = fmt.Fprintf(v, "* Management URL:\n  %s", managementURL)
		return err
	})
}

func syncNodeInfo(ctx context.Context, g *gocui.Gui) {
	// sync info at the beginning
	doSyncNodeInfo(g)

	syncDuration := 30 * time.Second
	ticker := time.NewTicker(syncDuration)
	go func() {
		<-ctx.Done()
		ticker.Stop()
	}()
	for range ticker.C {
		doSyncNodeInfo(g)
	}
}

func doSyncNodeInfo(g *gocui.Gui) {
	info := dashboard.GetNodeInfo()
	nodeIP := fmt.Sprintf("* Hostname: %s\n* IP Address: %s", info.Hostname, info.Address)
	g.Update(func(g *gocui.Gui) error {
		v, err := g.View("nodeInfo")
		if err != nil {
			return err
		}
		v.Clear()
		_, err = fmt.Fprintf(v, "%s", nodeIP)
		return err
	})
}

func syncHarvesterStatus(ctx context.Context, g *gocui.Gui) {
	// sync status at the beginning
	doSyncHarvesterStatus(g)

	syncDuration := 30 * time.Second
	ticker := time.NewTicker(syncDuration)
	go func() {
		<-ctx.Done()
		ticker.Stop()
	}()
	for range ticker.C {
		doSyncHarvesterStatus(g)
	}
}

func doSyncHarvesterStatus(g *gocui.Gui) {
	status := statusText(dashboardCollector.HarvesterStatus())
	g.Update(func(g *gocui.Gui) error {
		v, err := g.View("clusterStatus")
		if err != nil {
			return err
		}
		v.Clear()
		_, err = fmt.Fprintf(v, "* Status: %s", status)
		return err
	})
}

func syncNodeStatus(ctx context.Context, g *gocui.Gui) {
	// sync status at the beginning
	doSyncNodeStatus(g)

	syncDuration := 30 * time.Second
	ticker := time.NewTicker(syncDuration)
	go func() {
		<-ctx.Done()
		ticker.Stop()
	}()
	for range ticker.C {
		doSyncNodeStatus(g)
	}
}

func doSyncNodeStatus(g *gocui.Gui) {
	status := statusText(dashboardCollector.NodeStatus())
	g.Update(func(g *gocui.Gui) error {
		v, err := g.View("nodeStatus")
		if err != nil {
			return err
		}
		v.Clear()
		_, err = fmt.Fprintf(v, "* Status: %s", status)
		return err
	})
}

// statusText colors the Ready and NotReady statuses.
func statusText(status string) string {
	switch status {
	case dashboard.StatusReady:
		return wrapColor(status, colorGreen)
	case dashboard.StatusNotReady:
		return wrapColor(status, colorYellow)
	}
	return status
}

func wrapColor(s string, color int) string {
	return fmt.Sprintf("\033[3%d;7m%s\033[0m", color, s)
}

func (c *Console) getHarvesterConfig() error {
	content, err := os.ReadFile(engine.HarvesterConfigPath)
	if err != nil {
		if os.IsNotExist(err) {
			logrus.Infof("no existing harvester config detected in %s", engine.HarvesterConfigPath)
			return nil
		}
		return fmt.Errorf("unable to read default harvester.config file %s: %v", engine.HarvesterConfigPath, err)
	}

	/*
		Previously, we used yaml.Unmarshal to parse the Harvester configuration.
		We have now switched to using LoadHarvesterConfig for parsing.
		However, there is an inconsistency issue with struct tags when using LoadHarvesterConfig.

		For example:

		In /oem/harvester.config:
		```
		os:
		  externalstorage:
		    enabled: true
		kubeovnoperatorchartversion: 1.13.13
		```

		With yaml.Unmarshal:
		- the field `ExternalStorage.Enabled` resolves to true
		- the field `KubeovnOperatorChartVersion` resolves to "1.13.13"

		With LoadHarvesterConfig:
		- the field `ExternalStorage.Enabled` resolves to false
		- the field `KubeovnOperatorChartVersion` resolves to ""

		LoadHarvesterConfig expects field names like "kubeovnChartVersion" and "externalStorageConfig".
		This case occurs because the yaml and json tags are inconsistent in the HarvesterConfig struct.
		However, we want the configuration to be loaded in a consistent way, so we choose LoadHarvesterConfig here.
		Additionally, this code is only used in the Harvester console and should not affect other components.

		Reference: https://github.com/harvester/harvester-installer/pull/1160
	*/

	conf, err := config.LoadHarvesterConfig(content)
	if err != nil {
		return fmt.Errorf("failed to load harvester config from %s: %v", engine.HarvesterConfigPath, err)
	}
	c.config = conf

	return nil
}
