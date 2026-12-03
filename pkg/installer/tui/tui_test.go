package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/apiclient"
)

func press(k string) tea.KeyPressMsg {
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
		f.update(press(string(r)))
	}
}

var networkStep = v1.WizardStep{ID: "network", Name: "Network", Title: "Network", Note: "a note", Fields: []v1.WizardField{
	{ID: "interfaces", Label: "Management NICs", Kind: v1.FieldMultiSelect, Help: "More than one NIC forms a bond.", Options: []v1.WizardOption{
		{Value: "eth0", Text: "eth0", Detail: "52:54:00:00:00:01  up"}, {Value: "eth1", Text: "eth1", Detail: "52:54:00:00:00:02  up"},
	}},
	{ID: "vlanId", Label: "VLAN ID", Kind: v1.FieldText, Placeholder: "none"},
	{ID: "method", Label: "IPv4 Method", Kind: v1.FieldSelect, Value: "dhcp", Preview: true, Options: []v1.WizardOption{
		{Value: "dhcp", Text: "Automatic (DHCP)"}, {Value: "static", Text: "Static"},
	}},
	{ID: "token", Label: "Token", Kind: v1.FieldPassword, Section: "Cluster"},
}}

func TestForm(t *testing.T) {
	f := newForm(networkStep, nil, 80)
	f.focusCmd()

	action, _ := f.update(press("down"))
	assert.Equal(t, formNone, action)
	f.update(press("space"))
	assert.Equal(t, "eth1", f.values()["interfaces"], "down moves within the checklist first")

	f.update(press("down"))
	assert.Equal(t, 1, f.focus, "down past the last option moves to the next field")
	typeText(f, "100")
	f.update(press("enter"))
	assert.Equal(t, 2, f.focus, "enter moves to the next field")

	action, _ = f.update(press("right"))
	assert.Equal(t, formPreview, action, "a select that changes the step asks for a preview")
	f.update(press("down"))
	typeText(f, "secret")
	action, _ = f.update(press("enter"))
	assert.Equal(t, formSubmit, action, "enter on the last field submits")

	assert.Equal(t, map[string]string{"interfaces": "eth1", "vlanId": "100", "method": "static", "token": "secret"}, f.values())
	assert.NotContains(t, f.view(40), "secret", "passwords are masked")

	action, _ = f.update(press("esc"))
	assert.Equal(t, formBack, action)

	// A preview keeps what the user typed.
	g := newForm(networkStep, f.values(), 80)
	assert.Equal(t, "100", g.values()["vlanId"])
	assert.Equal(t, "static", g.values()["method"])
}

func TestFormErrors(t *testing.T) {
	f := newForm(networkStep, nil, 80)
	f.errors = map[string]string{"vlanId": "VLAN ID should be a number 1 ~ 4094.", "": "Configure network failed"}
	view := f.view(40)
	assert.Contains(t, view, "VLAN ID should be a number")
	assert.Contains(t, view, "Configure network failed")
}

func TestFormLongLabel(t *testing.T) {
	step := v1.WizardStep{ID: "ssh", Fields: []v1.WizardField{
		{ID: "passwordAuth", Label: "SSH password authentication", Kind: v1.FieldSelect, Value: "yes", Options: []v1.WizardOption{
			{Value: "yes", Text: "Enabled"}, {Value: "no", Text: "Disabled"},
		}},
	}}
	lines := strings.Split(ansiCodes.ReplaceAllString(newForm(step, nil, 70).view(10), ""), "\n")
	require.Len(t, lines, 2, "a long label takes a line of its own")
	assert.Equal(t, "▶ SSH password authentication", strings.TrimSpace(lines[0]), "the focused label is marked")
	assert.Equal(t, strings.Repeat(" ", markerWidth+labelWidth)+" Enabled   Disabled", strings.TrimRight(lines[1], " "))
}

