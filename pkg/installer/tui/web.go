package tui

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/apiclient"
)

// The web installer serves the installer to a browser. F9 starts it and
// shows where to open it and the code to sign in with; a browser that
// signs in takes control, and t takes it back.

// webPoll is how often the console reads the state of the web installer,
// or of the install while a browser has control.
const webPoll = 2 * time.Second

type (
	webMsg struct {
		remote *v1.Remote
		err    error
	}
	webTick     struct{}
	controlMsg  struct{ err error }
	controlTick struct{}
	installMsg  struct{ install *v1.InstallStatus }
)

// leaseHeldBy reads who holds the lease from the server's answer.
var leaseHeldBy = regexp.MustCompile(`held by (.+) until`)

// controller returns who has control when the console could not get the
// lease, or "" when it was another error.
func controller(err error) string {
	var apiErr *apiclient.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 409 {
		return ""
	}
	if m := leaseHeldBy.FindStringSubmatch(apiErr.Message); m != nil {
		return m[1]
	}
	return "another client"
}

func (m Model) enableWeb() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		r, err := m.api.EnableRemote(ctx)
		return webMsg{remote: r, err: err}
	}
}

func (m Model) readWeb() tea.Cmd {
	return tea.Tick(webPoll, func(time.Time) tea.Msg { return webTick{} })
}

func (m Model) disableWeb() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		_ = m.api.DisableRemote(ctx)
		return webMsg{remote: &v1.Remote{}}
	}
}

func (m Model) takeControl() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := m.request()
		defer cancel()
		_, err := m.api.TakeLease(ctx, leaseHolder)
		return controlMsg{err: err}
	}
}

// watchControlled follows the install while a browser has control, to
// show it when the browser starts it.
func (m Model) watchControlled() tea.Cmd {
	return tea.Tick(webPoll, func(time.Time) tea.Msg { return controlTick{} })
}

func (m Model) readInstall() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, requestTime)
		defer cancel()
		install, err := m.api.Install(ctx)
		if err != nil {
			return nil
		}
		return installMsg{install: install}
	}
}

// onWebKey handles keys on the web installer screen.
func (m Model) onWebKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.screen = m.webReturn
	case "x":
		if m.web != nil && m.web.Enabled {
			return m, m.disableWeb()
		}
	}
	return m, nil
}

// webView shows how to open the web installer.
func (m Model) webView(l layout) (string, string, []key.Binding) {
	keys := []key.Binding{keyBinding("esc", "back")}
	var lines []string
	switch {
	case m.webErr != "":
		lines = append(lines, styleError.Render("! "+m.webErr))
	case m.web == nil:
		lines = append(lines, m.spin.View()+" Starting the web installer...")
	case !m.web.Enabled:
		lines = append(lines, "The web installer is stopped.")
	default:
		width := l.contentWidth - 4
		box := make([]string, 0, len(m.web.URLs)+12)
		box = append(box, "Open in a browser:", "")
		for _, u := range m.web.URLs {
			box = append(box, "  "+styleBright.Render(u))
		}
		box = append(box, "", "Sign in with the code:", "", "  "+styleHeading.Render(m.web.Code), "",
			"The browser warns about the certificate, which the installer",
			"signs itself. Its SHA-256 fingerprint must be:")
		for _, l := range fingerprintLines(m.web.Fingerprint) {
			box = append(box, "  "+l)
		}
		lines = append(lines, boxed(box, width)...)
		lines = append(lines, "")
		if m.web.Client != "" {
			lines = append(lines, styleOK.Render("A browser at "+m.web.Client+" signed in and has control."))
		} else {
			lines = append(lines, m.spin.View()+" Waiting for a browser to sign in.")
		}
		keys = append([]key.Binding{keyBinding("x", "stop the web installer")}, keys...)
	}
	return "Web installer", strings.Join(lines, "\n"), keys
}

// fingerprintLines splits a fingerprint in two lines of 16 pairs.
func fingerprintLines(fp string) []string {
	pairs := strings.Split(fp, ":")
	if len(pairs) <= 16 {
		return []string{fp}
	}
	return []string{strings.Join(pairs[:16], ":"), strings.Join(pairs[16:], ":")}
}

// controlledView replaces a page while another client has control.
func (m Model) controlledView() (string, []key.Binding) {
	lines := []string{
		"The installation is controlled from " + styleBright.Render(m.controlled) + ".",
		"",
		"This console shows the install when it starts.",
	}
	return strings.Join(lines, "\n"), []key.Binding{keyBinding("f9", "web installer"), keyBinding("t", "take back control")}
}
