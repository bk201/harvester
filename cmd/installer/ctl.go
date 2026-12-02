package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/urfave/cli/v3"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
	"github.com/harvester/harvester/pkg/installer/apiclient"
	"github.com/harvester/harvester/pkg/installer/config"
	"github.com/harvester/harvester/pkg/installer/server"
)

const ctlLeaseHolder = "harvester-installer ctl"

// ctlCommand is a small client of the installer API, to drive the server
// without a user interface.
func ctlCommand() *cli.Command {
	client := func(cmd *cli.Command) *apiclient.Client {
		return apiclient.NewUnix(cmd.String("socket"))
	}
	show := func(ctx context.Context, get func(context.Context) (any, error)) error {
		v, err := get(ctx)
		if err != nil {
			return err
		}
		return printJSON(v)
	}
	return &cli.Command{
		Name:  "ctl",
		Usage: "Drive the installer API server without a user interface",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "socket",
				Value: server.DefaultSocket,
				Usage: "Unix socket of the server",
			},
		},
		Commands: []*cli.Command{
			{
				Name:  "status",
				Usage: "Show the system and install status",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					c := client(cmd)
					sys, err := c.System(ctx)
					if err != nil {
						return err
					}
					install, err := c.Install(ctx)
					if err != nil {
						return err
					}
					return printJSON(map[string]any{"system": sys, "install": install})
				},
			},
			{
				Name:  "config",
				Usage: "Show the draft config, with secrets masked",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return show(ctx, func(ctx context.Context) (any, error) { return client(cmd).Config(ctx) })
				},
			},
			{
				Name:      "load-config",
				Usage:     "Merge a Harvester config file (the format of install.config_url) into the draft config",
				ArgsUsage: "FILE|-",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					data, err := readArg(cmd)
					if err != nil {
						return err
					}
					cfg, err := config.LoadHarvesterConfig(data)
					if err != nil {
						return err
					}
					patch, err := json.Marshal(cfg)
					if err != nil {
						return err
					}
					return withLease(ctx, client(cmd), func(c *apiclient.Client) error {
						return show(ctx, func(ctx context.Context) (any, error) { return c.PatchConfig(ctx, patch) })
					})
				},
			},
			{
				Name:      "patch-config",
				Usage:     "Apply a JSON merge patch to the draft config",
				ArgsUsage: "FILE|-",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					patch, err := readArg(cmd)
					if err != nil {
						return err
					}
					return withLease(ctx, client(cmd), func(c *apiclient.Client) error {
						return show(ctx, func(ctx context.Context) (any, error) { return c.PatchConfig(ctx, patch) })
					})
				},
			},
			{
				Name:  "validate",
				Usage: "Validate the draft config",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return show(ctx, func(ctx context.Context) (any, error) { return client(cmd).Validate(ctx) })
				},
			},
			{
				Name:  "disks",
				Usage: "List the disks",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return show(ctx, func(ctx context.Context) (any, error) { return client(cmd).Disks(ctx) })
				},
			},
			{
				Name:  "nics",
				Usage: "List the network interfaces",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return show(ctx, func(ctx context.Context) (any, error) { return client(cmd).NICs(ctx) })
				},
			},
			{
				Name:  "apply-network",
				Usage: "Apply the management network of the draft config to the live system",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return runOperation(ctx, client(cmd), v1.OperationApplyNetwork, nil)
				},
			},
			{
				Name:      "check-ntp",
				Usage:     "Check that NTP servers answer",
				ArgsUsage: "SERVER...",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return runOperation(ctx, client(cmd), v1.OperationCheckNTP, v1.CheckNTPRequest{Servers: cmd.Args().Slice()})
				},
			},
			{
				Name:  "vip-dhcp",
				Usage: "Get a VIP through DHCP on the management interface",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "hw-addr", Usage: "MAC address to request the VIP for"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return runOperation(ctx, client(cmd), v1.OperationVIPDHCP, v1.VIPDHCPRequest{HwAddr: cmd.String("hw-addr")})
				},
			},
			{
				Name:  "install",
				Usage: "Start the install and follow its log",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "no-follow", Usage: "Return after starting the install"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					c := client(cmd)
					err := withLease(ctx, c, func(c *apiclient.Client) error {
						_, err := c.StartInstall(ctx)
						return err
					})
					if err != nil || cmd.Bool("no-follow") {
						return err
					}
					return followInstall(ctx, c)
				},
			},
			{
				Name:  "events",
				Usage: "Follow the install log until the install ends",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return followInstall(ctx, client(cmd))
				},
			},
			{
				Name:  "cancel-reboot",
				Usage: "Stop the reboot after a successful install",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return withLease(ctx, client(cmd), func(c *apiclient.Client) error {
						return show(ctx, func(ctx context.Context) (any, error) { return c.CancelReboot(ctx) })
					})
				},
			},
			{
				Name:  "dashboard",
				Usage: "Show the dashboard of an installed node",
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return show(ctx, func(ctx context.Context) (any, error) { return client(cmd).Dashboard(ctx) })
				},
			},
		},
	}
}

// withLease runs fn with the session lease and releases it afterwards.
func withLease(ctx context.Context, c *apiclient.Client, fn func(*apiclient.Client) error) error {
	if _, err := c.AcquireLease(ctx, ctlLeaseHolder); err != nil {
		return err
	}
	defer c.ReleaseLease(context.WithoutCancel(ctx)) //nolint:errcheck
	return fn(c)
}

// runOperation starts an operation with the lease, waits for it to end,
// prints it, and fails if it failed.
func runOperation(ctx context.Context, c *apiclient.Client, kind string, body any) error {
	var op *v1.Operation
	err := withLease(ctx, c, func(c *apiclient.Client) error {
		var err error
		op, err = c.StartOperation(ctx, kind, body)
		return err
	})
	if err != nil {
		return err
	}
	var done v1.Operation
	if err := c.Watch(ctx, apiclient.OperationEvents(op.ID), 0, func(e v1.Event) bool {
		done = *e.Operation
		return done.Phase != v1.OperationRunning
	}); err != nil {
		return err
	}
	if err := printJSON(done); err != nil {
		return err
	}
	if done.Phase == v1.OperationFailed {
		return fmt.Errorf("%s failed: %s", kind, done.Error)
	}
	return nil
}

// followInstall prints the install log until the install ends, and fails
// if it failed.
func followInstall(ctx context.Context, c *apiclient.Client) error {
	var status v1.InstallStatus
	err := c.Watch(ctx, apiclient.InstallEvents, 0, func(e v1.Event) bool {
		switch e.Type {
		case v1.EventLog:
			fmt.Println(e.Line)
		case v1.EventInstall:
			status = *e.Install
			if status.RebootPending {
				fmt.Fprintln(os.Stderr, "== installed, the system reboots (harvester-installer ctl cancel-reboot stops it)")
			}
		}
		return e.Type == v1.EventInstall && (status.Phase == v1.InstallSucceeded || status.Phase == v1.InstallFailed)
	})
	if err != nil {
		return err
	}
	if status.Phase == v1.InstallFailed {
		return fmt.Errorf("install failed: %s", status.Error)
	}
	fmt.Fprintln(os.Stderr, "== install succeeded")
	return nil
}

func readArg(cmd *cli.Command) ([]byte, error) {
	name := cmd.Args().First()
	switch name {
	case "":
		return nil, errors.New("a file name or - is required")
	case "-":
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(name)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
