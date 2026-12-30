package controller

import (
	"bytes"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"syncpod/internal/service"
)

func TestSettingsDisplay(t *testing.T) {
	s := service.Settings{
		Name: "iPod", Tracks: 52, Free: 1621350154, Version: 117,
		DatabaseBytes: 77458, PlaybackBytes: 19960, VoiceOver: service.On,
		PreferenceSource: "iTunesPrefs, iTunesPrefs.plist",
		Preferences: service.Preferences{
			AutomaticMusic: service.Off, AutomaticPodcasts: service.Off,
			DiskUse: service.On, OpenOnAttach: service.Off, CheckedOnly: service.Off,
		},
	}
	var out bytes.Buffer
	r := reporter{out: &out}
	show := func() string {
		t.Helper()
		out.Reset()
		if err := r.PreviewSettings("/media/IPOD", service.SettingsPreview{Settings: s}); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	const compact = `name           iPod
voiceover      on

music-sync     manual
podcast-sync   manual
disk-use       on
open-itunes    off
checked-only   off
`
	if got := show(); got != compact {
		t.Fatal(got)
	}
	r.verbose = true
	const verbose = `Device
  Mountpoint     /media/IPOD
  Tracks         52
  Playlists      0
  Free space     1.51 GiB

Settings
  name           iPod
  voiceover      on
  music-sync     manual
  podcast-sync   manual
  disk-use       on
  open-itunes    off
  checked-only   off

Database
  iTunesDB       v117 (77,458 bytes)
  iTunesSD       19,960 bytes
  Preferences    iTunesPrefs, iTunesPrefs.plist
`
	if got := show(); got != verbose {
		t.Fatal(got)
	}
}

func TestDeviceCommandColors(t *testing.T) {
	var out bytes.Buffer
	render := func() string {
		out.Reset()
		r := reporter{in: strings.NewReader("IPOD RED\r\n"), out: &out, color: colorFor(&out), verbose: true}
		preview := service.SettingsPreview{
			Settings: service.Settings{Name: "Red"},
			Changes:  service.SettingsChange{Name: "Blue"},
			Label:    service.LabelChange{Old: "RED", New: "BLUE", Unmounts: true},
		}
		if err := r.PreviewSettings("IPOD RED", preview); err != nil {
			t.Fatal(err)
		}
		r.SettingsUpdated()
		clear := service.ClearSummary{Tracks: 1, Rewrite: []string{"iTunesDB"}, Remove: []string{"A.MP3", "B.wav"}}
		if err := r.PreviewClear("IPOD RED", clear); err != nil {
			t.Fatal(err)
		}
		if err := r.ConfirmClear(t.Context(), "IPOD RED"); err != nil {
			t.Fatal(err)
		}
		r.Cleared("db.bak")
		r.dryRun = true
		if err := r.PreviewSettings("IPOD RED", preview); err != nil {
			t.Fatal(err)
		}
		if err := r.PreviewClear("IPOD RED", clear); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}

	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FORCE_COLOR", "")
	plain := render()
	if strings.Contains(plain, "\x1b") {
		t.Fatal("redirected output contains color")
	}
	t.Setenv("FORCE_COLOR", "1")
	colored := render()
	for _, part := range []string{
		"\x1b[1;32m\"Blue\"\x1b[0m", "\x1b[1;32m\"BLUE\"\x1b[0m", "\x1b[1;33mChanging the volume label",
		"\x1b[1;32mUpdated 1 setting.", "\x1b[36mRebuild", "\x1b[31mDelete", "\x1b[1;31mDeletion is permanent.",
		"\x1b[1;33m\"IPOD RED\"", "\x1b[1;32mMusic cleared.", "\x1b[1;33mDry run.",
	} {
		if !strings.Contains(colored, part) {
			t.Errorf("missing %q in %q", part, colored)
		}
	}
	if regexp.MustCompile("\x1b\\[[0-9;]+m").ReplaceAllString(colored, "") != plain {
		t.Fatal("color changed the text or alignment")
	}
	t.Setenv("NO_COLOR", "1")
	if render() != plain {
		t.Fatal("NO_COLOR did not override FORCE_COLOR")
	}
}

func TestCompactPreview(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, dryRun: true}
	if err := r.CheckingDatabase(); err != nil {
		t.Fatal(err)
	}
	if err := r.Library("IPOD", 38); err != nil {
		t.Fatal(err)
	}
	if err := r.ScanProgress(50, 50); err != nil {
		t.Fatal(err)
	}
	r.Skipped("old.mp3")
	r.Preview(service.Transfer{Source: "new.mp3"})
	r.Summary(12, 38, 0)
	if out.String() != "Dry run. Would add 12 tracks, skip 38 duplicates.\n" {
		t.Fatal(out.String())
	}
}

