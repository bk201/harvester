package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/apiclient"
)

// API is the part of the installer API the client uses.
type API interface {
	System(ctx context.Context) (*v1.System, error)
	AcquireLease(ctx context.Context, holder string) (*v1.Lease, error)
	Wizard(ctx context.Context) (*v1.Wizard, error)
	SubmitStep(ctx context.Context, id string, values map[string]string, preview bool) (*v1.WizardResult, error)
	Install(ctx context.Context) (*v1.InstallStatus, error)
	CancelReboot(ctx context.Context) (*v1.InstallStatus, error)
	Dashboard(ctx context.Context) (*v1.Dashboard, error)
	Unlock(ctx context.Context, password string) (bool, error)
	Watch(ctx context.Context, path string, after int64, fn func(v1.Event) bool) error
}

const (
	leaseHolder   = "harvester-installer ui"
	leaseInterval = 20 * time.Second
	requestTime   = 30 * time.Second
	maxLogLines   = 5000
)

type screen int

const (
	screenConnecting screen = iota
	screenWizard
	screenInstall
	screenDashboard
	screenUnlock
)

// Messages from commands.
type (
	systemMsg struct {
		sys     *v1.System
		install *v1.InstallStatus
		err     error
	}
	leaseMsg  struct{ err error }
	leaseTick struct{}
	wizardMsg struct {
		wizard *v1.Wizard
		goTo   string
		err    error
	}
	submitMsg struct {
		step    string
		preview bool
		result  *v1.WizardResult
		err     error
	}
	operationMsg struct {
		step string
		op   v1.Operation
		err  error
	}
	eventMsg struct {
		event v1.Event
		ch    <-chan v1.Event
	}
	streamEndMsg struct{}
	dashboardMsg struct{ dashboard *v1.Dashboard }
	unlockMsg    struct {
		ok  bool
		err error
	}
	cancelRebootMsg struct{ err error }
)

// Model is the Bubble Tea model of the installer client.
type Model struct {
	api    API
	ctx    context.Context
	width  int
	height int

	screen    screen
	sys       *v1.System
	err       string
	readOnly  string
	wizard    *v1.Wizard
	stepIndex int
	form      *form
	busy      string
	spin      spinner.Model

	install v1.InstallStatus
	logs    []string
	log     viewport.Model

	dashboard *v1.Dashboard
	password  textinput.Model
	unlockErr string

	// Shell is true when the user unlocked the console to get a shell.
	Shell bool
}

// NewModel returns the client model for the API.
func NewModel(ctx context.Context, api API) Model {
	password := textinput.New()
	password.Prompt = ""
	password.EchoMode = textinput.EchoPassword
	password.EchoCharacter = '*'
	return Model{
		api:      api,
		ctx:      ctx,
		width:    80,
		height:   24,
		spin:     spinner.New(spinner.WithSpinner(spinner.Line), spinner.WithStyle(styleWarn)),
		log:      viewport.New(viewport.WithWidth(74), viewport.WithHeight(12)),
		password: password,
	}
}

func (m Model) request() (context.Context, context.CancelFunc) {
	return context.WithTimeout(m.ctx, requestTime)
}

// Init asks the server what to show.
func (m Model) Init() tea.Cmd {
	return tea.Batch(m.spin.Tick, m.fetchSystem())
}

func (m Model) fetchSystem() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		sys, err := m.api.System(ctx)
		if err != nil {
			return systemMsg{err: err}
		}
		install, err := m.api.Install(ctx)
		return systemMsg{sys: sys, install: install, err: err}
	}
}

func (m Model) acquireLease() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		_, err := m.api.AcquireLease(ctx, leaseHolder)
		return leaseMsg{err: err}
	}
}

func (m Model) fetchWizard(goTo string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		w, err := m.api.Wizard(ctx)
		return wizardMsg{wizard: w, goTo: goTo, err: err}
	}
}

func (m Model) submit(step string, values map[string]string, preview bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		result, err := m.api.SubmitStep(ctx, step, values, preview)
		return submitMsg{step: step, preview: preview, result: result, err: err}
	}
}

