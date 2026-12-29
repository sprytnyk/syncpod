package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"syncpod/internal/service"
)

type Syncer interface {
	Settings(context.Context, string, service.SettingsChange, bool, service.SettingsReporter) error
	RebuildVoiceOver(context.Context, string, bool, service.VoiceOverReporter) error
	Sync(context.Context, service.Request, service.Reporter) error
	ClearMusic(context.Context, string, bool, service.ClearReporter) error
	Eject(context.Context, string, bool, service.EjectReporter) error
}

type Controller struct {
	syncer  Syncer
	list    func() ([]service.Device, error)
	version string
}

func New(syncer Syncer, list func() ([]service.Device, error), version string) *Controller {
	return &Controller{syncer: syncer, list: list, version: version}
}

type options struct {
	cmd                     command
	source, ipod            string
	changes                 service.SettingsChange
	rebuild                 bool
	dryRun, verbose, verify bool
	help, version           bool
}

func parseOptions(args []string) (options, error) {
	var o options
	if len(args) > 0 {
		for _, cmd := range commands {
			if args[0] == cmd.name {
				o.cmd = cmd
				args = args[1:]
				break
			}
		}
	}
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		arg := args[0]
		args = args[1:]
		if arg == "--" {
			break
		}
		if o.cmd.name == "list" && arg != "-h" && arg != "--help" {
			return o, fmt.Errorf("unknown option %q", arg)
		}
		switch arg {
		case "-n", "--dry-run":
			o.dryRun = true
		case "--verbose":
			o.verbose = true
		case "--rebuild":
			if o.cmd.name != "voiceover" || o.rebuild {
				return o, errors.New("use --rebuild once with 'syncpod voiceover'")
			}
			o.rebuild = true
		case "--verify":
			if o.cmd.name != "" {
				return o, errors.New("--verify only applies when syncing music")
			}
			o.verify = true
		case "-h", "--help":
			o.help = true
		case "-v", "--version":
			if o.cmd.name != "" {
				return o, errors.New("use 'syncpod --version' to print the version")
			}
			o.version = true
		default:
			return o, fmt.Errorf("unknown option %q", arg)
		}
	}
	if o.help || o.version {
		return o, nil
	}
	err := o.parseArguments(args)
	return o, err
}

func (o *options) parseArguments(args []string) error {
	switch o.cmd.name {
	case "":
		if len(args) == 0 || args[0] == "" {
			return errors.New("expected a source directory")
		}
		o.source, args = args[0], args[1:]
	case "list":
		if len(args) != 0 {
			return errors.New("list takes no arguments")
		}
		return nil
	case "voiceover":
		if !o.rebuild {
			return errors.New("expected --rebuild. Use 'syncpod settings' to turn VoiceOver on or off")
		}
	case "settings":
		return o.parseSettings(args)
	}
	return o.parseTarget(args)
}

func (o *options) parseTarget(args []string) error {
	if len(args) == 0 {
		return nil
	}
	if len(args) != 1 || args[0] == "" {
		return errors.New("expected one iPod name or mountpoint")
	}
	o.ipod = args[0]
	return nil
}

func (c *Controller) Run(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) int {
	o, err := parseOptions(args)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, usage(colorFor(stderr), o.cmd))
		printError(stderr, err)
		return 2
	case o.help:
		help(out, o.cmd)
		return 0
	case o.version:
		fmt.Fprintln(out, "syncpod", c.version)
		return 0
	}
	report := &reporter{
		in: in, out: out, stderr: stderr, verbose: o.verbose, dryRun: o.dryRun,
		color: colorFor(out), inline: !o.verbose && terminal(out),
		showCheck: !o.dryRun && (o.cmd.name == "" || o.cmd.name == "clear"),
	}

	started := time.Now()
	switch o.cmd.name {
	case "list":
		var devices []service.Device
		devices, err = c.list()
		if err == nil {
			err = writeDevices(out, devices)
		}
	case "voiceover":
		err = c.syncer.RebuildVoiceOver(ctx, o.ipod, o.dryRun, report)
	case "settings":
		err = c.syncer.Settings(ctx, o.ipod, o.changes, o.dryRun, report)
	case "clear":
		err = c.syncer.ClearMusic(ctx, o.ipod, o.dryRun, report)
	case "eject":
		err = c.syncer.Eject(ctx, o.ipod, o.dryRun, report)
		if err == nil && !o.dryRun {
			fmt.Fprintln(out, report.color.paint("1;32", "iPod ejected."))
		}
	default:
		req := service.Request{Source: o.source, Target: o.ipod, DryRun: o.dryRun, Verify: o.verify}
		err = c.syncer.Sync(ctx, req, report)
	}
	timed := o.cmd.name == "" || o.cmd.name == "clear" || o.cmd.name == "voiceover"
	if timed && (err == nil || errors.Is(err, service.ErrTracksFailed)) {
		report.finishInline()
		elapsed := time.Since(started) - report.confirmationTime
		fmt.Fprintln(out, "Total time:", max(time.Millisecond, elapsed.Round(time.Millisecond)))
	}
	if err == nil {
		return 0
	}
	report.finishInline()
	if !errors.Is(err, service.ErrTracksFailed) {
		printError(stderr, err)
		var ambiguous *service.AmbiguousDevice
		if errors.As(err, &ambiguous) {
			writeDevices(stderr, ambiguous.Matches)
		}
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func writeDevices(out io.Writer, devices []service.Device) error {
	if len(devices) == 0 {
		_, err := fmt.Fprintln(out, "No mounted iPods found.")
		return err
	}
	for _, d := range devices {
		name := clean(d.Name)
		if name == "" {
			name = "(name unavailable)"
		}
		if _, err := fmt.Fprintf(out, "%s\t%s\n", name, clean(d.Mount)); err != nil {
			return err
		}
	}
	return nil
}
