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
	Sync(context.Context, service.Request, service.Reporter) error
}

type Controller struct {
	syncer  Syncer
	version string
}

func New(syncer Syncer, version string) *Controller {
	return &Controller{syncer: syncer, version: version}
}

type options struct {
	source, ipod            string
	dryRun, verbose, verify bool
	help, version           bool
}

func parseOptions(args []string) (options, error) {
	var o options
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
		case "--verify":
			o.verify = true
		case "-h", "--help":
			o.help = true
		case "-v", "--version":
			o.version = true
		default:
			return o, fmt.Errorf("unknown option %q", arg)
		}
	}
	if o.help || o.version {
		return o, nil
	}
	if len(args) != 2 || args[0] == "" || args[1] == "" {
		return o, errors.New("expected a source directory and an iPod mountpoint")
	}
	o.source, o.ipod = args[0], args[1]
	return o, nil
}

func (c *Controller) Run(ctx context.Context, args []string, out, stderr io.Writer) int {
	o, err := parseOptions(args)
	switch {
	case err != nil:
		fmt.Fprintln(stderr, usage(colorFor(stderr)))
		fmt.Fprintln(stderr, "syncpod:", err)
		return 2
	case o.help:
		help(out)
		return 0
	case o.version:
		fmt.Fprintln(out, "syncpod", c.version)
		return 0
	}
	req := service.Request{Source: o.source, Mount: o.ipod, DryRun: o.dryRun, Verify: o.verify}
	err = c.syncer.Sync(ctx, req, &reporter{
		out: out, stderr: stderr, verbose: o.verbose, dryRun: o.dryRun,
		color: colorFor(out), inline: !o.verbose && terminal(out),
	})
	if err == nil {
		return 0
	}
	if !errors.Is(err, service.ErrTracksFailed) {
		fmt.Fprintln(stderr, "syncpod:", clean(err.Error()))
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}
