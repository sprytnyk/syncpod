package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"syncpod/internal/controller"
	"syncpod/internal/repository"
	"syncpod/internal/service"
)

var version = "dev"

func main() {
	signal.Ignore(syscall.SIGPIPE)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	backends := repository.Backends{ITunesDB: repository.OpenITunesDB, Shuffle: repository.OpenShuffle}
	app := controller.New(service.New(backends.Open), repository.ListDevices, version)
	code := app.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
