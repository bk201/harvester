package tui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/progress"
	"charm.land/lipgloss/v2"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

// installView shows the stages and progress of the install with the last
// lines of its output, or the whole output.
func (m Model) installView(l layout) (string, string, []key.Binding) {
	width, height := l.contentWidth, l.contentHeight
	install := m.install
	keys := []key.Binding{keyBinding("l", "show the log")}
	if install.RebootPending {
		keys = append([]key.Binding{keyBinding("ctrl+c", "cancel the reboot and open a shell")}, keys...)
	}

	if m.showLog {
		logKeys := []key.Binding{keyBinding("↑/↓", "scroll"), keyBinding("l", "back")}
		if install.RebootPending {
			logKeys = append([]key.Binding{keyBinding("ctrl+c", "cancel the reboot")}, logKeys...)
		}
		return "Install log", m.log.View(), logKeys
	}

	var lines []string
	switch {
	case install.Phase == v1.InstallFailed:
		lines = append(lines, styleError.Render("! Installation failed: "+install.Error),
			styleDim.Render("The full log is in /var/log/console.log."), "")
	case install.RebootCancelled:
		lines = append(lines, styleOK.Render("The reboot was cancelled."), "")
	case install.RebootPending:
		status := "The system reboots"
		if install.RebootAt != nil {
			status += fmt.Sprintf(" in %d s", max(0, int(time.Until(*install.RebootAt).Round(time.Second).Seconds())))
		}
		lines = append(lines, styleOK.Render(status+"."), "")
	}

	if len(install.Stages) > 0 {
		current := max(0, slices.Index(install.Stages, install.Stage))
		finished := install.Phase == v1.InstallSucceeded || install.RebootPending
		for i, stage := range install.Stages {
			switch {
			case finished || i < current:
				lines = append(lines, styleOK.Render("•")+" "+stage)
			case i == current && install.Phase == v1.InstallFailed:
				lines = append(lines, styleError.Render("!")+" "+styleBright.Render(stage))
			case i == current:
				lines = append(lines, m.spin.View()+" "+styleBright.Render(stage))
			default:
				lines = append(lines, "  "+styleDim.Render(stage))
			}
		}
		lines = append(lines, "", progressBar(min(width, 64), install.Progress))
	} else if install.Phase == v1.InstallRunning && !install.RebootPending {
		lines = append(lines, m.spin.View()+" Installing...")
	}

	// The last lines of the output fill the rest.
	room := height - len(lines) - 2
	if room > 0 && len(m.logs) > 0 {
		lines = append(lines, "", sectionLine("Output", width))
		for _, line := range m.logs[max(0, len(m.logs)-room+1):] {
			plain := colorCodes.ReplaceAllString(line, "")
			lines = append(lines, styleDim.Render(lipgloss.NewStyle().MaxWidth(width).Render(plain)))
		}
	}
	title := "Installing Harvester"
	if install.Phase == v1.InstallFailed {
		title = "Installation failed"
	} else if install.Phase == v1.InstallSucceeded || install.RebootPending {
		title = "Installation complete"
	}
	return title, strings.Join(lines, "\n"), keys
}

// colorCodes are color codes in the install output, left out of the
// dimmed lines.
var colorCodes = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// progressBar renders the progress in percent with console glyphs.
func progressBar(width, percent int) string {
	bar := progress.New(
		progress.WithWidth(width),
		progress.WithColors(colorHeading),
		progress.WithFillCharacters('█', '░'),
	)
	bar.EmptyColor = colorDim
	bar.PercentageStyle = styleBright
	return bar.ViewAs(float64(min(max(percent, 0), 100)) / 100)
}
