package server

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/session"
)

// browser is a web client of the web installer.
type browser struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
}

func newBrowser(t *testing.T, env *testEnv) *browser {
	srv := httptest.NewTLSServer(env.srv.RemoteHandler())
	t.Cleanup(srv.Close)
	client := srv.Client()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client.Jar = jar
	return &browser{t: t, srv: srv, client: client}
}

func (b *browser) do(method, path, token string, body any) (*http.Response, []byte) {
	b.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(b.t, json.NewEncoder(&buf).Encode(body))
	}
	req, err := http.NewRequest(method, b.srv.URL+path, &buf)
	require.NoError(b.t, err)
	if token != "" {
		req.Header.Set(v1.LeaseHeader, token)
	}
	resp, err := b.client.Do(req)
	require.NoError(b.t, err)
	defer resp.Body.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(resp.Body)
	require.NoError(b.t, err)
	return resp, out.Bytes()
}

// enableRemote starts the web installer on a free port and returns its
// state as the console sees it.
func enableRemote(t *testing.T, env *testEnv) v1.Remote {
	t.Helper()
	env.srv.deps.Addresses = func() ([]net.IP, error) { return []net.IP{net.ParseIP("192.168.1.10")}, nil }
	env.srv.deps.WebPort = 0
	t.Cleanup(env.srv.DisableRemote)
	resp, body := env.do(t, http.MethodPost, "/v1/remote", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var status v1.Remote
	require.NoError(t, json.Unmarshal(body, &status))
	return status
}

func TestRemoteNoAddress(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	env.srv.deps.Addresses = func() ([]net.IP, error) { return nil, nil }
	resp, body := env.do(t, http.MethodPost, "/v1/remote", "", nil)
	assert.Equal(t, http.StatusConflict, resp.StatusCode)
	assert.Contains(t, string(body), "no network address")
}

func TestRemoteSignIn(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	status := enableRemote(t, env)
	require.True(t, status.Enabled)
	assert.Regexp(t, `^[A-Z2-9]{4}-[A-Z2-9]{4}$`, status.Code)
	assert.Len(t, status.Fingerprint, 32*3-1, "a SHA-256 fingerprint in pairs")
	assert.Equal(t, []string{"https://192.168.1.10:0"}, status.URLs)
	consoleToken := env.lease(t, "harvester-installer ui")

	b := newBrowser(t, env)
	resp, _ := b.do(http.MethodGet, "/v1/system", "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "the API needs a sign-in")
	resp, _ = b.do(http.MethodPost, "/web/login", "", v1.SignInRequest{Code: "WRONG-CODE"})
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	// The code works in any case and without the dash.
	code := status.Code[:4] + status.Code[5:]
	resp, body := b.do(http.MethodPost, "/web/login", "", v1.SignInRequest{Code: " " + string(bytes.ToLower([]byte(code)))})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var lease v1.Lease
	require.NoError(t, json.Unmarshal(body, &lease))
	assert.Equal(t, "browser at 127.0.0.1", lease.Holder)
	cookie := resp.Cookies()[0]
	assert.True(t, cookie.HttpOnly)
	assert.True(t, cookie.Secure)
	assert.Equal(t, http.SameSiteStrictMode, cookie.SameSite)

	resp, _ = b.do(http.MethodGet, "/v1/system", "", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, "a signed-in browser uses the API")
	resp, _ = b.do(http.MethodGet, "/v1/remote", "", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "browsers never see the code")

	// Signing in moved control to the browser.
	resp, _ = env.do(t, http.MethodPost, "/v1/session/lease", consoleToken, v1.LeaseRequest{Holder: "harvester-installer ui", Token: consoleToken})
	assert.Equal(t, http.StatusConflict, resp.StatusCode, "the console lost the lease")
	resp, _ = b.do(http.MethodPost, "/v1/wizard/steps/mode", lease.Token, v1.WizardSubmit{Values: map[string]string{"mode": "create"}})
	assert.Equal(t, http.StatusOK, resp.StatusCode, "the browser changes the session")

	// The console takes control back.
	consoleToken = takeLease(t, env, "harvester-installer ui")
	resp, _ = b.do(http.MethodPost, "/v1/wizard/steps/mode", lease.Token, v1.WizardSubmit{Values: map[string]string{"mode": "create"}})
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "the browser lost control")
	assert.NotEmpty(t, consoleToken)

	events := env.readEvents(t, "/v1/session/events", "", func(e v1.Event) bool {
		return e.Lease != nil && e.Lease.Holder == "harvester-installer ui" && e.ID > 2
	})
	for _, e := range events {
		assert.Empty(t, e.Lease.Token, "lease events never carry the token")
	}

	resp, _ = env.do(t, http.MethodGet, "/v1/remote", "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	resp, _ = env.do(t, http.MethodDelete, "/v1/remote", "", nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	resp, _ = b.do(http.MethodGet, "/v1/system", "", nil)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "stopping signs every browser out")
}

func takeLease(t *testing.T, env *testEnv, holder string) string {
	t.Helper()
	resp, body := env.do(t, http.MethodPost, "/v1/session/lease", "", v1.LeaseRequest{Holder: holder, Takeover: true})
	require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
	var lease v1.Lease
	require.NoError(t, json.Unmarshal(body, &lease))
	return lease.Token
}

func TestRemoteRateLimit(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	first := enableRemote(t, env)
	b := newBrowser(t, env)
	for i := 0; i < maxTriesPerMinute; i++ {
		resp, _ := b.do(http.MethodPost, "/web/login", "", v1.SignInRequest{Code: "XXXXXXXX"})
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	}
	resp, _ := b.do(http.MethodPost, "/web/login", "", v1.SignInRequest{Code: first.Code})
	assert.Equal(t, http.StatusTooManyRequests, resp.StatusCode, "even the right code waits after too many tries")

	env.clock.Add(time.Minute)
	for i := 0; i < maxFailures-maxTriesPerMinute; i++ {
		b.do(http.MethodPost, "/web/login", "", v1.SignInRequest{Code: "XXXXXXXX"})
	}
	_, body := env.do(t, http.MethodGet, "/v1/remote", "", nil)
	var status v1.Remote
	require.NoError(t, json.Unmarshal(body, &status))
	assert.NotEqual(t, first.Code, status.Code, "too many wrong codes replace the code")
}

func TestWebFiles(t *testing.T) {
	env := newTestEnv(t, session.ModeInstall, &session.State{})
	b := newBrowser(t, env)
	resp, body := b.do(http.MethodGet, "/", "", nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	assert.Contains(t, string(body), "not included in this build")

	env.srv.deps.WebAssets = fstest.MapFS{
		"index.html":    {Data: []byte("<html>installer</html>")},
		"assets/app.js": {Data: []byte("app")},
	}
	b = newBrowser(t, env)
	resp, body = b.do(http.MethodGet, "/", "", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "installer")
	assert.Equal(t, "DENY", resp.Header.Get("X-Frame-Options"))
	assert.Contains(t, resp.Header.Get("Content-Security-Policy"), "default-src 'self'")
	_, body = b.do(http.MethodGet, "/assets/app.js", "", nil)
	assert.Equal(t, "app", string(body))
	_, body = b.do(http.MethodGet, "/network", "", nil)
	assert.Contains(t, string(body), "installer", "other paths get the index page")
}
