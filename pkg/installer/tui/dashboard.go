package tui

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/lipgloss/v2"
)

// logo is HARVESTER in block letters drawn with console glyphs.
var logo = func() []string {
	letters := map[rune][3]string{
		'H': {"█ █", "█▀█", "▀ ▀"},
		'A': {"▄▀▄", "█▀█", "▀ ▀"},
		'R': {"█▀▄", "█▀▄", "▀ ▀"},
		'V': {"█ █", "█ █", " ▀ "},
		'E': {"█▀▀", "█▀▀", "▀▀▀"},
		'S': {"█▀▀", "▀▀█", "▀▀▀"},
		'T': {"▀█▀", " █ ", " ▀ "},
	}
	var rows [3]string
	for i, r := range "HARVESTER" {
		for row := range rows {
			if i > 0 {
				rows[row] += " "
			}
			rows[row] += letters[r][row]
		}
	}
	return rows[:]
}()

// minLogoHeight is the lowest screen that shows the logo.
const minLogoHeight = 30

// dashboardView is the console of an installed node.
func (m Model) dashboardView() string {
	width, height := max(m.width, 40), max(m.height, 12)
	keys := []key.Binding{keyBinding("f12", "open a shell")}

	panelWidth := min(width-6, 70)
	var panel []string
	d := m.dashboard
	row := func(label, value string) string {
		return styleDim.Width(labelWidth).Render(label) + styleBright.Render(value)
	}
	if d == nil {
		panel = append(panel, m.spin.View()+" Loading...")
	} else {
		url := styleBright.Render(d.ManagementURL)
		if d.ManagementURL == "" {
			url = styleDim.Render("Unavailable")
		}
		panel = append(panel,
			sectionLine("Cluster", panelWidth),
			"",
			row("Management URL", url),
			row("Status", statusText(d.ClusterStatus)),
			"",
			sectionLine("Node", panelWidth),
			"",
			row("Hostname", d.Hostname),
			row("IP address", d.Address),
			row("Status", statusText(d.NodeStatus)),
		)
	}
	if m.screen == screenUnlock {
		panel = append(panel, "", sectionLine("Shell", panelWidth), "",
			row("Admin password", m.password.View()))
		if m.unlockErr != "" {
			panel = append(panel, row("", styleError.Render("! "+m.unlockErr)))
		}
		keys = []key.Binding{keyBinding("enter", "unlock"), keyBinding("esc", "back")}
	}

	var body []string
	if height >= minLogoHeight {
		for _, l := range logo {
			body = append(body, styleLogo.Render(l))
		}
		body = append(body, "", "")
	}
	body = append(body, boxed(panel, panelWidth)...)

	// Center the logo and the panel.
	lines := []string{titleBar(width, "HARVESTER", m.version())}
	for i := 0; i < (height-2-len(body))/2; i++ {
		lines = append(lines, "")
	}
	for _, l := range body {
		pad := max(0, (width-lipgloss.Width(l))/2)
		lines = append(lines, strings.Repeat(" ", pad)+l)
	}
	for len(lines) < height-1 {
		lines = append(lines, "")
	}
	lines = append(lines[:height-1], keyBar(width, keys))
	return strings.Join(lines, "\n")
}

// boxed draws a box around lines of the width, with a space on each side.
func boxed(lines []string, width int) []string {
	border := lipgloss.NewStyle().Foreground(colorBorder)
	out := []string{border.Render("┌" + strings.Repeat("─", width+2) + "┐")}
	for _, l := range lines {
		out = append(out, border.Render("│")+" "+padRight(l, width)+" "+border.Render("│"))
	}
	return append(out, border.Render("└"+strings.Repeat("─", width+2)+"┘"))
}

func statusText(status string) string {
	switch status {
	case "Ready":
		return styleOK.Render(status)
	case "NotReady":
		return styleWarn.Render(status)
	case "":
		return styleDim.Render("Unknown")
	}
	return status
}
