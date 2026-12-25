package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testMusic(t *testing.T) *os.Root {
	t.Helper()
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { source.Close() })
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0})
	must(t, source.WriteFile("Artist - Пісня.mp3", bytes.Repeat(frame, 100), 0600))
	must(t, source.WriteFile("Band - Two.MP3", bytes.Repeat(frame, 110), 0600))
	must(t, source.WriteFile("bad.mp3", []byte("invalid"), 0600))
	return source
}

func newDevice(t *testing.T) *os.Root {
	t.Helper()
	dir, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { dir.Close() })
	must(t, dir.MkdirAll(itunesDir, 0700))
	must(t, dir.MkdirAll(musicDir+"/F00", 0700))
	fixture, err := os.ReadFile("internal/itunesdb/testdata/playlist.itdb")
	must(t, err)
	must(t, dir.WriteFile(databasePath, fixture, 0600))
	return dir
}

func TestInterruptedInstall(t *testing.T) {
	for _, mode := range []string{"cancel", "collision", "bad backup", "source changed", "database changed", "replaced copy", "modified copy"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			original, err := load(dir)
			must(t, err)
			db, err := itunesdb.Parse(original)
			must(t, err)
			p, err := scan(t.Context(), source, dir, db.Tracks, func(string, error) {})
			must(t, err)
			targets, err := destinations(dir, p.songs)
			must(t, err)
			updated, err := db.Update(targets)
			must(t, err)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			existing := []byte("existing")
			switch mode {
			case "bad backup":
				backup, err := backupDatabase(dir, original)
				must(t, err)
				must(t, dir.WriteFile(backup, existing, 0600))
			case "collision":
				must(t, dir.WriteFile(trackPath(targets[1]), existing, 0600))
				other, err := destinations(dir, p.songs)
				must(t, err)
				if trackPath(other[1]) == trackPath(targets[1]) {
					t.Fatal("filename conflict")
				}
			case "source changed":
				must(t, source.WriteFile(p.songs[1].source, existing, 0600))
			case "database changed":
				must(t, dir.WriteFile(databasePath, existing, 0600))
			}
			_, err = install(ctx, source, dir, original, updated, p.songs, targets, func(i int) {
				switch mode {
				case "cancel":
					cancel()
				case "replaced copy", "modified copy":
					path := trackPath(targets[0])
					if mode == "replaced copy" {
						must(t, dir.Remove(path))
					}
					existing = bytes.Repeat([]byte{1}, p.songs[0].Size)
					must(t, dir.WriteFile(path, existing, 0600))
					cancel()
				}
			})
			if err == nil {
				t.Fatal("expected failure")
			}
			if mode == "database changed" {
				must(t, verifyFile(dir, databasePath, existing))
			} else {
				must(t, verifyFile(dir, databasePath, original))
			}
			if mode == "collision" {
				must(t, verifyFile(dir, trackPath(targets[1]), existing))
			}
			if mode == "replaced copy" || mode == "modified copy" {
				must(t, verifyFile(dir, trackPath(targets[0]), existing))
				return
			}
			if _, err = dir.Stat(trackPath(targets[0])); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("incomplete copy left behind")
			}
		})
	}
}

func TestDeviceChecks(t *testing.T) {
	dir := newDevice(t)
	if _, err := openDevice(dir.Name()); err == nil {
		t.Fatal("unmounted directory accepted")
	}
	must(t, dir.WriteFile(itunesDir+"/iTunesCDB", nil, 0600))
	if _, err := load(dir); err == nil {
		t.Fatal("compressed database accepted")
	}
}

func TestVariableBitrate(t *testing.T) {
	frames := make([]byte, 417+522)
	copy(frames, []byte{0xff, 0xfb, 0x90, 0})
	copy(frames[417:], []byte{0xff, 0xfb, 0xa0, 0})
	var tags itunesdb.Tags
	must(t, readAudio(&tags, bufio.NewReader(bytes.NewReader(frames))))
	if !tags.VBR || tags.Bitrate != 144 {
		t.Fatal(tags)
	}
}

func TestMetadata(t *testing.T) {
	source := testMusic(t)
	s, err := metadata(source, "Artist - Пісня.mp3")
	must(t, err)
	if s.Duration != 2612 || s.Rate != 44100 || s.Bitrate != 128 || s.Title != "Пісня" {
		t.Fatal(s)
	}
	for _, version := range []byte{3, 4} {
		var b []byte
		for id, value := range map[string]string{"TIT2": "Пісня 2", "TPE1": "Музика", "TRCK": "07/09", "TDRC": "2012-01-01", "TALB": "Album"} {
			b = append(b, id...)
			b = append(b, 0, 0, 0, byte(len(value)+1), 0, 0, 3)
			b = append(b, value...)
		}
		var m itunesdb.Tags
		readID3(&m, b, version, 0)
		if m.Title != "Пісня 2" || m.Artist != "Музика" || m.Number != 7 || m.Year != 2012 || m.Album != "Album" {
			t.Fatal(m)
		}
	}
	if textTag([]byte{1, 255, 254, 0x22, 4}) != "Т" {
		t.Fatal("bad UTF-16")
	}
}

