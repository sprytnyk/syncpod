package repository

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"syncpod/internal/controller"
	"syncpod/internal/service"
)

func TestEjectRequiresMountAndLock(t *testing.T) {
	dir := newDevice(t)
	b := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
	app := controller.New(service.New(b.Open), nil, "test")
	var out, stderr bytes.Buffer
	args := []string{"eject", "-n", dir.Name()}
	if code := app.Run(t.Context(), args, nil, &out, &stderr); code != 1 || !strings.Contains(stderr.String(), "not a mounted iPod") {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
	lock, err := lockRun()
	must(t, err)
	defer lock.Close()
	stderr.Reset()
	if code := app.Run(t.Context(), args, nil, &out, &stderr); code != 1 || !strings.Contains(stderr.String(), "already running") {
		t.Fatalf("exit %d, stderr %q", code, &stderr)
	}
}

func TestReleaseDevice(t *testing.T) {
	dir := newDevice(t)
	r := repository{dir: dir}
	must(t, r.releaseDevice(t.Context()))
	if _, err := dir.Stat("."); !errors.Is(err, os.ErrClosed) || r.dir != nil {
		t.Fatalf("device still open: %v", err)
	}
}
