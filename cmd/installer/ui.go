package main

import (
	"context"

	"github.com/urfave/cli/v3"

	"github.com/harvester/harvester/pkg/installer/server"
	"github.com/harvester/harvester/pkg/installer/tui"
)

func uiCommand() *cli.Command {
	return &cli.Command{
		Name:  "ui",
		Usage: "Show the installer or the dashboard, as a client of `harvester-installer serve`",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "socket",
				Value: server.DefaultSocket,
				Usage: "Unix socket of the server",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			// The shell after an unlock is started by start-installer.sh.
			_, err := tui.Run(ctx, cmd.String("socket"))
			return err
		},
	}
}