func TestWidgets(t *testing.T) {
	f := newForm(v1.WizardStep{Fields: []v1.WizardField{
		{ID: "method", Kind: v1.FieldSelect, Options: []v1.WizardOption{{Value: "dhcp", Text: "DHCP"}, {Value: "static", Text: "Static"}}},
		{ID: "bond", Kind: v1.FieldSelect, Options: []v1.WizardOption{{Value: "a", Text: "a"}, {Value: "b", Text: "b"}, {Value: "c", Text: "c"}, {Value: "d", Text: "d"}}},
		{ID: "mode", Kind: v1.FieldSelect, Options: []v1.WizardOption{{Value: "create", Text: "Create", Description: "A new cluster"}, {Value: "join", Text: "Join"}}},
		{ID: "disk", Kind: v1.FieldSelect, Options: []v1.WizardOption{{Value: "/dev/vda", Text: "vda 500G", Detail: "QEMU HARDDISK"}}},
		{ID: "nics", Kind: v1.FieldMultiSelect},
		{ID: "name", Kind: v1.FieldText},
	}}, nil, 60)
	widgets := make([]widget, 0, len(f.fields))
	for _, field := range f.fields {
		widgets = append(widgets, field.widget)
	}
	assert.Equal(t, []widget{widgetRadio, widgetCycle, widgetList, widgetList, widgetChecks, widgetText}, widgets)

	// A list changes its choice with up and down, then leaves the field.
	f.focus = 2
	action, _ := f.update(press("down"))
	assert.Equal(t, formNone, action)
	assert.Equal(t, "join", f.values()["mode"])
	f.update(press("down"))
	assert.Equal(t, 3, f.focus)

	view := ansiCodes.ReplaceAllString(f.view(30), "")
	assert.Contains(t, view, "Join")
	assert.NotContains(t, view, "A new cluster", "only the chosen option of the focused list is described")
	assert.Contains(t, view, "vda 500G  QEMU HARDDISK", "details show in a column")
}

func TestFormScrolls(t *testing.T) {
	fields := make([]v1.WizardField, 0, 8)
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		fields = append(fields, v1.WizardField{ID: id, Label: id, Kind: v1.FieldText, Value: "value " + id})
	}
	f := newForm(v1.WizardStep{Fields: fields}, nil, 60)
	f.focusField("h")
	view := ansiCodes.ReplaceAllString(f.view(4), "")
	assert.Contains(t, view, "value h", "the focused field shows")
	assert.Contains(t, view, "↑ more")
	assert.NotContains(t, view, "value a")
}

func TestSummary(t *testing.T) {
	step := v1.WizardStep{ID: "confirm", Summary: []v1.SummarySection{
		{Title: "Network", Items: []v1.SummaryItem{{Label: "Hostname", Value: "node1"}}},
		{Title: "Cluster", Items: []v1.SummaryItem{{Label: "VIP", Value: "10.0.0.100"}}},
	}, Note: "The disks will be formatted."}
	narrow := ansiCodes.ReplaceAllString(newForm(step, nil, 60).view(20), "")
	assert.Contains(t, narrow, "Hostname          node1")
	wide := strings.Split(ansiCodes.ReplaceAllString(newForm(step, nil, 120).view(20), ""), "\n")
	assert.Contains(t, wide[0], "Network")
	assert.Contains(t, wide[0], "Cluster", "a wide screen shows the sections in two columns")
	keys := newForm(step, nil, 60).keys()
	assert.Equal(t, "install", keys[len(keys)-1].Help().Desc, "the main action is last")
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
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m.screen = screenInstall
	m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventLog, Line: "Importing image archive 1/2: a.tar.zst..."}})
	m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventInstall, Install: &v1.InstallStatus{Phase: v1.InstallRunning,
		Stages: []string{"Checking", "Loading images", "Finishing"}, Stage: "Loading images", Progress: 50}}})
	view := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, view, "Loading images")
	assert.Contains(t, view, "50%")
	assert.NotContains(t, view, "Importing image archive 1/2", "the output is hidden at first")
	assert.Contains(t, view, "l show the output")
	assertConsoleGlyphs(t, m.View().Content)

	for i := 0; i < 50; i++ {
		m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventLog, Line: fmt.Sprintf("line %d", i)}})
	}
	m = update(t, m, press("l"))
	split := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, split, "Loading images", "the split view keeps the progress")
	assert.Contains(t, split, "line 49", "the split view shows the latest output")
	assert.NotContains(t, split, "line 33")
	m = update(t, m, press("l"))
	logView := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, logView, "Install log")
	assert.Contains(t, logView, "line 49")
	assert.Contains(t, logView, "line 33", "the log fills the screen")
	m = update(t, m, press("l"))
	assert.NotContains(t, ansiCodes.ReplaceAllString(m.View().Content, ""), "line 49", "a third press hides the log")

	rebootAt := time.Now().Add(5 * time.Second)
	m = update(t, m, eventMsg{event: v1.Event{Type: v1.EventInstall, Install: &v1.InstallStatus{Phase: v1.InstallRunning,
		RebootPending: true, RebootAt: &rebootAt, Progress: 100}}})
	view = ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, view, "The system reboots in")
	assert.Contains(t, view, "cancel the reboot")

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

	m = update(t, m, press("f12"))
	assert.Equal(t, screenUnlock, m.screen)
	m = update(t, m, unlockMsg{ok: false})
	assert.Contains(t, m.View().Content, "Invalid password")
	next, cmd := m.Update(unlockMsg{ok: true})
	require.NotNil(t, cmd)
	assert.True(t, next.(Model).Shell)
	m = update(t, m, press("esc"))
	assert.Equal(t, screenDashboard, m.screen)
}