func TestVerbosePreview(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out, stderr bytes.Buffer
	r := reporter{out: &out, stderr: &stderr, verbose: true, dryRun: true}
	if err := r.CheckingDatabase(); err != nil {
		t.Fatal(err)
	}
	if err := r.Library("my\niPod", 12); err != nil {
		t.Fatal(err)
	}
	if err := r.ScanProgress(0, 4); err != nil {
		t.Fatal(err)
	}
	r.Skipped("old.mp3")
	r.Failed("bad\r.mp3", errors.New("broken\nframe"))
	r.Warning(errors.New("read cache"))
	if err := r.ScanProgress(4, 4); err != nil {
		t.Fatal(err)
	}
	r.Space(1<<29, 3<<30)
	r.Preview(service.Transfer{Source: "new.mp3"})
	r.Preview(service.Transfer{Source: "retry.mp3", Reused: true})
	r.Summary(2, 1, 1)

	want := "Checking iPod database...\n12 tracks on my�iPod\nScanning MP3s... 0/4 (0%)\n" +
		"Skipped old.mp3\nScanning MP3s... 4/4 (100%)\n" +
		"0.500 GiB needed, 3.00 GiB free\n" +
		"Would add new.mp3\nWould reuse retry.mp3\n" +
		"Dry run. Would add 2 tracks, skip 1 duplicate. 1 track failed.\n"
	if out.String() != want || stderr.String() != "Failed bad�.mp3: broken�frame\nCould not read cache\n" {
		t.Fatalf("stdout %q, stderr %q", out.String(), stderr.String())
	}
}

func TestInlineScanProgress(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	var out bytes.Buffer
	r := reporter{out: &out, stderr: &out, inline: true}
	if err := r.Library("IPOD", 0); err != nil {
		t.Fatal(err)
	}
	for done := 0; done <= 3; done++ {
		if done == 2 {
			r.Failed("bad.mp3", errors.New("broken frame"))
		}
		if err := r.ScanProgress(done, 3); err != nil {
			t.Fatal(err)
		}
	}
	want := "\rScanning MP3s...\rScanning MP3s... 0/3 (0%)\rScanning MP3s... 1/3 (33%)\n" +
		"Failed bad.mp3: broken frame\n\rScanning MP3s... 2/3 (66%)\rScanning MP3s... 3/3 (100%)\n"
	if out.String() != want || r.inlineWidth != 0 {
		t.Fatalf("scan output %q, width %d", out.String(), r.inlineWidth)
	}
}

func TestRedirectedScanProgress(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out}
	for done := 0; done <= 9257; done++ {
		if err := r.ScanProgress(done, 9257); err != nil {
			t.Fatal(err)
		}
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 11 || lines[0] != "Scanning MP3s... 0/9257 (0%)" ||
		lines[5] != "Scanning MP3s... 4629/9257 (50%)" || lines[10] != "Scanning MP3s... 9257/9257 (100%)" {
		t.Fatalf("scan output %q", out.String())
	}
}

