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
	app := controller.New(service.New(repository.Open), version)
	code := app.Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