// TestScreensFit renders every screen at the sizes of a serial console
// and of the VGA console with the cirrus and virtio displays.
func TestScreensFit(t *testing.T) {
	summary := v1.WizardStep{ID: "confirm", Name: "Summary", Title: "Summary", Note: "Continue?"}
	for _, title := range []string{"Installation", "Disks", "Network", "Cluster", "Services", "SSH"} {
		summary.Summary = append(summary.Summary, v1.SummarySection{Title: title, Items: []v1.SummaryItem{
			{Label: "First", Value: "a value"}, {Label: "Second", Value: "another value"}, {Label: "Third", Value: "a third, longer value of this item"},
		}})
	}
	wizard := &v1.Wizard{Steps: []v1.WizardStep{networkStep, summary}}
	screens := map[string]func(Model) Model{
		"wizard": func(m Model) Model { return update(t, m, wizardMsg{wizard: wizard}) },
		"summary": func(m Model) Model {
			return update(t, m, wizardMsg{wizard: wizard, goTo: "confirm"})
		},
		"install": func(m Model) Model {
			m = update(t, m, wizardMsg{wizard: wizard})
			m.screen = screenInstall
			for i := 0; i < 100; i++ {
				m.onEvent(v1.Event{Type: v1.EventLog, Line: strings.Repeat("a long line of install output ", 6)})
			}
			return update(t, m, eventMsg{event: v1.Event{Type: v1.EventInstall, Install: &v1.InstallStatus{Phase: v1.InstallRunning,
				Stages: []string{"One", "Two", "Three", "Four", "Five"}, Stage: "Three", Progress: 40}}})
		},
		"dashboard": func(m Model) Model {
			m.screen = screenDashboard
			return update(t, m, dashboardMsg{dashboard: &v1.Dashboard{ManagementURL: "https://10.0.0.100", Hostname: "node1",
				Address: "10.0.0.5", ClusterStatus: "Ready", NodeStatus: "Ready"}})
		},
	}
	for _, size := range [][2]int{{80, 24}, {128, 48}, {160, 50}} {
		for name, show := range screens {
			m := newTestModel()
			m = update(t, m, tea.WindowSizeMsg{Width: size[0], Height: size[1]})
			view := show(m).View().Content
			lines := strings.Split(ansiCodes.ReplaceAllString(view, ""), "\n")
			assert.Len(t, lines, size[1], "%s at %dx%d fills the screen", name, size[0], size[1])
			for i, line := range lines {
				assert.LessOrEqual(t, len([]rune(line)), size[0], "%s at %dx%d: line %d is too wide: %q", name, size[0], size[1], i, line)
			}
			assertConsoleGlyphs(t, view)
		}
	}
}

