package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestCLI(t *testing.T) {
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
		for _, part := range []string{synopsis, "-n, --dry-run", "--verbose", "-h, --help", "-v, --version"} {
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
		args            []string
		dryRun, verbose bool
	}{
		{nil, false, false},
		{[]string{"--verbose"}, false, true},
		{[]string{"-n"}, true, false},
		{[]string{"--dry-run", "--verbose"}, true, true},
	} {
		opts, err := parseOptions(append(test.args, "music", "iPod mount"))
		must(t, err)
		if opts.dryRun != test.dryRun || opts.verbose != test.verbose || opts.source != "music" || opts.ipod != "iPod mount" {
			t.Fatal(opts)
		}
	}
}
