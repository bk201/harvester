package tui

import (
	"context"
	"encoding/json"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

func key(k string) tea.KeyPressMsg {
	switch k {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "left":
		return tea.KeyPressMsg{Code: tea.KeyLeft}
	case "right":
		return tea.KeyPressMsg{Code: tea.KeyRight}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "f12":
		return tea.KeyPressMsg{Code: tea.KeyF12}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

func typeText(f *form, text string) {
	for _, r := range text {
		f.update(key(string(r)))
	}
}

var networkStep = v1.WizardStep{ID: "network", Title: "Configure network", Note: "a note", Fields: []v1.WizardField{
	{ID: "interfaces", Label: "Management NIC", Kind: v1.FieldMultiSelect, Options: []v1.WizardOption{
		{Value: "eth0", Text: "eth0(52:54:00:00:00:01, up)"}, {Value: "eth1", Text: "eth1(52:54:00:00:00:02, up)"},
	}},
	{ID: "vlanId", Label: "VLAN ID (optional)", Kind: v1.FieldText},
	{ID: "method", Label: "IPv4 Method", Kind: v1.FieldSelect, Value: "dhcp", Preview: true, Options: []v1.WizardOption{
		{Value: "dhcp", Text: "Automatic (DHCP)"}, {Value: "static", Text: "Static"},
	}},
	{ID: "token", Label: "Token", Kind: v1.FieldPassword},
}}

func TestForm(t *testing.T) {
	f := newForm(networkStep, nil, 80)
	f.focusCmd()

	action, _ := f.update(key("down"))
	assert.Equal(t, formNone, action)
	f.update(key("space"))
	assert.Equal(t, "eth1", f.values()["interfaces"], "down moves within the checklist first")

	f.update(key("down"))
	assert.Equal(t, 1, f.focus, "down past the last option moves to the next field")
	typeText(f, "100")
	f.update(key("enter"))
	assert.Equal(t, 2, f.focus, "enter moves to the next field")

	action, _ = f.update(key("right"))
	assert.Equal(t, formPreview, action, "a select that changes the step asks for a preview")
	f.update(key("down"))
	typeText(f, "secret")
	action, _ = f.update(key("enter"))
	assert.Equal(t, formSubmit, action, "enter on the last field submits")

	assert.Equal(t, map[string]string{"interfaces": "eth1", "vlanId": "100", "method": "static", "token": "secret"}, f.values())
	assert.NotContains(t, f.view(), "secret", "passwords are masked")

	action, _ = f.update(key("esc"))
	assert.Equal(t, formBack, action)

	// A preview keeps what the user typed.
	g := newForm(networkStep, f.values(), 80)
	assert.Equal(t, "100", g.values()["vlanId"])
	assert.Equal(t, "static", g.values()["method"])
}

func TestFormErrors(t *testing.T) {
	f := newForm(networkStep, nil, 80)
	f.errors = map[string]string{"vlanId": "VLAN ID should be a number 1 ~ 4094.", "": "Configure network failed"}
	view := f.view()
	assert.Contains(t, view, "VLAN ID should be a number")
	assert.Contains(t, view, "Configure network failed")
}

func TestFormLongLabel(t *testing.T) {
	step := v1.WizardStep{ID: "sshKeys", Fields: []v1.WizardField{
		{ID: "passwordAuth", Label: "SSH password authentication (with keys)", Kind: v1.FieldSelect, Value: "yes", Options: []v1.WizardOption{
			{Value: "yes", Text: "Enabled"}, {Value: "no", Text: "Disabled"},
		}},
	}}
	lines := strings.Split(ansiCodes.ReplaceAllString(newForm(step, nil, 80).view(), ""), "\n")
	require.Len(t, lines, 2, "a long label takes a line of its own")
	assert.Equal(t, "SSH password authentication (with keys)", strings.TrimSpace(lines[0]))
	assert.Equal(t, strings.Repeat(" ", labelWidth)+"< Enabled >", strings.TrimRight(lines[1], " "))
}

func TestTheme(t *testing.T) {
	for i, s := range themeStyles {
		assert.False(t, s.GetBold(), "style %d: bold darkens bright colors on the Linux console", i)
		assert.False(t, s.GetFaint(), "style %d: faint", i)
		assert.False(t, s.GetUnderline(), "style %d: underline shows as a color on the Linux console", i)
		assert.False(t, s.GetItalic(), "style %d: italic shows as a color on the Linux console", i)
		bg := s.GetBackground()
		if _, ok := bg.(lipgloss.NoColor); ok {
			continue
		}
		assert.True(t, slices.ContainsFunc(baseColors, func(c color.Color) bool { return sameColor(c, bg) }),
			"style %d: background %v is not one of the colors 0-7; bright backgrounds show as normal colors on the Linux console", i, bg)
	}
}

// baseColors are the ANSI colors 0-7.
var baseColors = []color.Color{
	lipgloss.Black, lipgloss.Red, lipgloss.Green, lipgloss.Yellow,
	lipgloss.Blue, lipgloss.Magenta, lipgloss.Cyan, lipgloss.White,
}

func sameColor(a, b color.Color) bool {
	r1, g1, b1, a1 := a.RGBA()
	r2, g2, b2, a2 := b.RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}

// consoleGlyphs are the non-ASCII characters known to be in the default
// Linux console font.
const consoleGlyphs = "─│┌┐└┘├┤┬┴┼═║╔╗╚╝░▒▓█▄▀↑↓←→▶•·"

var ansiCodes = regexp.MustCompile(`\x1b\[[0-9;:]*[A-Za-z]`)

func assertConsoleGlyphs(t *testing.T, view string) {
	t.Helper()
	for _, r := range ansiCodes.ReplaceAllString(view, "") {
		if r > 0x7e && !strings.ContainsRune(consoleGlyphs, r) {
			t.Errorf("glyph %q (U+%04X) may be missing from the console font", r, r)
		}
	}
}

type fakeAPI struct{ API }

func newTestModel() Model {
	m := NewModel(context.Background(), fakeAPI{})
	m.sys = &v1.System{Mode: v1.ModeInstall, Version: "v1.9.0"}
	return m
}

func update(t *testing.T, m Model, msg tea.Msg) Model {
	t.Helper()
	next, _ := m.Update(msg)
	return next.(Model)
}

func TestWizardFlow(t *testing.T) {
	m := newTestModel()
	wizard := &v1.Wizard{Steps: []v1.WizardStep{
		{ID: "mode", Title: "Choose installation mode", Fields: []v1.WizardField{{ID: "mode", Label: "Mode", Kind: v1.FieldSelect, Value: "create",
			Options: []v1.WizardOption{{Value: "create", Text: "Create a new Harvester cluster"}}}}},
		networkStep,
	}}
	m = update(t, m, wizardMsg{wizard: wizard})
	assert.Equal(t, screenWizard, m.screen)
	view := m.View().Content
	assert.Contains(t, view, "Choose installation mode")
	assert.Contains(t, view, "Create a new Harvester cluster")
	assertConsoleGlyphs(t, view)

	m = update(t, m, wizardMsg{wizard: wizard, goTo: "network"})
	assert.Equal(t, "network", m.currentStep())
	assertConsoleGlyphs(t, m.View().Content)

	m = update(t, m, submitMsg{step: "network", result: &v1.WizardResult{Errors: map[string]string{"vlanId": "bad VLAN"}}})
	assert.Contains(t, m.View().Content, "bad VLAN")
	assert.Equal(t, 1, m.form.focus, "the first field with an error gets the focus")

	m = update(t, m, operationMsg{step: "network", op: v1.Operation{Phase: v1.OperationFailed, Error: "Configure network failed"}})
	assert.Contains(t, m.View().Content, "Configure network failed")

	result, _ := json.Marshal(v1.WizardResult{Next: v1.StepInstall})
	m = update(t, m, operationMsg{step: "network", op: v1.Operation{Phase: v1.OperationSucceeded, Result: result}})
	assert.Equal(t, screenInstall, m.screen)
}

func TestInstallScreen(t *testing.T) {
	m := newTestModel()
	m.screen = screenInstall
	m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventLog, Line: "Partitioning /dev/vda"}})
	m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventInstall, Install: &v1.InstallStatus{Phase: v1.InstallRunning, RebootPending: true}}})
	view := m.View().Content
	assert.Contains(t, view, "Partitioning /dev/vda")
	assert.Contains(t, view, "The system will reboot")
	assert.Contains(t, view, "Ctrl+C cancel the reboot")
	assertConsoleGlyphs(t, view)

	next, cmd := m.Update(cancelRebootMsg{})
	require.NotNil(t, cmd)
	assert.True(t, next.(Model).Shell, "cancelling the reboot opens a shell")
}

