package main

import (
	"context"
	"errors"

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
			// start-installer.sh opens a shell when this exits with 0, so
			// only an unlock (or a cancelled reboot) may end without an
			// error.
			shell, err := tui.Run(ctx, cmd.String("socket"))
			if err != nil {
				return err
			}
			if !shell {
				return errors.New("the installer UI ended without an unlock")
			}
			return nil
		},
	}
}