func TestNestedField(t *testing.T) {
	step := v1.WizardStep{ID: "mode", Fields: []v1.WizardField{
		{ID: "mode", Label: "Mode", Kind: v1.FieldSelect, Value: "join", Options: []v1.WizardOption{
			{Value: "create", Text: "Create", Description: "A new cluster"},
			{Value: "join", Text: "Join", Description: "An existing cluster"},
			{Value: "install", Text: "Install only", Description: "Binaries only"},
		}},
		{ID: "role", Label: "Role", Kind: v1.FieldSelect, Under: "mode", Value: "worker", Options: []v1.WizardOption{
			{Value: "default", Text: "Default", Description: "Any role"}, {Value: "worker", Text: "Worker", Description: "Workloads only"},
		}},
	}}
	f := newForm(step, nil, 70)
	lines := strings.Split(ansiCodes.ReplaceAllString(f.view(30), ""), "\n")
	join := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Join") })
	role := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Role") })
	install := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Install only") })
	assert.Less(t, join, role, "the role follows the join option")
	assert.Less(t, role, install, "the role comes before the next option")
	assert.Contains(t, lines[role+2], "Worker")

	f.update(press("enter"))
	assert.Equal(t, 1, f.focus, "enter moves into the field under the option")
	assert.Contains(t, ansiCodes.ReplaceAllString(f.view(30), ""), "▶ Role")
}

func TestHelpArea(t *testing.T) {
	m := newTestModel()
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, wizardMsg{wizard: &v1.Wizard{Steps: []v1.WizardStep{networkStep}}})
	assert.NotContains(t, m.form.view(18), "More than one NIC forms a bond", "help is not shown among the fields")
	lines := strings.Split(ansiCodes.ReplaceAllString(m.View().Content, ""), "\n")
	help := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "More than one NIC forms a bond") })
	require.Positive(t, help)
	assert.Equal(t, len(lines)-3, help, "the help is at the bottom of the content")
}

func TestConfirmInstall(t *testing.T) {
	m := newTestModel()
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	summary := v1.WizardStep{ID: confirmStep, Name: "Summary", Title: "Summary", Note: "The disks will be formatted.",
		Summary: []v1.SummarySection{{Title: "Disks", Items: []v1.SummaryItem{{Label: "Installation disk", Value: "/dev/vda"}}}}}
	m = update(t, m, wizardMsg{wizard: &v1.Wizard{Steps: []v1.WizardStep{summary}}})

	next, cmd := m.Update(press("enter"))
	m = next.(Model)
	assert.Nil(t, cmd, "enter on the summary asks before installing")
	require.True(t, m.confirm)
	view := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, view, "Install Harvester?")
	assert.Contains(t, view, "The disks will be formatted.")
	assert.Contains(t, view, "HARVESTER INSTALLER", "the dialog is drawn over the page")
	assert.Contains(t, view, "esc cancel")
	lines := strings.Split(view, "\n")
	assert.Len(t, lines, 24)
	dialog := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "Install Harvester?") })
	assert.Greater(t, dialog, 4, "the dialog is in the middle of the screen")
	assert.Greater(t, strings.Index(lines[dialog], "Install Harvester?"), 10)
	for i, line := range lines {
		assert.LessOrEqual(t, len([]rune(line)), 80, "line %d is too wide", i)
	}

	next, cmd = m.Update(press("enter"))
	m = next.(Model)
	assert.Nil(t, cmd, "cancel is chosen at first")
	assert.False(t, m.confirm)
	assert.Empty(t, m.busy)

	m = update(t, m, press("enter"))
	m = update(t, m, press("esc"))
	assert.False(t, m.confirm, "esc closes the dialog")

	m = update(t, m, press("enter"))
	m = update(t, m, press("left"))
	require.True(t, m.confirmInstall)
	next, cmd = m.Update(press("enter"))
	assert.NotNil(t, cmd, "install submits the summary")
	assert.NotEmpty(t, next.(Model).busy)
}

func TestWarnings(t *testing.T) {
	f := newForm(v1.WizardStep{ID: "preflight", Warnings: []string{"Only 15GiB RAM detected."}, Note: "Harvester may not work well."}, nil, 60)
	view := ansiCodes.ReplaceAllString(f.view(20), "")
	assert.Contains(t, view, "! Only 15GiB RAM detected.")
	assert.Contains(t, view, "Press Enter to proceed anyway.")
	keys := f.keys()
	assert.Equal(t, "proceed anyway", keys[len(keys)-1].Help().Desc, "the main action is last")
}

