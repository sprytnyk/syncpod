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

func deviceCLI(paths ...string) *controller.Controller {
	d := discovery{
		mounts: func() ([]string, error) { return paths, nil },
		open:   os.OpenRoot,
	}
	b := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
	open := func(source, target string, checking func() error) (service.Repository, error) {
		return b.open(source, target, d.selectDevice, checking)
	}
	return controller.New(service.New(open), d.list, "test")
}

func nameDevice(t *testing.T, dir *os.Root, name string) {
	t.Helper()
	data, err := loadLibrary(t, nil, dir).db.Rename(name)
	must(t, err)
	must(t, dir.WriteFile(databasePath, data, 0600))
}

func TestDeviceSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, video, shuffle := testMusic(t), newDevice(t), newShuffle(t)
	nameDevice(t, video, "Midnight Runner")
	nameDevice(t, shuffle, "Red")
	one := deviceCLI(t.TempDir(), video.Name(), video.Name())
	both := deviceCLI(shuffle.Name(), video.Name())
	run := func(app *controller.Controller, code int, args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if got := app.Run(t.Context(), args, nil, &out, &stderr); got != code {
			t.Fatalf("%q: exit %d, want %d, %s%s", args, got, code, &out, &stderr)
		}
		if code != 0 {
			if out.Len() != 0 {
				t.Fatalf("unexpected output before selection: %q", out.String())
			}
			return stderr.String()
		}
		return out.String()
	}
	for _, tc := range []struct {
		app        *controller.Controller
		code       int
		args, want []string
	}{
		{deviceCLI(), 0, []string{"list"}, []string{"No mounted iPods"}},
		{deviceCLI(), 1, []string{"eject", "-n"}, []string{"no mounted iPods"}},
		{one, 0, []string{"settings", "--verbose"}, []string{"Midnight Runner", video.Name()}},
		{one, 0, []string{"-n", "--verbose", source.Name()}, []string{video.Name(), "Would add 2 tracks"}},
		{one, 1, []string{"eject", "-n", "Red"}, []string{"no mounted iPod named"}},
		{both, 0, []string{"list"}, []string{"Midnight Runner\t" + video.Name(), "Red\t" + shuffle.Name()}},
		{both, 1, []string{"-n", source.Name()}, []string{"multiple iPods", "Midnight Runner\t" + video.Name(), "Red\t" + shuffle.Name()}},
		{both, 1, []string{"clear"}, []string{"multiple iPods"}},
		{both, 1, []string{"settings", "name=Blue"}, []string{"multiple iPods"}},
		{both, 1, []string{"eject", "-n", "RED"}, []string{"no mounted iPod named"}},
		{both, 0, []string{"eject", "-n", "Midnight Runner"}, []string{video.Name()}},
		{both, 0, []string{"settings", "--verbose", "Red"}, []string{shuffle.Name(), "iTunesSD"}},
		{both, 0, []string{"-n", "--verbose", source.Name(), "Red"}, []string{shuffle.Name(), "Would add 2 tracks"}},
	} {
		got := run(tc.app, tc.code, tc.args...)
		for _, want := range tc.want {
			if !strings.Contains(got, want) {
				t.Errorf("%q: missing %q in %q", tc.args, want, got)
			}
		}
	}
	original, err := load(video)
	must(t, err)
	if got := run(both, 0, source.Name(), "Red"); !strings.Contains(got, "Added 2 tracks") {
		t.Fatal(got)
	}
	must(t, verifyFile(video, databasePath, original))
	metadata, sd := readPair(t, shuffle)
	lib, err := OpenShuffle(nil, shuffle)
	must(t, err)
	if len(lib.Tracks()) != 2 {
		t.Fatalf("got %d tracks on the Shuffle, want 2", len(lib.Tracks()))
	}
	var out bytes.Buffer
	code := both.Run(t.Context(), []string{"clear", "Red"}, strings.NewReader("wrong\n"), &out, &out)
	if code != 1 || !strings.Contains(out.String(), shuffle.Name()) || !strings.Contains(out.String(), "confirmation did not match") {
		t.Fatalf("clear without confirmation: exit %d, %s", code, &out)
	}
	checkPair(t, shuffle, metadata, sd)
	nameDevice(t, video, "Red")
	if got := run(both, 1, "eject", "-n", "Red"); !strings.Contains(got, "Specify a mountpoint") {
		t.Fatal(got)
	}
	if got := run(both, 0, "eject", "-n", shuffle.Name()); !strings.Contains(got, shuffle.Name()) {
		t.Fatal(got)
	}
	must(t, video.WriteFile(databasePath, []byte("damaged"), 0600))
	if got := run(both, 0, "list"); !strings.Contains(got, "(name unavailable)\t"+video.Name()) {
		t.Fatal(got)
	}
	if got := run(both, 1, "settings"); !strings.Contains(got, "multiple iPods") {
		t.Fatal(got)
	}
}

func TestExplicitMountBypassesDiscovery(t *testing.T) {
	dir := newDevice(t)
	d := discovery{
		mounts: func() ([]string, error) { return nil, os.ErrPermission },
		open:   os.OpenRoot,
	}
	for _, target := range []string{"", "Blue"} {
		if _, err := d.selectDevice(target); !errors.Is(err, os.ErrPermission) {
			t.Fatalf("%q: %v", target, err)
		}
	}
	got, err := d.selectDevice(dir.Name())
	must(t, err)
	must(t, got.Close())
}