// waitOperation follows an operation until it ends.
func (m Model) waitOperation(step string, op v1.Operation) tea.Cmd {
	return func() tea.Msg {
		final := op
		err := m.api.Watch(m.ctx, apiclient.OperationEvents(op.ID), 0, func(e v1.Event) bool {
			final = *e.Operation
			return final.Phase != v1.OperationRunning
		})
		return operationMsg{step: step, op: final, err: err}
	}
}

// watch streams the events of path into the model. The stream starts when
// the command runs, not when Update returns it.
func (m Model) watch(path string) tea.Cmd {
	return func() tea.Msg {
		ch := make(chan v1.Event, 256)
		go func() {
			defer close(ch)
			_ = m.api.Watch(m.ctx, path, 0, func(e v1.Event) bool {
				select {
				case ch <- e:
					return false
				case <-m.ctx.Done():
					return true
				}
			})
		}()
		return nextEvent(ch)()
	}
}

func nextEvent(ch <-chan v1.Event) tea.Cmd {
	return func() tea.Msg {
		e, ok := <-ch
		if !ok {
			return streamEndMsg{}
		}
		return eventMsg{event: e, ch: ch}
	}
}

// Update handles messages.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.log.SetWidth(max(20, m.width-6))
		m.log.SetHeight(max(5, m.height-10))
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case systemMsg:
		return m.onSystem(msg)
	case leaseMsg:
		m.readOnly = ""
		if msg.err != nil {
			m.readOnly = fmt.Sprintf("Read only: %v", msg.err)
		}
		return m, tea.Tick(leaseInterval, func(time.Time) tea.Msg { return leaseTick{} })
	case leaseTick:
		return m, m.acquireLease()
	case wizardMsg:
		return m.onWizard(msg)
	case submitMsg:
		return m.onSubmit(msg)
	case operationMsg:
		return m.onOperation(msg)
	case eventMsg:
		m.onEvent(msg.event)
		return m, nextEvent(msg.ch)
	case dashboardMsg:
		m.dashboard = msg.dashboard
		return m, nil
	case unlockMsg:
		if msg.err != nil {
			m.unlockErr = msg.err.Error()
			return m, nil
		}
		if !msg.ok {
			m.unlockErr = "Invalid password"
			m.password.SetValue("")
			return m, nil
		}
		m.Shell = true
		return m, tea.Quit
	case cancelRebootMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		// As in the legacy console, cancelling the reboot leaves the
		// installer for a shell.
		m.Shell = true
		return m, tea.Quit
	case tea.KeyPressMsg:
		return m.onKey(msg)
	}
	return m, nil
}

func (m Model) onSystem(msg systemMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = fmt.Sprintf("Cannot reach the installer: %v", msg.err)
		// The server may still be starting.
		return m, tea.Tick(2*time.Second, func(time.Time) tea.Msg { return m.fetchSystem()() })
	}
	m.err = ""
	m.sys = msg.sys
	if m.sys.Mode == v1.ModeDashboard {
		m.screen = screenDashboard
		return m, tea.Batch(m.watch(apiclient.DashboardEvents), m.fetchDashboard())
	}
	if msg.install != nil && msg.install.Phase != v1.InstallIdle {
		m.screen = screenInstall
		m.install = *msg.install
		return m, tea.Batch(m.acquireLease(), m.watch(apiclient.InstallEvents))
	}
	return m, tea.Batch(m.acquireLease(), m.fetchWizard(""))
}

func (m Model) fetchDashboard() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		d, err := m.api.Dashboard(ctx)
		if err != nil {
			return nil
		}
		return dashboardMsg{dashboard: d}
	}
}

func (m Model) onWizard(msg wizardMsg) (tea.Model, tea.Cmd) {
	m.busy = ""
	if msg.err != nil {
		m.err = msg.err.Error()
		return m, nil
	}
	m.err = ""
	m.wizard = msg.wizard
	m.screen = screenWizard
	index := m.stepIndex
	if msg.goTo != "" {
		index = slices.IndexFunc(m.wizard.Steps, func(s v1.WizardStep) bool { return s.ID == msg.goTo })
	}
	m.stepIndex = min(max(index, 0), max(len(m.wizard.Steps)-1, 0))
	if len(m.wizard.Steps) == 0 {
		m.err = "The installer has no steps to show"
		return m, nil
	}
	m.form = newForm(m.wizard.Steps[m.stepIndex], nil, m.width)
	return m, m.form.focusCmd()
}

