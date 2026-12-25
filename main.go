package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
)

var version = "dev"

type options struct {
	source, ipod                   string
	dryRun, verbose, help, version bool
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

func run(ctx context.Context, args []string, out, stderr io.Writer) int {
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
		fmt.Fprintln(out, "syncpod", version)
		return 0
	}
	err = syncMusic(ctx, o, out, stderr)
	if err == nil {
		return 0
	}
	if !errors.Is(err, errTracksFailed) {
		fmt.Fprintln(stderr, "syncpod:", clean(err.Error()))
	}
	if errors.Is(err, context.Canceled) {
		return 130
	}
	return 1
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
