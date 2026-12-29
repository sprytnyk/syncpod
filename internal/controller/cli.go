package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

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
	version string
}

func New(syncer Syncer, version string) *Controller {
	return &Controller{syncer: syncer, version: version}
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
	case "settings":
		if len(args) == 0 || args[len(args)-1] == "" {
			return errors.New("expected an iPod mountpoint")
		}
		o.ipod = args[len(args)-1]
		if o.dryRun && len(args) == 1 {
			return errors.New("specify a setting to preview with --dry-run")
		}
		return o.parseSettings(args[:len(args)-1])
	case "voiceover", "clear", "eject":
		if o.cmd.name == "voiceover" && !o.rebuild {
			return errors.New("expected --rebuild. Use 'syncpod settings' to turn VoiceOver on or off")
		}
		if len(args) != 1 || args[0] == "" {
			return errors.New("expected an iPod mountpoint")
		}
		o.ipod = args[0]
	default:
		if len(args) != 2 || args[0] == "" || args[1] == "" {
			return errors.New("expected a source directory and an iPod mountpoint")
		}
		o.source, o.ipod = args[0], args[1]
	}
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
	}

	switch o.cmd.name {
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
		report.syncing = !o.dryRun
		req := service.Request{Source: o.source, Mount: o.ipod, DryRun: o.dryRun, Verify: o.verify}
		err = c.syncer.Sync(ctx, req, report)
	}
	if err == nil {
		return 0
	}
	report.finishInline()
	if !errors.Is(err, service.ErrTracksFailed) {
		printError(stderr, err)
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}
