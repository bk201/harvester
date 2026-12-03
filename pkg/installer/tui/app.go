package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"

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
	TakeLease(ctx context.Context, holder string) (*v1.Lease, error)
	Remote(ctx context.Context) (*v1.Remote, error)
	EnableRemote(ctx context.Context) (*v1.Remote, error)
	DisableRemote(ctx context.Context) error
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
	screenWeb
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

	// web is the state of the web installer on its screen, webErr why it
	// could not start, and webReturn the screen F9 was pressed on.
	web       *v1.Remote
	webErr    string
	webReturn screen
	// controlled is who has control when another client, such as a
	// browser, holds the lease.
	controlled string

	// confirm shows the dialog that confirms the install, and
	// confirmInstall is true when its Install button is chosen.
	confirm, confirmInstall bool

	// logView is how much of the install output the install screen shows.
	logView logView

	// Shell is true when the user unlocked the console to get a shell.
	Shell bool
}

// NewModel returns the client model for the API.
func NewModel(ctx context.Context, api API) Model {
	password := textinput.New()
	password.Prompt = ""
	password.EchoMode = textinput.EchoPassword
	password.EchoCharacter = '*'
	password.SetStyles(inputStyles())
	return Model{
		api:      api,
		ctx:      ctx,
		width:    80,
		height:   24,
		spin:     spinner.New(spinner.WithSpinner(pulse), spinner.WithStyle(styleHeading)),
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
		m.resizeForm()
		m.resizeLog()
		return m, nil
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case systemMsg:
		return m.onSystem(msg)
	case leaseMsg:
		m.readOnly = ""
		next := tea.Tick(leaseInterval, func(time.Time) tea.Msg { return leaseTick{} })
		if holder := controller(msg.err); holder != "" {
			watching := m.controlled != ""
			m.controlled = holder
			if !watching {
				return m, tea.Batch(next, m.watchControlled())
			}
			return m, next
		}
		if msg.err != nil {
			m.readOnly = fmt.Sprintf("Read only: %v", msg.err)
		}
		if m.controlled != "" && msg.err == nil {
			// The other client left: the console has control again.
			m.controlled = ""
			if m.screen == screenWizard {
				return m, tea.Batch(next, m.fetchWizard(""))
			}
		}
		return m, next
	case controlMsg:
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		m.controlled, m.err = "", ""
		if m.screen == screenWizard {
			return m, m.fetchWizard("")
		}
		return m, nil
	case controlTick:
		if m.controlled == "" || m.screen == screenInstall {
			return m, nil
		}
		return m, tea.Batch(m.readInstall(), m.watchControlled())
	case installMsg:
		if msg.install.Phase != v1.InstallIdle && m.screen != screenInstall {
			m.install = *msg.install
			m.screen = screenInstall
			m.resizeLog()
			return m, m.watch(apiclient.InstallEvents)
		}
		return m, nil
	case webMsg:
		m.webErr = ""
		if msg.err != nil {
			var apiErr *apiclient.APIError
			m.webErr = msg.err.Error()
			if errors.As(msg.err, &apiErr) {
				m.webErr = apiErr.Message
			}
			return m, nil
		}
		m.web = msg.remote
		if m.screen == screenWeb && m.web.Enabled {
			return m, m.readWeb()
		}
		return m, nil
	case webTick:
		if m.screen != screenWeb {
			return m, nil
		}
		return m, func() tea.Msg {
			ctx, cancel := m.request()
			defer cancel()
			r, err := m.api.Remote(ctx)
			return webMsg{remote: r, err: err}
		}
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
		// Cancelling the reboot leaves the installer for a shell.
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
		m.resizeLog()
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
	m.form = newForm(m.wizard.Steps[m.stepIndex], nil, m.contentWidth())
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
			m.form = newForm(*result.Step, typed, m.contentWidth())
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
		m.resizeLog()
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
	if key == "f9" && (m.screen == screenWizard || m.screen == screenInstall) && !m.confirm {
		m.webReturn, m.screen = m.screen, screenWeb
		m.web, m.webErr = nil, ""
		return m, m.enableWeb()
	}
	switch m.screen {
	case screenWeb:
		return m.onWebKey(key)
	case screenWizard:
		if m.controlled != "" {
			if key == "t" {
				return m, m.takeControl()
			}
			return m, nil
		}
		if m.busy != "" || m.form == nil {
			return m, nil
		}
		if m.confirm {
			return m.onConfirmKey(key)
		}
		action, cmd := m.form.update(msg)
		switch action {
		case formSubmit:
			if m.currentStep() == confirmStep {
				// Installing formats the disks: ask once more.
				m.confirm, m.confirmInstall = true, false
				return m, nil
			}
			m.busy = "Checking..."
			m.form.errors = nil
			return m, m.submit(m.currentStep(), m.form.values(), false)
		case formPreview:
			return m, m.submit(m.currentStep(), m.form.values(), true)
		case formBack:
			if m.stepIndex > 0 {
				m.stepIndex--
				m.form = newForm(m.wizard.Steps[m.stepIndex], nil, m.contentWidth())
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
		case "l":
			m.logView = (m.logView + 1) % logViews
			return m, nil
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
	pages := m.pages()
	l := newLayout(m.width, m.height, pages)
	var content string
	switch m.screen {
	case screenDashboard, screenUnlock:
		content = m.dashboardView()
	case screenInstall:
		title, body, keys := m.installView(l)
		// The web installer can follow a running install; after it, the
		// key bar keeps room for cancelling the reboot.
		if m.install.Phase == v1.InstallRunning && !m.install.RebootPending {
			keys = append([]key.Binding{keyBinding("f9", "web installer")}, keys...)
		}
		content = l.screen(m.titleBar(l), pages, title, "", body, keys)
	case screenWeb:
		title, body, keys := m.webView(l)
		content = l.screen(m.titleBar(l), pages, title, "", body, keys)
	case screenWizard:
		step := m.wizard.Steps[m.stepIndex]
		height := l.contentHeight
		var extra []string
		if m.busy != "" {
			extra = append(extra, "", m.spin.View()+" "+m.busy)
		}
		if m.err != "" {
			extra = append(extra, "", styleError.Render("! "+m.err))
		}
		if m.readOnly != "" {
			extra = append(extra, "", styleWarn.Render(m.readOnly))
		}
		// The help of the focused field goes at the bottom, under a rule.
		var help []string
		if text := m.form.help(); text != "" {
			help = append([]string{"", styleRule.Render(strings.Repeat("─", l.contentWidth))},
				wrapped(text, styleDim, "", l.contentWidth)...)
		}
		lines := strings.Split(m.form.view(height-len(extra)-len(help)), "\n")
		lines = append(lines, extra...)
		for len(lines) < height-len(help) {
			lines = append(lines, "")
		}
		body := strings.Join(append(lines, help...), "\n")
		progress := fmt.Sprintf("%d/%d", m.stepIndex+1, len(m.wizard.Steps))
		keys := append([]key.Binding{keyBinding("f9", "web installer")}, m.form.keys()...)
		if m.controlled != "" {
			body, keys = m.controlledView()
		}
		if m.confirm {
			keys = []key.Binding{keyBinding("←/→", "choose"), keyBinding("esc", "cancel"), keyBinding("enter", "confirm")}
		}
		content = l.screen(m.titleBar(l), pages, step.Title, progress, body, keys)
		if m.confirm {
			content = overlay(content, l.width, l.height, m.confirmDialog(l))
		}
	default:
		body := m.spin.View() + " Connecting to the installer..."
		if m.err != "" {
			body += "\n\n" + styleError.Render("! "+m.err)
		}
		content = l.screen(m.titleBar(l), nil, "Starting", "", body, nil)
	}
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

// titleBar is the title bar of the installer screens.
func (m Model) titleBar(l layout) string {
	right := m.version()
	if m.sys != nil && m.sys.Console != "" {
		right += " · " + m.sys.Console
	}
	return titleBar(l.width, "HARVESTER INSTALLER", right)
}

// pages is the list of pages of the wizard, and the install after it.
func (m Model) pages() []pageItem {
	if m.wizard == nil {
		return nil
	}
	var items []pageItem
	for i, s := range m.wizard.Steps {
		name := s.Name
		if name == "" {
			name = s.Title
		}
		state := pagePending
		switch {
		case m.screen == screenInstall || i < m.stepIndex:
			state = pageDone
		case i == m.stepIndex && m.screen == screenWizard:
			state = pageCurrent
		}
		items = append(items, pageItem{name: name, state: state})
	}
	installState := pagePending
	if m.screen == screenInstall {
		installState = pageCurrent
	}
	return append(items, pageItem{name: "Install", state: installState})
}

// contentWidth is the width of the content area of the wizard.
func (m Model) contentWidth() int {
	return newLayout(m.width, m.height, m.pages()).contentWidth
}

// resizeLog sizes the install log to the content area, keeping it at the
// end when it was there.
func (m *Model) resizeLog() {
	l := newLayout(m.width, m.height, m.pages())
	atBottom := m.log.AtBottom()
	m.log.SetWidth(l.contentWidth)
	m.log.SetHeight(l.contentHeight)
	if atBottom {
		m.log.GotoBottom()
	}
}

// resizeForm lays out the form again for a new screen size, keeping what
// was typed.
func (m *Model) resizeForm() {
	if m.form == nil {
		return
	}
	old := m.form
	m.form = newForm(old.step, old.values(), m.contentWidth())
	m.form.focus, m.form.errors, m.form.scroll = old.focus, old.errors, old.scroll
	m.form.focusCmd()
}

func (m Model) version() string {
	if m.sys == nil {
		return ""
	}
	return m.sys.Version
}

// errNoServer is returned when the server socket is missing.
var errNoServer = errors.New("the installer server is not running")