func TestPreviewSyncAndRepeat(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.MkdirAll("Band/Album", 0700))
	must(t, source.Rename("Band - Two.MP3", "Band/Album/Band - Two.MP3"))
	one, err := source.ReadFile("Artist - Пісня.mp3")
	must(t, err)
	two, err := source.ReadFile("Band/Album/Band - Two.MP3")
	must(t, err)
	must(t, source.WriteFile("Band/Artist - Пісня.mp3", one, 0600))
	must(t, source.WriteFile("Band/Album/cover.png", []byte("ignored"), 0600))
	original, err := load(dir)
	must(t, err)
	before, err := itunesdb.Parse(original)
	must(t, err)
	sync := func(args []string, want string) string {
		t.Helper()
		opts, err := parseOptions(append(args, source.Name(), dir.Name()))
		must(t, err)
		var out, stderr bytes.Buffer
		err = syncLibrary(t.Context(), opts, source, dir, &out, &stderr)
		if !errors.Is(err, errTracksFailed) || !strings.Contains(out.String(), want) || !strings.Contains(stderr.String(), "bad.mp3") {
			t.Fatalf("err=%v out=%q stderr=%q", err, out.String(), stderr.String())
		}
		return out.String()
	}
	out := sync([]string{"-n", "--verbose"}, "Dry run: would add 2, skipped 1, failed 1")
	if strings.Contains(out, "Copied") || !strings.Contains(out, "Band/Album/Band - Two.MP3") || !strings.Contains(out, "(duplicate)") {
		t.Fatal(out)
	}
	must(t, verifyFile(dir, databasePath, original))
	for name, want := range map[string]int{itunesDir: 1, musicDir + "/F00": 0} {
		files, err := fs.ReadDir(dir.FS(), name)
		must(t, err)
		if len(files) != want {
			t.Fatalf("preview changed %s", name)
		}
	}
	out = sync(nil, "Added 2, skipped 1, failed 1")
	if out != "Copied 0/2\nCopied 1/2\nCopied 2/2\nAdded 2, skipped 1, failed 1\n" {
		t.Fatal(out)
	}
	backups, err := fs.Glob(dir.FS(), databasePath+".*.bak")
	must(t, err)
	if len(backups) != 1 {
		t.Fatalf("unexpected backups: %v", backups)
	}
	must(t, verifyFile(dir, backups[0], original))
	updated, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(updated)
	must(t, err)
	if len(db.Tracks) != 5 || !slices.Equal(before.Tracks, db.Tracks[:3]) {
		t.Fatal("old tracks changed")
	}
	if db.Tracks[3].Title != "Пісня" || db.Tracks[4].Artist != "Band" || db.Tracks[4].Title != "Two" {
		t.Fatal("wrong new tracks")
	}
	must(t, verifyFile(dir, trackPath(db.Tracks[3]), one))
	must(t, verifyFile(dir, trackPath(db.Tracks[4]), two))
	if out = sync(nil, "Added 0, skipped 3, failed 1"); strings.Contains(out, "Copied") {
		t.Fatal(out)
	}
	must(t, verifyFile(dir, databasePath, updated))
}

func TestVerboseProgress(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
	var out bytes.Buffer
	must(t, syncLibrary(t.Context(), options{verbose: true}, source, dir, &out, &out))
	for _, want := range []string{"Copied 0/2\n", "Copied 1/2 Artist - Пісня.mp3 -> " + musicDir, "Copied 2/2 Band - Two.MP3 -> " + musicDir} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
}

func TestDistinctTracksWithMatchingMetadata(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
	must(t, source.Remove("Band - Two.MP3"))
	name := "Artist - Пісня.mp3"
	data, err := source.ReadFile(name)
	must(t, err)
	for i, album := range []string{"live", "studio"} {
		must(t, source.Mkdir(album, 0700))
		data[100] = byte(i + 1)
		must(t, source.WriteFile(album+"/"+name, data, 0600))
		var out bytes.Buffer
		must(t, syncLibrary(t.Context(), options{}, source, dir, &out, &out))
		want := []string{"Added 2, skipped 0", "Added 1, skipped 2"}[i]
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestMissingDeviceTrack(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
	var out bytes.Buffer
	must(t, syncLibrary(t.Context(), options{}, source, dir, &out, &out))
	data, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(data)
	must(t, err)
	path := trackPath(db.Tracks[len(db.Tracks)-1])
	must(t, dir.Remove(path))
	out.Reset()
	err = syncLibrary(t.Context(), options{}, source, dir, &out, &out)
	if !errors.Is(err, errTracksFailed) || !strings.Contains(out.String(), path) || !strings.Contains(out.String(), "Added 0, skipped 1, failed 1") {
		t.Fatalf("err=%v out=%q", err, out.String())
	}
	must(t, verifyFile(dir, databasePath, data))
}

func TestScanSkipsDeviceAndSymlinks(t *testing.T) {
	source := testMusic(t)
	must(t, source.Mkdir("iPod", 0700))
	device, err := source.OpenRoot("iPod")
	must(t, err)
	defer device.Close()
	data, err := source.ReadFile("Artist - Пісня.mp3")
	must(t, err)
	must(t, device.WriteFile("Existing.mp3", data, 0600))
	if err := source.Symlink("iPod/Existing.mp3", "link.mp3"); err != nil {
		t.Log(err)
	}
	p, err := scan(t.Context(), source, device, nil, func(string, error) {})
	must(t, err)
	if len(p.songs) != 2 || p.skipped != 0 || p.failed != 1 {
		t.Fatal("scanned the destination or a symlink")
	}
}

func TestNoNewMusic(t *testing.T) {
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newDevice(t)
	original, err := load(dir)
	must(t, err)
	var out bytes.Buffer
	must(t, syncLibrary(t.Context(), options{}, source, dir, &out, &out))
	if !strings.Contains(out.String(), "0, skipped 0, failed 0") {
		t.Fatal(out.String())
	}
	must(t, verifyFile(dir, databasePath, original))
}

func TestSymlinkDatabase(t *testing.T) {
	dir := newDevice(t)
	must(t, dir.Rename(databasePath, databasePath+".original"))
	if err := dir.Symlink("iTunesDB.original", databasePath); err != nil {
		t.Skip(err)
	}
	if _, err := load(dir); err == nil {
		t.Fatal("accepted linked database")
	}
}
