package apiclient

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/host"
	"github.com/harvester/harvester/pkg/installer/server"
	"github.com/harvester/harvester/pkg/installer/session"
)

// startServer runs a server with fake host operations on a Unix socket.
func startServer(t *testing.T, run func(engine.Output, *config.HarvesterConfig, engine.RunOptions) error) *Client {
	t.Helper()
	deps := server.Deps{
		ListDisks: func() ([]host.Disk, []host.Disk, error) {
			return []host.Disk{{Path: "/dev/vda", Text: "vda 500G"}}, nil, nil
		},
		ListNICs: func() ([]v1.NIC, error) { return nil, nil },
		Run:      run,
		Validate: func(*config.HarvesterConfig, func() ([]string, error), bool) error { return nil },
		CheckNTP: func([]string) error { return errors.New("unreachable") },
		Console:  func() string { return "ttyS0" },
		Now:      time.Now,
	}
	cfg := config.NewHarvesterConfig()
	cfg.Token = "the-token"
	srv := server.New(cfg, session.ModeInstall, &session.State{}, deps)

	socket := filepath.Join(t.TempDir(), "api.sock")
	l, err := server.ListenUnix(socket)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		require.NoError(t, <-done)
	})
	return NewUnix(socket)
}

func TestClient(t *testing.T) {
	c := startServer(t, func(out engine.Output, _ *config.HarvesterConfig, opts engine.RunOptions) error {
		out.Println("installing")
		return opts.OnInstalled(func() {})
	})
	ctx := context.Background()

	sys, err := c.System(ctx)
	require.NoError(t, err)
	assert.Equal(t, "ttyS0", sys.Console)

	_, err = c.PatchConfig(ctx, []byte(`{"os":{"hostname":"node1"}}`))
	var apiErr *APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusForbidden, apiErr.StatusCode)

	_, err = c.AcquireLease(ctx, "test")
	require.NoError(t, err)
	_, err = c.AcquireLease(ctx, "test")
	require.NoError(t, err, "the holder renews its lease")
	cfg, err := c.PatchConfig(ctx, []byte(`{"os":{"hostname":"node1"}}`))
	require.NoError(t, err)
	assert.Equal(t, "node1", cfg.OS.Hostname)
	assert.Equal(t, config.SanitizeMask, cfg.Token)

	disks, err := c.Disks(ctx)
	require.NoError(t, err)
	assert.Equal(t, "/dev/vda", disks[0].Path)

	op, err := c.StartOperation(ctx, v1.OperationCheckNTP, v1.CheckNTPRequest{Servers: []string{"ntp"}})
	require.NoError(t, err)
	var finished v1.Operation
	require.NoError(t, c.Watch(ctx, OperationEvents(op.ID), 0, func(e v1.Event) bool {
		finished = *e.Operation
		return e.Operation.Phase != v1.OperationRunning
	}))
	assert.Equal(t, "unreachable", finished.Error)

	_, err = c.StartInstall(ctx)
	require.NoError(t, err)
	var lines []string
	var status v1.InstallStatus
	require.NoError(t, c.Watch(ctx, InstallEvents, 0, func(e v1.Event) bool {
		if e.Type == v1.EventLog {
			lines = append(lines, e.Line)
		}
		if e.Install != nil {
			status = *e.Install
		}
		return e.Install != nil && e.Install.Phase != v1.InstallRunning
	}))
	assert.Equal(t, []string{"installing"}, lines)
	assert.Equal(t, v1.InstallSucceeded, status.Phase)

	require.NoError(t, c.ReleaseLease(ctx))
	assert.Empty(t, c.LeaseToken())
}

func TestWatchStopsWithContext(t *testing.T) {
	c := startServer(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := c.Watch(ctx, InstallEvents, 0, func(v1.Event) bool { return false })
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}