func (m Model) currentStep() string {
	if m.wizard == nil || m.stepIndex >= len(m.wizard.Steps) {
		return ""
	}
	return m.wizard.Steps[m.stepIndex].ID
}

func (m Model) onSubmit(msg submitMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.busy = ""
		m.form.errors = map[string]string{"": msg.err.Error()}
		return m, nil
	}
	result := msg.result
	if msg.preview {
		if result.Step != nil && msg.step == m.currentStep() {
			typed := m.form.values()
			focus := m.form.fields[m.form.focus].def.ID
			m.form = newForm(*result.Step, typed, m.width)
			return m, m.form.focusField(focus)
		}
		return m, nil
	}
	if len(result.Errors) > 0 {
		m.busy = ""
		m.form.errors = result.Errors
		for _, f := range m.form.fields {
			if _, ok := result.Errors[f.def.ID]; ok {
				return m, m.form.focusField(f.def.ID)
			}
		}
		return m, nil
	}
	if result.Operation != nil {
		m.busy = "Applying..."
		return m, m.waitOperation(msg.step, *result.Operation)
	}
	return m.afterStep(result.Next)
}

func (m Model) onOperation(msg operationMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.busy = ""
		m.form.errors = map[string]string{"": msg.err.Error()}
		return m, nil
	}
	if msg.op.Phase == v1.OperationFailed {
		m.busy = ""
		m.form.errors = map[string]string{"": msg.op.Error}
		return m, nil
	}
	var result v1.WizardResult
	if len(msg.op.Result) > 0 {
		if err := json.Unmarshal(msg.op.Result, &result); err != nil {
			m.busy = ""
			m.form.errors = map[string]string{"": err.Error()}
			return m, nil
		}
	}
	return m.afterStep(result.Next)
}

// afterStep goes to the next step, which can change with the choices, or
// to the install.
func (m Model) afterStep(next string) (tea.Model, tea.Cmd) {
	if next == v1.StepInstall {
		m.busy = ""
		m.screen = screenInstall
		m.install = v1.InstallStatus{Phase: v1.InstallRunning}
		return m, m.watch(apiclient.InstallEvents)
	}
	m.busy = "Loading..."
	return m, m.fetchWizard(next)
}

func (m *Model) onEvent(e v1.Event) {
	switch e.Type {
	case v1.EventLog:
		m.logs = append(m.logs, e.Line)
		if len(m.logs) > maxLogLines {
			m.logs = m.logs[len(m.logs)-maxLogLines:]
		}
		atBottom := m.log.AtBottom()
		m.log.SetContent(strings.Join(m.logs, "\n"))
		if atBottom {
			m.log.GotoBottom()
		}
	case v1.EventInstall:
		m.install = *e.Install
	case v1.EventDashboard:
		m.dashboard = e.Dashboard
	}
}

func (m Model) onKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch m.screen {
	case screenWizard:
		if m.busy != "" || m.form == nil {
			return m, nil
		}
		action, cmd := m.form.update(msg)
		switch action {
		case formSubmit:
			m.busy = "Checking..."
			m.form.errors = nil
			return m, m.submit(m.currentStep(), m.form.values(), false)
		case formPreview:
			return m, m.submit(m.currentStep(), m.form.values(), true)
		case formBack:
			if m.stepIndex > 0 {
				m.stepIndex--
				m.form = newForm(m.wizard.Steps[m.stepIndex], nil, m.width)
				return m, tea.Batch(m.form.focusCmd(), m.fetchWizard(m.currentStep()))
			}
		}
		return m, cmd
	case screenInstall:
		switch key {
		case "ctrl+c":
			if m.install.RebootPending {
				return m, func() tea.Msg {
					ctx, cancel := m.request()
					defer cancel()
					_, err := m.api.CancelReboot(ctx)
					return cancelRebootMsg{err: err}
				}
			}
		case "up", "down", "pgup", "pgdown", "home", "end":
			var cmd tea.Cmd
			m.log, cmd = m.log.Update(msg)
			return m, cmd
		}
	case screenDashboard:
		if key == "f12" {
			m.screen = screenUnlock
			m.unlockErr = ""
			m.password.SetValue("")
			return m, m.password.Focus()
		}
	case screenUnlock:
		switch key {
		case "esc":
			m.screen = screenDashboard
			m.password.Blur()
			return m, nil
		case "enter":
			password := m.password.Value()
			return m, func() tea.Msg {
				ctx, cancel := m.request()
				defer cancel()
				ok, err := m.api.Unlock(ctx, password)
				return unlockMsg{ok: ok, err: err}
			}
		}
		var cmd tea.Cmd
		m.password, cmd = m.password.Update(msg)
		return m, cmd
	}
	return m, nil
}

