// Package tui is the text user interface of the Harvester installer: the
// install wizard and the console dashboard of an installed node. It is a
// client of the installer API (pkg/installer/api/v1) and changes the
// system only through it.
package tui

import (
	"context"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/harvester/harvester/pkg/installer/apiclient"
)

// Run shows the user interface for the server on the socket until the user
// leaves it. It returns true when the user unlocked the console to get a
// shell.
func Run(ctx context.Context, socket string) (bool, error) {
	if _, err := os.Stat(socket); err != nil {
		return false, fmt.Errorf("%w: %v", errNoServer, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	client := apiclient.NewUnix(socket)
	final, err := tea.NewProgram(NewModel(ctx, client), tea.WithContext(ctx)).Run()
	// The Linux console has no alternate screen: clear the last frame.
	fmt.Print(clearScreen)
	// Give the lease up, so the next client does not wait for it to expire.
	if client.LeaseToken() != "" {
		releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		_ = client.ReleaseLease(releaseCtx)
		cancel()
	}
	if err != nil {
		return false, err
	}
	m, _ := final.(Model)
	return m.Shell, nil
}
