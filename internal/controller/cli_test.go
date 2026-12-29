package controller

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"syncpod/internal/service"
)

func TestCLI(t *testing.T) {
	const version = "1.2.3"
	run := New(nil, nil, version).Run
	t.Setenv("NO_COLOR", "1")
	const synopsis = "usage: syncpod [options] SOURCE [IPOD]\n       syncpod COMMAND [options] ..."
	for _, flag := range []string{"--help", "-h", "-v", "--version"} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), []string{flag}, nil, &out, &stderr); code != 0 || stderr.Len() > 0 {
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
		const want = synopsis + `

Sync MP3s to an iPod. Syncpod skips duplicates and keeps existing tracks.
If only one iPod is mounted, omit IPOD. Otherwise, use the exact name
or mountpoint from 'syncpod list'.
Run 'syncpod COMMAND -h' for command options.

commands:
  list           List mounted iPods by name and mountpoint.
  settings       Show or change iPod settings.
  voiceover      Rebuild VoiceOver recordings on a Shuffle.
  clear          Delete music and regular playlists from the iPod.
  eject          Eject the iPod.

options:
  -n, --dry-run  preview changes without writing
  --verify       read back copied and reused MP3s before updating the library
  --verbose      show file paths and disk space
  -h, --help     show this help and exit
  -v, --version  print the version and exit
`
		if out.String() != want {
			t.Fatalf("unexpected help:\n%s", &out)
		}
	}
	for _, args := range [][]string{nil, {"--verbose"}, {"-nv"}, {"-vn"}, {"music", ""}, {"music", "device", "extra"}, {"--apply", "a", "b"}, {"--source", "a", "b"}, {"--unknown"}, {"--rename", "name", "IPOD"}, {"--voiceover", "off", "IPOD"}} {
		var out, stderr bytes.Buffer
		if code := run(t.Context(), args, nil, &out, &stderr); code != 2 || !strings.Contains(stderr.String(), synopsis) {
			t.Errorf("%v: %d %s", args, code, stderr.String())
		}
	}
}