func TestPreparingCovers(t *testing.T) {
	var plain, verbose bytes.Buffer
	for _, r := range []*reporter{{out: &plain, inline: true}, {out: &verbose, verbose: true}} {
		for done := 0; done <= 9256; done++ {
			if err := r.PreparingCovers(done, 9256); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !strings.Contains(plain.String(), "\rPreparing album covers... 1/9256 (0%)\r") ||
		!strings.HasSuffix(plain.String(), "\rPreparing album covers... 9256/9256 (100%)\n") {
		t.Fatal("missing inline cover progress")
	}
	lines := strings.Split(strings.TrimSpace(verbose.String()), "\n")
	if len(lines) != 11 || lines[0] != "Preparing album covers... 0/9256 (0%)" ||
		lines[5] != "Preparing album covers... 4628/9256 (50%)" || lines[10] != "Preparing album covers... 9256/9256 (100%)" {
		t.Fatalf("verbose cover progress %q", verbose.String())
	}
}

func TestInlineClearProgress(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, inline: true}
	for i, name := range []string{"", "A.MP3", "B.wav"} {
		if err := r.DeleteProgress(i, 2, name); err != nil {
			t.Fatal(err)
		}
	}
	r.Cleared("db.bak")
	if want := "\rDeleted 0/2\rDeleted 1/2\rDeleted 2/2\nMusic cleared.\n"; out.String() != want {
		t.Fatalf("output %q", out.String())
	}
}

func TestInlineFinalization(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, inline: true}
	for done := 0; done <= 2; done++ {
		if err := r.FinalizeProgress(done, 2); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.SyncingDirectories(); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdatingDatabase(); err != nil {
		t.Fatal(err)
	}
	r.SavingCache()
	r.Summary(2, 0, 0)
	want := "\rFinalizing tracks... 0/2 (0%)\rFinalizing tracks... 1/2 (50%)\rFinalizing tracks... 2/2 (100%)\n" +
		"Syncing music directories...\nUpdating iPod database...\nSaving track cache...\nAdded 2 tracks.\n"
	if out.String() != want {
		t.Fatalf("output %q", out.String())
	}
}

func TestProgressOutput(t *testing.T) {
	for _, tc := range []struct {
		name            string
		inline, verbose bool
		want            string
	}{
		{"terminal", true, false, "\rCopied 0/1\rCopied 1/1 2 MB/s 30s\n\rVerified 0/1\rVerified 1/1 7.5 MB/s 8s\n"},
		{"redirected", false, false, "Copied 0/1\nCopied 1/1 2 MB/s 30s\nVerified 0/1\nVerified 1/1 7.5 MB/s 8s\n"},
		{"verbose", false, true, "Copied 0/1\nCopied 1/1 2 MB/s 30s song.mp3 to A.MP3\n" +
			"Verified 0/1\nVerified 1/1 7.5 MB/s 8s song.mp3 to A.MP3\nBackup db.bak\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			r := reporter{out: &out, inline: tc.inline, verbose: tc.verbose, showCheck: true}
			if err := r.CheckingDatabase(); err != nil {
				t.Fatal(err)
			}
			track := service.Transfer{Source: "song.mp3", Destination: "A.MP3"}
			for _, p := range []service.TransferProgress{
				{Action: service.Copied, Total: 1},
				{Action: service.Copied, Done: 1, Total: 1, Track: track, BytesPerSecond: 2e6, Elapsed: 30 * time.Second},
				{Action: service.Verified, Total: 1},
				{Action: service.Verified, Done: 1, Total: 1, Track: track, BytesPerSecond: 7.5e6, Elapsed: 8 * time.Second},
			} {
				if err := r.Progress(p); err != nil {
					t.Fatal(err)
				}
			}
			r.Backup("db.bak")
			r.Summary(1, 0, 0)
			if out.String() != "Checking iPod database...\n"+tc.want+"Added 1 track.\n" {
				t.Fatalf("output %q", out.String())
			}
		})
	}
}

func TestTransferStatsUseUnroundedTime(t *testing.T) {
	elapsed := 20740 * time.Millisecond
	speed := 213_623_647 / elapsed.Seconds()
	if got := transferStats(speed, elapsed); got != " 10.3 MB/s 21s" {
		t.Fatal(got)
	}
}

func TestShorterInlineProgress(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, inline: true}
	p := service.TransferProgress{Action: service.Copied, Done: 1, Total: 20, BytesPerSecond: 12.5e6, Elapsed: 500 * time.Millisecond}
	if err := r.Progress(p); err != nil {
		t.Fatal(err)
	}
	p.Done, p.BytesPerSecond, p.Elapsed = 2, 2e6, 30*time.Second
	if err := r.Progress(p); err != nil {
		t.Fatal(err)
	}
	r.Summary(0, 0, 20)
	if want := "\rCopied 1/20 12.5 MB/s 500ms\rCopied 2/20 2 MB/s 30s     \nAdded 0 tracks. 20 tracks failed.\n"; out.String() != want {
		t.Fatalf("output %q", out.String())
	}
}

func TestInlineProgressWriteFailure(t *testing.T) {
	reader, writer := io.Pipe()
	reader.Close()
	r := reporter{out: writer, inline: true}
	if err := r.Progress(service.TransferProgress{Total: 1}); !errors.Is(err, io.ErrClosedPipe) || r.inlineWidth != 0 {
		t.Fatalf("inline width=%d, error=%v", r.inlineWidth, err)
	}
}
