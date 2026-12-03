package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// confirmStep is the last page of the wizard; submitting it starts the
// install.
const confirmStep = "confirm"

// onConfirmKey handles a key while the install dialog shows. Cancel is
// chosen at first, as installing formats the disks.
func (m Model) onConfirmKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "left", "right", "tab", "shift+tab":
		m.confirmInstall = !m.confirmInstall
	case "esc":
		m.confirm = false
	case "enter":
		m.confirm = false
		if m.confirmInstall {
			m.busy = "Starting the install..."
			m.form.errors = nil
			return m, m.submit(m.currentStep(), m.form.values(), false)
		}
	}
	return m, nil
}

// confirmDialog renders the dialog that confirms the install.
func (m Model) confirmDialog(l layout) string {
	width := min(56, l.width-8)
	note := m.wizard.Steps[m.stepIndex].Note
	if note == "" {
		note = "Harvester will be installed with these settings."
	}
	button := func(text string, chosen bool) string {
		if chosen {
			return styleSelected.Render("[ " + text + " ]")
		}
		return "[ " + text + " ]"
	}
	buttons := button("Install", m.confirmInstall) + "   " + button("Cancel", !m.confirmInstall)
	text := wrapped(note, lipgloss.NewStyle(), "", width)
	lines := make([]string, 0, len(text)+4)
	lines = append(lines, styleTitle.Render("Install Harvester?"), "")
	lines = append(lines, text...)
	lines = append(lines, "", strings.Repeat(" ", max(0, (width-lipgloss.Width(buttons))/2))+buttons)
	return strings.Join(dialogBox(lines, width), "\n")
}

// dialogBox draws a box with a bright border around lines of the width,
// with a margin inside.
func dialogBox(lines []string, width int) []string {
	border := lipgloss.NewStyle().Foreground(colorBright)
	blank := border.Render("│") + strings.Repeat(" ", width+4) + border.Render("│")
	out := []string{border.Render("┌" + strings.Repeat("─", width+4) + "┐"), blank}
	for _, l := range lines {
		out = append(out, border.Render("│")+"  "+padRight(l, width)+"  "+border.Render("│"))
	}
	return append(out, blank, border.Render("└"+strings.Repeat("─", width+4)+"┘"))
}

// overlay draws the dialog in the middle of the screen.
func overlay(screen string, width, height int, dialog string) string {
	x := max(0, (width-lipgloss.Width(dialog))/2)
	y := max(0, (height-lipgloss.Height(dialog))/2)
	return lipgloss.NewCompositor(
		lipgloss.NewLayer(screen),
		lipgloss.NewLayer(dialog).X(x).Y(y).Z(1),
	).Render()
}
