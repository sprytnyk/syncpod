package controller

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"syncpod/internal/service"
)

func TestCLI(t *testing.T) {
	const version = "1.2.3"
	run := New(nil, version).Run
	t.Setenv("NO_COLOR", "1")
	const synopsis = "Sync MP3s to an iPod.\n\nUsage:\n  syncpod [options] <source> <ipod-mountpoint>"
	for _, flag := range []string{"--help", "-h", "-v", "--version"} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), []string{flag}, &out, &stderr); code != 0 || stderr.Len() > 0 {
			t.Fatalf("%s: %d, %s", flag, code, stderr.String())
		}
		if flag == "-v" || flag == "--version" {
			if out.String() != "syncpod "+version+"\n" {
				t.Fatal(out.String())
			}
			continue
		}
		if strings.Contains(out.String(), "\x1b") {
			t.Fatal("NO_COLOR ignored")
		}
		for _, part := range []string{synopsis, "-n, --dry-run", "--verify", "copied and reused MP3s", "Skipped duplicates are not rechecked", "--verbose", "-h, --help", "-v, --version"} {
			if !strings.Contains(out.String(), part) {
				t.Errorf("help missing %q", part)
			}
		}
	}
	for _, args := range [][]string{nil, {"--verbose"}, {"-nv"}, {"-vn"}, {"music"}, {"music", "device", "extra"}, {"--apply", "a", "b"}, {"--source", "a", "b"}, {"--unknown"}} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), args, &out, &stderr); code != 2 || !strings.Contains(stderr.String(), synopsis) {
			t.Errorf("%v: %d %s", args, code, stderr.String())
		}
	}
	if !strings.Contains(usage(true), "\x1b[1;35msyncpod") {
		t.Fatal("missing color")
	}
}

func TestOptions(t *testing.T) {
	for _, test := range []struct {
		args []string
		want options
	}{
		{nil, options{}},
		{[]string{"--verbose"}, options{verbose: true}},
		{[]string{"-n"}, options{dryRun: true}},
		{[]string{"--verify"}, options{verify: true}},
		{[]string{"--dry-run", "--verbose"}, options{dryRun: true, verbose: true}},
		{[]string{"--verify", "-n", "--verbose"}, options{verify: true, dryRun: true, verbose: true}},
	} {
		want := test.want
		want.source, want.ipod = "music", "iPod mount"
		got, err := parseOptions(append(test.args, want.source, want.ipod))
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%v: got %+v, want %+v", test.args, got, want)
		}
	}
}

type testSyncer struct {
	request service.Request
	err     error
}

func (s *testSyncer) Sync(_ context.Context, req service.Request, _ service.Reporter) error {
	s.request = req
	return s.err
}

func TestSyncExitCodes(t *testing.T) {
	for _, tc := range []struct {
		err     error
		code    int
		message string
	}{
		{nil, 0, ""},
		{service.ErrTracksFailed, 1, ""},
		{context.Canceled, 130, "syncpod: context canceled\n"},
		{errors.New("bad\npath"), 1, "syncpod: bad�path\n"},
	} {
		syncer := &testSyncer{err: tc.err}
		var out, stderr bytes.Buffer
		code := New(syncer, "test").Run(t.Context(), []string{"--verify", "-n", "--", "-music", "iPod"}, &out, &stderr)
		want := service.Request{Source: "-music", Mount: "iPod", DryRun: true, Verify: true}
		if syncer.request != want || code != tc.code || stderr.String() != tc.message {
			t.Errorf("%v: request %+v, exit %d, stderr %q", tc.err, syncer.request, code, stderr.String())
		}
	}
}
