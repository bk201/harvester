package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/sirupsen/logrus"
	"github.com/urfave/cli/v3"

	installerweb "github.com/harvester/harvester/installer-web"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/engine"
	"github.com/harvester/harvester/pkg/installer/server"
	"github.com/harvester/harvester/pkg/installer/session"
)

func serveCommand() *cli.Command {
	return &cli.Command{
		Name:  "serve",
		Usage: "Serve the installer API on a Unix socket",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "socket",
				Value: server.DefaultSocket,
				Usage: "Unix socket to listen on",
			},
			&cli.StringFlag{
				Name:  "log-file",
				Value: engine.LogFilePath,
				Usage: "Log file",
			},
			&cli.IntFlag{
				Name:  "web-port",
				Value: 443,
				Usage: "Port of the web installer, which the console starts",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return serve(ctx, cmd.String("socket"), cmd.String("log-file"), int(cmd.Int("web-port")))
		},
	}
}

// serve decides the mode as the console does, starts an automatic install
// if the boot config asks for one, and serves the API until it is stopped.
func serve(ctx context.Context, socket, logFile string, webPort int) error {
	if err := initServerLogs(logFile); err != nil {
		return err
	}

	dashboard := os.Getenv("HARVESTER_DASHBOARD") == "true"
	state := &session.State{}
	cfg, mode, err := session.Start(config.NewHarvesterConfig(), dashboard, state)
	if err != nil {
		return err
	}

	startInstall := false
	if mode == session.ModeInstall {
		// The server runs the automatic install whatever the console.
		startInstall, err = session.ApplyBootConfig(cfg, state, func() bool { return true })
		if err != nil {
			logrus.Errorf("error merging config file: %v", err)
		}
	}

	deps := server.DefaultDeps()
	deps.WebPort = webPort
	deps.WebAssets = installerweb.Files()
	srv := server.New(cfg, mode, state, deps)
	l, err := server.ListenUnix(socket)
	if err != nil {
		return err
	}
	logrus.Infof("serving the installer API on %s (mode %s)", socket, mode)

	ctx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if startInstall {
		if err := srv.StartInstall(true); err != nil {
			logrus.Errorf("failed to start the automatic install: %v", err)
		}
	}
	return srv.Run(ctx, l)
}

func initServerLogs(logFile string) error {
	if os.Getenv("DEBUG") == "true" {
		logrus.SetLevel(logrus.DebugLevel)
	}
	f, err := os.OpenFile(logFile, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o600) //nolint:gosec
	if err != nil {
		return err
	}
	logrus.SetOutput(f)
	return nil
}