func TestDashboard(t *testing.T) {
	m := newTestModel()
	m.sys.Mode = v1.ModeDashboard
	m.screen = screenDashboard
	m = update(t, m, dashboardMsg{dashboard: &v1.Dashboard{Hostname: "node1", Address: "10.0.0.5", ClusterStatus: "Ready", NodeStatus: "NotReady"}})
	view := m.View().Content
	assert.Contains(t, view, "Unavailable", "the management URL is unavailable without a VIP")
	assert.Contains(t, view, "node1")
	assertConsoleGlyphs(t, view)

	m = update(t, m, key("f12"))
	assert.Equal(t, screenUnlock, m.screen)
	m = update(t, m, unlockMsg{ok: false})
	assert.Contains(t, m.View().Content, "Invalid password")
	next, cmd := m.Update(unlockMsg{ok: true})
	require.NotNil(t, cmd)
	assert.True(t, next.(Model).Shell)
	m = update(t, m, key("esc"))
	assert.Equal(t, screenDashboard, m.screen)
}

func TestFits80x24(t *testing.T) {
	m := newTestModel()
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, wizardMsg{wizard: &v1.Wizard{Steps: []v1.WizardStep{networkStep}}})
	for i, line := range strings.Split(ansiCodes.ReplaceAllString(m.View().Content, ""), "\n") {
		assert.LessOrEqual(t, len([]rune(line)), 80, "line %d is wider than 80 columns: %q", i, line)
	}
}