// View renders the current screen.
func (m Model) View() tea.View {
	var title, body, hints string
	switch m.screen {
	case screenConnecting:
		title = "Harvester installer"
		body = m.spin.View() + " Connecting to the installer..."
		if m.err != "" {
			body += "\n\n" + styleError.Render(m.err)
		}
	case screenWizard:
		step := m.wizard.Steps[m.stepIndex]
		title = step.Title
		body = m.form.view()
		hints = m.form.hints()
		if m.busy != "" {
			body += "\n\n" + m.spin.View() + " " + m.busy
		}
	case screenInstall:
		title, body, hints = m.installView()
	case screenDashboard, screenUnlock:
		title, body, hints = m.dashboardView()
	}
	if m.err != "" && m.screen != screenConnecting {
		body += "\n\n" + styleError.Render(m.err)
	}
	if m.readOnly != "" && m.screen == screenWizard {
		body += "\n\n" + styleWarn.Render(m.readOnly)
	}

	width := max(40, m.width-2)
	frame := styleFrame.Width(width).Render(styleTitle.Render(title) + "\n\n" + body)
	header := styleDim.Render("Harvester " + m.version())
	parts := []string{header, frame}
	if hints != "" {
		parts = append(parts, styleDim.Render(hints))
	}
	v := tea.NewView(lipgloss.JoinVertical(lipgloss.Left, parts...))
	v.AltScreen = true
	return v
}

func (m Model) version() string {
	if m.sys == nil {
		return ""
	}
	return m.sys.Version
}

func (m Model) installView() (string, string, string) {
	title := "Installing Harvester"
	status := m.spin.View() + " Installing..."
	hints := "↑/↓ scroll the log"
	switch {
	case m.install.Phase == v1.InstallFailed:
		status = styleError.Render("Installation failed: " + m.install.Error)
	case m.install.RebootCancelled:
		status = styleOK.Render("Installation completed. The reboot was cancelled.")
	case m.install.RebootPending:
		status = styleOK.Render("Installation completed. The system will reboot.")
		hints = "Ctrl+C cancel the reboot and open a shell · ↑/↓ scroll the log"
	case m.install.Phase == v1.InstallSucceeded:
		status = styleOK.Render("Installation completed.")
	}
	m.log.SetWidth(max(20, m.width-6))
	m.log.SetHeight(max(5, m.height-10))
	return title, status + "\n\n" + m.log.View(), hints
}

func (m Model) dashboardView() (string, string, string) {
	d := m.dashboard
	if d == nil {
		return "Harvester", m.spin.View() + " Loading...", ""
	}
	url := d.ManagementURL
	if url == "" {
		url = "Unavailable"
	}
	row := func(label, value string) string { return styleLabel.Render(label) + value + "\n" }
	body := styleTitle.Render("Harvester Cluster") + "\n" +
		row("Management URL", url) +
		row("Status", statusText(d.ClusterStatus)) + "\n" +
		styleTitle.Render("Node") + "\n" +
		row("Hostname", d.Hostname) +
		row("IP Address", d.Address) +
		row("Status", statusText(d.NodeStatus))
	hints := "F12 switch to the shell"
	if m.screen == screenUnlock {
		body += "\n" + styleLabel.Render("Admin password") + m.password.View()
		if m.unlockErr != "" {
			body += "\n" + styleLabel.Render("") + styleError.Render(m.unlockErr)
		}
		hints = "Enter unlock · Esc back"
	}
	return "Harvester", strings.TrimRight(body, "\n"), hints
}

func statusText(status string) string {
	switch status {
	case "Ready":
		return styleOK.Render(status)
	case "NotReady":
		return styleWarn.Render(status)
	}
	return status
}

// errNoServer is returned when the server socket is missing.
var errNoServer = errors.New("the installer server is not running")
