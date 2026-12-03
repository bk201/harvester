// Package apiclient is a client for the installer API (pkg/installer/api/v1).
package apiclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
)

// APIError is an error response of the server.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s (HTTP %d)", e.Message, e.StatusCode)
}

// Client calls the installer API. It keeps the lease token after
// AcquireLease and sends it with every request.
type Client struct {
	base string
	http *http.Client

	mu    sync.Mutex
	token string
}

// New returns a client for the server at baseURL, for example
// "http://127.0.0.1:8080".
func New(baseURL string, httpClient *http.Client) *Client {
	return &Client{base: strings.TrimSuffix(baseURL, "/"), http: httpClient}
}

// NewUnix returns a client for a server on a Unix socket.
func NewUnix(socket string) *Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}
	return New("http://installer", &http.Client{Transport: transport})
}

// LeaseToken returns the lease token, or "" without a lease.
func (c *Client) LeaseToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		reader = bytes.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	if reader != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token := c.LeaseToken(); token != "" {
		req.Header.Set(v1.LeaseHeader, token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 300 {
		return responseError(resp)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func responseError(resp *http.Response) error {
	var apiErr v1.Error
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if json.Unmarshal(data, &apiErr) != nil || apiErr.Error == "" {
		apiErr.Error = strings.TrimSpace(string(data))
	}
	return &APIError{StatusCode: resp.StatusCode, Message: apiErr.Error}
}

// System returns what the installer is doing.
func (c *Client) System(ctx context.Context) (*v1.System, error) {
	var out v1.System
	return &out, c.do(ctx, http.MethodGet, "/v1/system", nil, &out)
}

// AcquireLease takes the session lease, or renews the client's lease.
func (c *Client) AcquireLease(ctx context.Context, holder string) (*v1.Lease, error) {
	var out v1.Lease
	if err := c.do(ctx, http.MethodPost, "/v1/session/lease", v1.LeaseRequest{Holder: holder, Token: c.LeaseToken()}, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.token = out.Token
	c.mu.Unlock()
	return &out, nil
}

// ReleaseLease gives the lease up.
func (c *Client) ReleaseLease(ctx context.Context) error {
	err := c.do(ctx, http.MethodDelete, "/v1/session/lease", nil, nil)
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
	return err
}

// AckPreflight accepts or rejects the preflight warnings.
func (c *Client) AckPreflight(ctx context.Context, ack bool) error {
	return c.do(ctx, http.MethodPost, "/v1/preflight/ack", v1.PreflightAck{Ack: ack}, nil)
}

// Config returns the draft config with the secrets masked.
func (c *Client) Config(ctx context.Context) (*config.HarvesterConfig, error) {
	out := config.NewHarvesterConfig()
	return out, c.do(ctx, http.MethodGet, "/v1/config", nil, out)
}

// PatchConfig applies a JSON merge patch to the draft config.
func (c *Client) PatchConfig(ctx context.Context, patch []byte) (*config.HarvesterConfig, error) {
	out := config.NewHarvesterConfig()
	return out, c.do(ctx, http.MethodPatch, "/v1/config", patch, out)
}

// Validate validates the draft config.
func (c *Client) Validate(ctx context.Context) (*v1.ValidationResult, error) {
	var out v1.ValidationResult
	return &out, c.do(ctx, http.MethodPost, "/v1/config/validate", nil, &out)
}

// Disks lists the disks.
func (c *Client) Disks(ctx context.Context) ([]v1.Disk, error) {
	var out []v1.Disk
	return out, c.do(ctx, http.MethodGet, "/v1/disks", nil, &out)
}

// NICs lists the network interfaces.
func (c *Client) NICs(ctx context.Context) ([]v1.NIC, error) {
	var out []v1.NIC
	return out, c.do(ctx, http.MethodGet, "/v1/nics", nil, &out)
}

// StartOperation starts an operation of the kind (v1.Operation*) with the
// request body.
func (c *Client) StartOperation(ctx context.Context, kind string, body any) (*v1.Operation, error) {
	if body == nil {
		body = struct{}{}
	}
	var out v1.Operation
	return &out, c.do(ctx, http.MethodPost, "/v1/operations/"+kind, body, &out)
}

// Operation returns an operation.
func (c *Client) Operation(ctx context.Context, id string) (*v1.Operation, error) {
	var out v1.Operation
	return &out, c.do(ctx, http.MethodGet, "/v1/operations/"+id, nil, &out)
}

// StartInstall starts the install.
func (c *Client) StartInstall(ctx context.Context) (*v1.InstallStatus, error) {
	var out v1.InstallStatus
	return &out, c.do(ctx, http.MethodPost, "/v1/install", nil, &out)
}

// Install returns the install status.
func (c *Client) Install(ctx context.Context) (*v1.InstallStatus, error) {
	var out v1.InstallStatus
	return &out, c.do(ctx, http.MethodGet, "/v1/install", nil, &out)
}

// CancelReboot stops the reboot after a successful install.
func (c *Client) CancelReboot(ctx context.Context) (*v1.InstallStatus, error) {
	var out v1.InstallStatus
	return &out, c.do(ctx, http.MethodPost, "/v1/install/cancel-reboot", nil, &out)
}

// Reboot reboots the system.
func (c *Client) Reboot(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/system/reboot", nil, nil)
}

// Dashboard returns the dashboard of an installed node.
func (c *Client) Dashboard(ctx context.Context) (*v1.Dashboard, error) {
	var out v1.Dashboard
	return &out, c.do(ctx, http.MethodGet, "/v1/dashboard", nil, &out)
}

// Unlock checks the admin password.
func (c *Client) Unlock(ctx context.Context, password string) (bool, error) {
	var out v1.UnlockResponse
	err := c.do(ctx, http.MethodPost, "/v1/console/unlock", v1.UnlockRequest{Password: password}, &out)
	return out.OK, err
}

// Wizard returns the steps of the install wizard for the current choices.
func (c *Client) Wizard(ctx context.Context) (*v1.Wizard, error) {
	var out v1.Wizard
	return &out, c.do(ctx, http.MethodGet, "/v1/wizard", nil, &out)
}

// Step returns a wizard step with its current values.
func (c *Client) Step(ctx context.Context, id string) (*v1.WizardStep, error) {
	var out v1.WizardStep
	return &out, c.do(ctx, http.MethodGet, "/v1/wizard/steps/"+id, nil, &out)
}

// SubmitStep submits the values of a wizard step, or previews them.
func (c *Client) SubmitStep(ctx context.Context, id string, values map[string]string, preview bool) (*v1.WizardResult, error) {
	var out v1.WizardResult
	return &out, c.do(ctx, http.MethodPost, "/v1/wizard/steps/"+id, v1.WizardSubmit{Values: values, Preview: preview}, &out)
}

// Event streams.
const (
	InstallEvents   = "/v1/install/events"
	DashboardEvents = "/v1/dashboard/events"
)

// OperationEvents returns the event stream of an operation.
func OperationEvents(id string) string {
	return "/v1/operations/" + id + "/events"
}

// reconnectDelay is the wait before reconnecting a stream that ended.
var reconnectDelay = time.Second

// Watch calls fn with the events of the stream at path that come after
// the event ID, until fn returns true or ctx is done. When the stream ends
// it reconnects and continues after the last event it got.
func (c *Client) Watch(ctx context.Context, path string, after int64, fn func(v1.Event) bool) error {
	for {
		done, last, err := c.watchOnce(ctx, path, after, fn)
		if done {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) {
			return err
		}
		after = last
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(reconnectDelay):
		}
	}
}

func (c *Client) watchOnce(ctx context.Context, path string, after int64, fn func(v1.Event) bool) (bool, int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return false, after, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if after > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(after, 10))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return false, after, err
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 300 {
		return false, after, responseError(resp)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data: ")
		if !ok {
			continue
		}
		var e v1.Event
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			return false, after, fmt.Errorf("invalid event: %w", err)
		}
		after = e.ID
		if fn(e) {
			return true, after, nil
		}
	}
	return false, after, scanner.Err()
}

// TakeLease takes the lease from the client that holds it, for example to
// take control back from a browser.
func (c *Client) TakeLease(ctx context.Context, holder string) (*v1.Lease, error) {
	var out v1.Lease
	if err := c.do(ctx, http.MethodPost, "/v1/session/lease", v1.LeaseRequest{Holder: holder, Takeover: true}, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.token = out.Token
	c.mu.Unlock()
	return &out, nil
}

// Remote returns the state of the web installer.
func (c *Client) Remote(ctx context.Context) (*v1.Remote, error) {
	var out v1.Remote
	return &out, c.do(ctx, http.MethodGet, "/v1/remote", nil, &out)
}

// EnableRemote starts the web installer.
func (c *Client) EnableRemote(ctx context.Context) (*v1.Remote, error) {
	var out v1.Remote
	return &out, c.do(ctx, http.MethodPost, "/v1/remote", nil, &out)
}

// DisableRemote stops the web installer.
func (c *Client) DisableRemote(ctx context.Context) error {
	return c.do(ctx, http.MethodDelete, "/v1/remote", nil, nil)
}