func TestOptionalTarget(t *testing.T) {
	for _, args := range [][]string{
		{"music"}, {"settings"}, {"clear"}, {"eject"}, {"voiceover", "--rebuild"},
	} {
		got, err := parseOptions(args)
		if err != nil || got.ipod != "" {
			t.Errorf("%q: %+v, %v", args, got, err)
		}
	}
	got, err := parseOptions([]string{"settings", "-n", "name=My iPod", "voiceover=on"})
	if err != nil || got.ipod != "" || got.changes.Name != "My iPod" || got.changes.VoiceOver != service.On {
		t.Fatalf("%+v, %v", got, err)
	}
	got, err = parseOptions([]string{"settings", "name=Red/Blue", "./drive=1"})
	if err != nil || got.ipod != "./drive=1" || got.changes.Name != "Red/Blue" {
		t.Fatalf("%+v, %v", got, err)
	}
	for _, args := range [][]string{
		{"settings", "-n"}, {"settings", "wrong=on"}, {"settings", "name="},
		{"settings", "name=red", ""}, {"settings", "Red", "name=Blue"},
		{"list", "Red"}, {"list", "--verbose"}, {"list", "-n"},
	} {
		if _, err := parseOptions(args); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}

func TestList(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	list := func() ([]service.Device, error) {
		return []service.Device{{Name: "My\niPod", Mount: "/media/RED\t1"}}, nil
	}
	var out bytes.Buffer
	run := New(nil, list, "test").Run
	if code := run(t.Context(), []string{"list"}, nil, &out, &out); code != 0 || out.String() != "My�iPod\t/media/RED�1\n" {
		t.Fatalf("exit %d, output %q", code, &out)
	}
	out.Reset()
	if code := run(t.Context(), []string{"list", "-h"}, nil, &out, &out); code != 0 || !strings.HasPrefix(out.String(), "usage: syncpod list\n") || strings.Contains(out.String(), "--dry-run") {
		t.Fatalf("exit %d, output %q", code, &out)
	}
}

func TestCommandHelp(t *testing.T) {
	run := New(nil, nil, "test").Run
	ansi := regexp.MustCompile("\x1b\\[[0-9;]+m")
	for _, tc := range []struct {
		name, args, detail string
	}{
		{"", "SOURCE [IPOD]", "Run 'syncpod COMMAND -h' for command options."},
		{"settings", "[KEY=VALUE ...] [IPOD]", "manual|automatic"},
		{"voiceover", "--rebuild [IPOD]", "including Apple's originals"},
		{"clear", "[IPOD]", "Deletion is permanent."},
		{"eject", "[IPOD]", "Wait for confirmation before unplugging it."},
	} {
		args := []string{"-h"}
		prefix := "usage: syncpod "
		if tc.name != "" {
			args = []string{tc.name, "--help"}
			prefix += tc.name + " "
		}
		render := func(noColor string) string {
			t.Helper()
			t.Setenv("NO_COLOR", noColor)
			t.Setenv("FORCE_COLOR", "1")
			var out, stderr bytes.Buffer
			if code := run(t.Context(), args, nil, &out, &stderr); code != 0 || stderr.Len() != 0 {
				t.Fatalf("%v: exit %d, %s", args, code, &stderr)
			}
			return out.String()
		}
		plain, colored := render("1"), render("")
		if !strings.HasPrefix(plain, prefix+"[options] "+tc.args+"\n") || !strings.Contains(plain, tc.detail) {
			t.Fatal(plain)
		}
		for _, label := range []string{"-n, --dry-run", "--verbose", "-h, --help"} {
			if !strings.Contains(plain, label) {
				t.Fatalf("missing %s in %s", label, plain)
			}
		}
		for _, label := range []string{"--verify", "--version", "commands:"} {
			if strings.Contains(plain, label) != (tc.name == "") {
				t.Fatalf("unexpected help for %v: %s", args, plain)
			}
		}
		if strings.Contains(plain, "The volume label uses up to 11 characters.") != (tc.name == "settings") {
			t.Fatal(plain)
		}
		for _, part := range []string{"\x1b[1;34musage:", "\x1b[1;35msyncpod", "\x1b[1;32m" + tc.name, "\x1b[1;36m--dry-run", "\x1b[1;33m" + tc.args} {
			if !strings.Contains(colored, part) {
				t.Fatalf("missing %q in %q", part, colored)
			}
		}
		if ansi.ReplaceAllString(colored, "") != plain {
			t.Fatalf("colour changed the text or spacing for %v", args)
		}
	}
}

func TestCommandErrors(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	run := New(nil, nil, "test").Run
	for _, name := range []string{"settings", "voiceover", "clear", "eject"} {
		var out, stderr bytes.Buffer
		code := run(t.Context(), []string{name, "--verify"}, nil, &out, &stderr)
		if code != 2 || out.Len() != 0 || !strings.HasPrefix(stderr.String(), "usage: syncpod "+name+" ") ||
			!strings.HasSuffix(stderr.String(), "\nsyncpod: error: --verify only applies when syncing music\n") {
			t.Fatalf("%s: exit %d, %q", name, code, &stderr)
		}
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	var out, stderr bytes.Buffer
	code := run(t.Context(), []string{"voiceover", "auto", "IPOD"}, nil, &out, &stderr)
	if code != 2 || !strings.Contains(stderr.String(), "syncpod: \x1b[1;35merror:\x1b[0m \x1b[35mexpected --rebuild. Use 'syncpod settings' to turn VoiceOver on or off\x1b[0m") {
		t.Fatal(stderr.String())
	}
}

func TestCommandNamesAsPaths(t *testing.T) {
	for _, name := range []string{"list", "settings", "voiceover", "clear", "eject"} {
		for _, args := range [][]string{{"./" + name, "IPOD"}, {"--", name, "IPOD"}} {
			syncer := &testSyncer{}
			var out bytes.Buffer
			code := New(syncer, nil, "test").Run(t.Context(), args, nil, &out, &out)
			want := service.Request{Source: args[len(args)-2], Target: "IPOD"}
			if code != 0 || syncer.request != want {
				t.Fatalf("%v: exit %d, request %+v, %s", args, code, syncer.request, &out)
			}
		}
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

func TestClearOptions(t *testing.T) {
	args := []string{"clear", "-n", "--verbose", "--", "iPod mount"}
	got, err := parseOptions(args)
	if err != nil || got.cmd.name != "clear" || !got.dryRun || !got.verbose || got.ipod != "iPod mount" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, args := range [][]string{{"clear", ""}, {"clear", "source", "device"}, {"clear", "--verify", "device"}, {"--clear-music", "device"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

type testSyncer struct {
	request service.Request
	err     error
}

func (*testSyncer) Settings(context.Context, string, service.SettingsChange, bool, service.SettingsReporter) error {
	panic("unexpected settings read")
}

func TestSettingsOptions(t *testing.T) {
	got, err := parseOptions([]string{"settings", "--verbose", "--", "iPod mount"})
	if err != nil || got.cmd.name != "settings" || got.ipod != "iPod mount" || !got.verbose {
		t.Fatalf("%+v %v", got, err)
	}
	for _, args := range [][]string{{"settings", ""}, {"settings", "-n", "IPOD"}, {"settings", "set", "IPOD"}, {"settings", "--verify", "IPOD"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	var out bytes.Buffer
	code := New(nil, nil, "test").Run(t.Context(), []string{"settings", "-h"}, nil, &out, &out)
	if code != 0 || !strings.Contains(out.String(), "name=\"My iPod\"") || !strings.Contains(out.String(), "--dry-run") {
		t.Fatal(out.String())
	}
	for _, text := range []string{"syncpod settings voiceover=on", "syncpod settings voiceover=off", "keeps the recordings"} {
		if !strings.Contains(out.String(), text) {
			t.Fatal(out.String())
		}
	}
}

func TestSettingsChanges(t *testing.T) {
	got, err := parseOptions([]string{"settings", "-n", "--verbose", "music-sync=manual", "checked-only=on", "IPOD"})
	want := service.Preferences{AutomaticMusic: service.Off, CheckedOnly: service.On}
	if err != nil || !got.dryRun || !got.verbose || got.ipod != "IPOD" || got.changes.Preferences != want {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, args := range [][]string{
		{"disk-use=on", "disk-use=off"}, {"music-sync=on"}, {"podcast-sync=auto"},
		{"open-itunes=1"}, {"checked-only="}, {"unknown=on"}, {"voiceover=rebuild"},
		{"voiceover=on", "voiceover=off"}, {"voiceover=yes"}, {"name="},
	} {
		var out, stderr bytes.Buffer
		cmd := append(append([]string{"settings"}, args...), "IPOD")
		if code := New(nil, nil, "test").Run(t.Context(), cmd, nil, &out, &stderr); code != 2 || out.Len() != 0 {
			t.Errorf("%v: exit %d, %s", cmd, code, &stderr)
		}
	}
}

func TestCommandInfoIsSource(t *testing.T) {
	got, err := parseOptions([]string{"info", "IPOD"})
	if err != nil || got != (options{source: "info", ipod: "IPOD"}) {
		t.Fatalf("%+v %v", got, err)
	}
}

func (*testSyncer) ClearMusic(context.Context, string, bool, service.ClearReporter) error {
	panic("unexpected clear")
}

func (s *testSyncer) Eject(_ context.Context, mount string, dryRun bool, report service.EjectReporter) error {
	s.request = service.Request{Target: mount, DryRun: dryRun}
	if err := report.PreviewEject(mount); err != nil {
		return err
	}
	return s.err
}

func TestEject(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, args := range [][]string{{"eject", ""}, {"eject", "a", "b"}, {"eject", "--verify", "a"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	for _, tc := range []struct {
		flags []string
		dry   bool
		err   error
		code  int
		out   string
	}{
		{nil, false, nil, 0, "iPod ejected.\n"},
		{[]string{"--verbose"}, false, nil, 0, "Eject the iPod at -my iPod.\niPod ejected.\n"},
		{[]string{"-n"}, true, nil, 0, "Dry run. No changes made.\nEject the iPod at -my iPod.\n"},
		{nil, false, errors.New("busy"), 1, ""},
		{nil, false, context.Canceled, 130, ""},
	} {
		syncer := &testSyncer{err: tc.err}
		args := append([]string{"eject"}, tc.flags...)
		var out, stderr bytes.Buffer
		code := New(syncer, nil, "test").Run(t.Context(), append(args, "--", "-my iPod"), nil, &out, &stderr)
		want := service.Request{Target: "-my iPod", DryRun: tc.dry}
		if syncer.request != want || code != tc.code || out.String() != tc.out || tc.err != nil && !strings.Contains(stderr.String(), tc.err.Error()) {
			t.Fatalf("%v: request %+v, exit %d, stdout %q, stderr %q", args, syncer.request, code, &out, &stderr)
		}
	}
}

func (*testSyncer) RebuildVoiceOver(context.Context, string, bool, service.VoiceOverReporter) error {
	panic("unexpected VoiceOver")
}

func TestVoiceOverOptions(t *testing.T) {
	for mode, want := range map[string]service.Toggle{"on": service.On, "off": service.Off} {
		got, err := parseOptions([]string{"settings", "--dry-run", "--verbose", "--", "voiceover=" + mode, "iPod"})
		if err != nil || got.cmd.name != "settings" || got.changes.VoiceOver != want || !got.dryRun || !got.verbose || got.ipod != "iPod" {
			t.Fatalf("%+v %v", got, err)
		}
	}
	got, err := parseOptions([]string{"voiceover", "--rebuild", "-n", "--verbose", "--", "-mount"})
	if err != nil || got.cmd.name != "voiceover" || !got.rebuild || !got.dryRun || !got.verbose || got.ipod != "-mount" {
		t.Fatalf("%+v %v", got, err)
	}
	for _, args := range [][]string{
		{}, {"iPod"}, {"on", "iPod"}, {"off", "iPod"}, {"rebuild", "iPod"},
		{"--rebuild", "--rebuild", "iPod"}, {"--rebuild", "on", "iPod"},
		{"--", "--rebuild", "iPod"}, {"--rebuild", "--verify", "iPod"},
	} {
		if _, err := parseOptions(append([]string{"voiceover"}, args...)); err == nil {
			t.Fatalf("accepted voiceover %v", args)
		}
	}
	for _, args := range [][]string{{"settings", "--rebuild", "iPod"}, {"--rebuild", "source", "iPod"}} {
		if _, err := parseOptions(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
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
		{context.Canceled, 130, "syncpod: error: context canceled\n"},
		{errors.New("bad\npath"), 1, "syncpod: error: bad�path\n"},
	} {
		syncer := &testSyncer{err: tc.err}
		var out, stderr bytes.Buffer
		code := New(syncer, nil, "test").Run(t.Context(), []string{"--verify", "-n", "--", "-music", "iPod"}, nil, &out, &stderr)
		want := service.Request{Source: "-music", Target: "iPod", DryRun: true, Verify: true}
		if syncer.request != want || code != tc.code || stderr.String() != tc.message {
			t.Errorf("%v: request %+v, exit %d, stderr %q", tc.err, syncer.request, code, stderr.String())
		}
	}
}