func TestLongList(t *testing.T) {
	var opts []v1.WizardOption
	for i := 0; i < 20; i++ {
		size := "1.8T"
		if i == 0 {
			size = "447.1G"
		}
		opts = append(opts, v1.WizardOption{Value: fmt.Sprintf("d%02d", i), Text: fmt.Sprintf("disk%02d", i), Detail: size + "  MODEL"})
	}
	f := newForm(v1.WizardStep{Fields: []v1.WizardField{
		{ID: "disk", Label: "Disk", Kind: v1.FieldSelect, Value: "d17", Options: opts},
		{ID: "other", Label: "Other", Kind: v1.FieldText},
	}}, nil, 70)

	view := ansiCodes.ReplaceAllString(f.view(30), "")
	assert.Contains(t, view, "disk17", "the chosen option shows")
	assert.Contains(t, view, "↑ 12 more")
	assert.NotContains(t, view, "disk05", "a long list shows a window")
	assert.Contains(t, view, "disk17  1.8T    MODEL", "details are lined up in columns")

	f.focusField("other")
	lines := strings.Split(ansiCodes.ReplaceAllString(f.view(30), ""), "\n")
	assert.Len(t, slices.DeleteFunc(lines, func(l string) bool { return !strings.Contains(l, "disk") }), 1,
		"a long list without the focus shows only its choice")
}

func TestCheckBoxHelp(t *testing.T) {
	f := newForm(v1.WizardStep{Fields: []v1.WizardField{{ID: "addons", Kind: v1.FieldMultiSelect, Options: []v1.WizardOption{
		{Value: "a", Text: "a", Description: "first addon"}, {Value: "b", Text: "b", Description: "second addon"},
	}}}}, nil, 60)
	assert.Equal(t, "first addon", f.help())
	f.update(press("down"))
	assert.Equal(t, "second addon", f.help(), "the help follows the cursor")
}

func TestWebInstaller(t *testing.T) {
	m := newTestModel()
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, wizardMsg{wizard: &v1.Wizard{Steps: []v1.WizardStep{networkStep}}})

	next, cmd := m.Update(press("f9"))
	m = next.(Model)
	require.NotNil(t, cmd, "F9 starts the web installer")
	assert.Equal(t, screenWeb, m.screen)

	m = update(t, m, webMsg{remote: &v1.Remote{Enabled: true, URLs: []string{"https://10.0.11.41"}, Code: "K7QM-3PXD",
		Fingerprint: strings.TrimSuffix(strings.Repeat("AB:", 32), ":")}})
	view := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, view, "https://10.0.11.41")
	assert.Contains(t, view, "K7QM-3PXD")
	assert.Contains(t, view, "Waiting for a browser")
	for i, line := range strings.Split(view, "\n") {
		assert.LessOrEqual(t, len([]rune(line)), 80, "line %d is too wide", i)
	}

	m = update(t, m, webMsg{err: &apiclient.APIError{StatusCode: 409, Message: "this machine has no network address yet"}})
	assert.Contains(t, ansiCodes.ReplaceAllString(m.View().Content, ""), "no network address")

	m = update(t, m, press("esc"))
	assert.Equal(t, screenWizard, m.screen, "esc goes back to the page")
}

func TestControlledFromBrowser(t *testing.T) {
	m := newTestModel()
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, wizardMsg{wizard: &v1.Wizard{Steps: []v1.WizardStep{networkStep}}})
	m = update(t, m, leaseMsg{err: &apiclient.APIError{StatusCode: 409,
		Message: "the lease is held by browser at 10.0.0.9 until 2026-12-03T05:00:00Z"}})
	assert.Equal(t, "browser at 10.0.0.9", m.controlled)
	view := ansiCodes.ReplaceAllString(m.View().Content, "")
	assert.Contains(t, view, "controlled from browser at 10.0.0.9")
	assert.Contains(t, view, "t take back control")

	m = update(t, m, press("space"))
	assert.False(t, m.form.fields[0].checked["eth0"], "the page does not change while another client has control")
	_, cmd := m.Update(press("t"))
	assert.NotNil(t, cmd, "t takes control back")

	m = update(t, m, installMsg{install: &v1.InstallStatus{Phase: v1.InstallRunning}})
	assert.Equal(t, screenInstall, m.screen, "the console shows an install that the browser started")

	m = update(t, m, controlMsg{})
	assert.Empty(t, m.controlled)
}
