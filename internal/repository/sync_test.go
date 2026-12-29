package repository

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"syncpod/internal/controller"
	"syncpod/internal/itunesdb"
	"syncpod/internal/music"
	"syncpod/internal/service"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testMP3Frames(count int) []byte {
	frame := make([]byte, 417)
	copy(frame, []byte{0xff, 0xfb, 0x90, 0})
	return bytes.Repeat(frame, count)
}

func testID3v1(year string) []byte {
	tag := make([]byte, 128)
	copy(tag, "TAG")
	copy(tag[93:97], year)
	return tag
}

func testMusic(t *testing.T) *os.Root {
	t.Helper()
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { source.Close() })
	must(t, source.WriteFile("Artist - Пісня.mp3", testMP3Frames(100), 0600))
	must(t, source.WriteFile("Band - Two.MP3", testMP3Frames(110), 0600))
	return source
}

func testMusicWithBadMP3(t *testing.T) *os.Root {
	t.Helper()
	source := testMusic(t)
	must(t, source.WriteFile("bad.mp3", []byte("invalid"), 0600))
	return source
}

func newDevice(t *testing.T) *os.Root {
	return deviceWithDatabase(t, "playlist.itdb")
}

func deviceWithDatabase(t *testing.T, fixture string) *os.Root {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("TMP", tmp)
	dir, err := os.OpenRoot(t.TempDir())
	must(t, err)
	t.Cleanup(func() { dir.Close() })
	must(t, dir.MkdirAll(itunesDir, 0700))
	must(t, dir.MkdirAll(musicDir+"/F00", 0700))
	data, err := os.ReadFile("../itunesdb/testdata/" + fixture)
	must(t, err)
	must(t, dir.WriteFile(databasePath, data, 0600))
	return dir
}

func (b Backends) openTest(source, mount string, checking func() error) (service.Repository, error) {
	return b.open(source, mount, os.OpenRoot, checking)
}

func loadLibrary(t *testing.T, source, dir *os.Root) *itunesLibrary {
	t.Helper()
	backend, err := OpenITunesDB(source, dir)
	must(t, err)
	return backend.(*itunesLibrary)
}

func testCLI() *controller.Controller {
	backends := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
	return controller.New(service.New(backends.openTest), nil, "test")
}

func runSync(t *testing.T, source, dir *os.Root, out, stderr io.Writer, flags ...string) int {
	t.Helper()
	return testCLI().Run(t.Context(), append(flags, source.Name(), dir.Name()), nil, out, stderr)
}

func mustSync(t *testing.T, source, dir *os.Root, out, stderr io.Writer, flags ...string) {
	t.Helper()
	var diagnostics bytes.Buffer
	if code := runSync(t, source, dir, out, io.MultiWriter(stderr, &diagnostics), flags...); code != 0 {
		t.Fatalf("sync exited with %d: %s", code, diagnostics.String())
	}
}

func testInstallation(t *testing.T, source, dir *os.Root) *installation {
	t.Helper()
	lib := loadLibrary(t, source, dir)
	repo := repository{Backend: lib, source: source, dir: dir}
	var songs []service.Song
	paths, err := repo.SourcePaths(t.Context())
	must(t, err)
	for _, path := range paths {
		s, err := repo.ReadSource(path)
		must(t, err)
		songs = append(songs, s)
	}
	p, err := lib.newInstallation(songs)
	must(t, err)
	return p
}

type shortWriter struct{}

func (shortWriter) Write([]byte) (int, error) {
	return 3, io.ErrShortWrite
}

type brokenPipe struct{}

func (*brokenPipe) Write(data []byte) (int, error) {
	if bytes.Contains(data, []byte("1/2")) {
		return 0, io.ErrClosedPipe
	}
	return len(data), nil
}

func TestProgressFailureRollsBack(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	var stderr bytes.Buffer
	code := runSync(t, source, dir, &brokenPipe{}, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), io.ErrClosedPipe.Error()) {
		t.Fatalf("exit=%d stderr=%q", code, stderr.String())
	}
	must(t, verifyFile(dir, databasePath, original))
	must(t, verifyFile(dir, backupName(original), original))
	files, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
	must(t, err)
	if len(files) != 0 {
		t.Fatalf("incomplete copies left behind: %v", files)
	}
	if _, err := dir.Stat(cachePath); !os.IsNotExist(err) {
		t.Fatal("cache saved after rollback")
	}
}

func TestHashShortWrite(t *testing.T) {
	h := sha256.New()
	w := hashingWriter{shortWriter{}, h}
	n, err := w.Write([]byte("abcdef"))
	want := sha256.Sum256([]byte("abc"))
	if n != 3 || err != io.ErrShortWrite || !bytes.Equal(h.Sum(nil), want[:]) {
		t.Fatal("digest did not match the bytes written")
	}
}

func assertNoStaging(t *testing.T, dir *os.Root) {
	t.Helper()
	temps, err := fs.Glob(dir.FS(), syncpodDir+"/*.tmp")
	must(t, err)
	dirs, err := fs.Glob(dir.FS(), syncpodDir+"/songs.*")
	must(t, err)
	temps = append(temps, dirs...)
	if len(temps) != 0 {
		t.Fatalf("unexpected temporary files: %v", temps)
	}
}

func TestInterruptedInstall(t *testing.T) {
	for _, mode := range []string{"cancel", "collision", "bad backup", "source changed", "database changed", "broken pipe"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			original, err := load(dir)
			must(t, err)
			p := testInstallation(t, source, dir)
			targets := p.targets
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			existing := []byte("existing")
			switch mode {
			case "bad backup":
				backup, err := backupDatabase(dir, original, nil)
				must(t, err)
				must(t, dir.WriteFile(backup, existing, 0600))
			case "collision":
				must(t, dir.WriteFile(targets[1].Path, existing, 0600))
				other, err := loadLibrary(t, source, dir).newInstallation(p.songs)
				must(t, err)
				if other.targets[1].Path == targets[1].Path {
					t.Fatal("filename conflict")
				}
			case "source changed":
				must(t, source.WriteFile(p.songs[1].Source, existing, 0600))
			case "database changed":
				must(t, dir.WriteFile(databasePath, existing, 0600))
			}
			_, err = p.install(ctx, false, func(_ service.Action, i int) error {
				switch mode {
				case "broken pipe":
					return io.ErrClosedPipe
				case "cancel":
					cancel()
				}
				return nil
			})
			if err == nil {
				t.Fatal("expected failure")
			}
			assertNoStaging(t, dir)
			if mode == "database changed" {
				must(t, verifyFile(dir, databasePath, existing))
			} else {
				must(t, verifyFile(dir, databasePath, original))
			}
			if mode == "collision" {
				must(t, verifyFile(dir, targets[1].Path, existing))
			}
			if _, err = dir.Stat(targets[0].Path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("incomplete copy left behind")
			}
		})
	}
}

func TestRollbackPreservesChangedMusic(t *testing.T) {
	for _, mode := range []string{"replaced", "modified"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			p := testInstallation(t, source, dir)
			created, err := p.transfer(t.Context(), false, func(service.Action, int) error { return nil })
			must(t, err)
			file := created[0]
			if mode == "replaced" {
				must(t, dir.Remove(file.path))
			}
			existing := bytes.Repeat([]byte{1}, p.songs[0].Size)
			must(t, dir.WriteFile(file.path, existing, 0600))
			if err := file.remove(dir); err == nil {
				t.Fatal("removed changed music")
			}
			must(t, verifyFile(dir, file.path, existing))
		})
	}
}

type disconnectReader struct{ dir *os.Root }

func (r disconnectReader) Read([]byte) (int, error) {
	return 0, errors.Join(io.ErrUnexpectedEOF, r.dir.Close())
}

func TestRetryAfterPartialCopy(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("Band - Two.MP3"))
	p := testInstallation(t, source, dir)
	path := p.targets[0].Path
	data, err := source.ReadFile(p.songs[0].Source)
	must(t, err)
	partial := data[:len(data)/2]
	must(t, dir.Mkdir(syncpodDir, 0700))
	for range 2 {
		device, err := os.OpenRoot(dir.Name())
		must(t, err)
		reader := io.MultiReader(bytes.NewReader(partial), disconnectReader{device})
		if _, err := writeSong(device, stagedSongBase, reader, p.songs[0]); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("expected interrupted copy, got %v", err)
		}
		if _, err := dir.Lstat(path); !os.IsNotExist(err) {
			t.Fatal("partial copy published as an MP3")
		}
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	temps, err := fs.Glob(dir.FS(), stagedSongBase+".*.tmp")
	must(t, err)
	if len(temps) != 2 {
		t.Fatalf("expected two partial copies after preview, got %v", temps)
	}
	for _, tmp := range temps {
		must(t, verifyFile(dir, tmp, partial))
	}
	must(t, verifyFile(dir, databasePath, p.original))
	mustSync(t, source, dir, io.Discard, io.Discard, "--verify")
	mustSync(t, source, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, path, data))
	assertNoStaging(t, dir)
	files, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
	must(t, err)
	if len(files) != 1 {
		t.Fatalf("unexpected files after retry: %v", files)
	}
}

func TestRetryAfterDisconnect(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	for i := range 198 {
		must(t, source.WriteFile(fmt.Sprintf("Song %03d.mp3", i), testMP3Frames(120+i), 0600))
	}
	must(t, dir.Mkdir(musicDir+"/F01", 0700))
	location := dir.Name()
	original, err := load(dir)
	must(t, err)
	p := testInstallation(t, source, dir)
	targets := p.targets
	_, err = p.install(t.Context(), false, func(_ service.Action, i int) error {
		if i == 100 {
			must(t, dir.Close())
			return io.ErrClosedPipe
		}
		return nil
	})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected a disconnect, got %v", err)
	}
	dir, err = os.OpenRoot(location)
	must(t, err)
	defer dir.Close()
	must(t, verifyFile(dir, databasePath, original))
	files, err := fs.Glob(dir.FS(), musicDir+"/F*/*.MP3")
	must(t, err)
	temps, err := fs.Glob(dir.FS(), syncpodDir+"/songs.*/syncpod.mp3.*.tmp")
	must(t, err)
	if len(files) != 0 || len(temps) != 100 || len(targets) != 200 {
		t.Fatalf("interrupted with %d staged, %d published of %d", len(temps), len(files), len(targets))
	}
	path := targets[0].Path
	must(t, dir.Mkdir(musicDir+"/F02", 0700))
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard, "-n", "--verbose")
	if !strings.Contains(out.String(), "Would add "+p.songs[0].Source) || strings.Contains(out.String(), "Would reuse") {
		t.Fatal(out.String())
	}
	must(t, verifyFile(dir, databasePath, original))
	out.Reset()
	mustSync(t, source, dir, &out, io.Discard, "--verify")
	if strings.Contains(out.String(), "Reused ") || !strings.Contains(out.String(), "Copied 200/200") || !strings.Contains(out.String(), "Verified 200/200") {
		t.Fatal(out.String())
	}
	assertNoStaging(t, dir)
	data, err := load(dir)
	must(t, err)
	next, err := itunesdb.Parse(data)
	must(t, err)
	if len(next.Tracks) != len(p.tracks)+200 || trackPath(next.Tracks[len(p.tracks)]) != path {
		t.Fatal("did not register the new copies")
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, databasePath, data))
	files, err = fs.Glob(dir.FS(), musicDir+"/F*/*.MP3")
	must(t, err)
	if len(files) != 200 {
		t.Fatalf("retry left %d MP3s", len(files))
	}
}

func TestRetryFromAlbumDirectory(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Mkdir("Album", 0700))
	for _, name := range []string{"Artist - Пісня.mp3", "Band - Two.MP3"} {
		must(t, source.Rename(name, "Album/"+name))
	}
	p := testInstallation(t, source, dir)
	path := p.targets[0].Path
	data, err := source.ReadFile(p.songs[0].Source)
	must(t, err)
	must(t, dir.Mkdir(syncpodDir, 0700))
	staged, err := p.stageSongs(t.Context(), func(service.Action, int) error { return nil })
	must(t, err)
	must(t, publishNew(dir, staged[0].path, path))
	album, err := source.OpenRoot("Album")
	must(t, err)
	defer album.Close()
	var out bytes.Buffer
	mustSync(t, album, dir, &out, io.Discard, "--verify")
	assertNoStaging(t, dir)
	if !strings.Contains(out.String(), "Reused 1/2") || !strings.Contains(out.String(), "Copied 2/2") {
		t.Fatal(out.String())
	}
	lib := loadLibrary(t, album, dir)
	files, err := fs.Glob(dir.FS(), musicDir+"/F*/*.MP3")
	must(t, err)
	if len(files) != 2 || len(lib.db.Tracks) != 5 || trackPath(lib.db.Tracks[3]) != path {
		t.Fatalf("retry did not reuse %s, found %v", path, files)
	}
	must(t, verifyFile(dir, path, data))
}

func TestRetryPreservesExistingFiles(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	p := testInstallation(t, source, dir)
	first := p.targets
	intact, changed := first[0].Path, first[1].Path
	one, err := source.ReadFile(p.songs[0].Source)
	must(t, err)
	two, err := source.ReadFile(p.songs[1].Source)
	must(t, err)
	two[100]++
	must(t, dir.WriteFile(intact, one, 0600))
	must(t, dir.WriteFile(changed, two, 0600))
	p, err = loadLibrary(t, source, dir).newInstallation(p.songs)
	must(t, err)
	targets := p.targets
	if targets[0].Path != intact || targets[1].Path == changed {
		t.Fatal("failed to distinguish an intact copy from a changed one")
	}
	_, err = p.install(t.Context(), false, func(_ service.Action, i int) error {
		if i == 2 {
			return io.ErrClosedPipe
		}
		return nil
	})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected rollback, got %v", err)
	}
	must(t, verifyFile(dir, intact, one))
	must(t, verifyFile(dir, changed, two))
	must(t, verifyFile(dir, databasePath, original))
	if _, err := dir.Stat(targets[1].Path); !os.IsNotExist(err) {
		t.Fatal("new copy survived rollback")
	}
}

func TestDeviceChecks(t *testing.T) {
	dir := newDevice(t)
	source := testMusic(t)
	backends := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
	for _, mount := range []string{dir.Name(), dir.Name() + "/missing"} {
		if _, err := backends.Open(source.Name(), mount, nil); err == nil {
			t.Fatalf("accepted invalid mountpoint %q", mount)
		}
	}
	if _, err := backends.openTest(source.Name()+"/missing", dir.Name(), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected missing source, got %v", err)
	}
	must(t, dir.Remove(databasePath))
	if _, err := backends.openTest(source.Name(), dir.Name(), nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected missing database, got %v", err)
	}
	must(t, dir.WriteFile(databasePath, []byte("invalid"), 0600))
	if _, err := backends.openTest(source.Name(), dir.Name(), nil); err == nil {
		t.Fatal("invalid database accepted")
	}
	must(t, dir.WriteFile(itunesDir+"/iTunesCDB", nil, 0600))
	if _, err := load(dir); err == nil {
		t.Fatal("compressed database accepted")
	}
}

func TestSyncRejectsInvalidDirectories(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	must(t, dir.Rename(musicDir+"/F00", musicDir+"/Other"))
	must(t, dir.WriteFile(musicDir+"/F01", nil, 0600))
	for _, tc := range []struct {
		source *os.Root
		want   string
	}{
		{dir, "the source is the iPod mountpoint"},
		{source, "no iPod music directories found"},
	} {
		var stderr bytes.Buffer
		if code := runSync(t, tc.source, dir, io.Discard, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.want) {
			t.Fatalf("exit %d, expected %q, got %q", code, tc.want, stderr.String())
		}
		must(t, verifyFile(dir, databasePath, original))
		if _, err := dir.Stat(backupName(original)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected backup: %v", err)
		}
	}
}

func TestVariableBitrate(t *testing.T) {
	frames := make([]byte, 417+522)
	copy(frames, []byte{0xff, 0xfb, 0x90, 0})
	copy(frames[417:], []byte{0xff, 0xfb, 0xa0, 0})
	var s service.Song
	must(t, readAudio(&s, bufio.NewReader(bytes.NewReader(frames))))
	if !s.VBR || s.Bitrate != 144 || s.Audio != sha256.Sum256(frames) {
		t.Fatal(s)
	}
}

func TestTrailingTagDigests(t *testing.T) {
	source := testMusic(t)
	audio := testMP3Frames((64 << 10) / 417)
	data := append(audio, testID3v1("2021")...)
	must(t, source.WriteFile("Tagged.mp3", data, 0600))
	s, err := metadata(source, "Tagged.mp3")
	must(t, err)
	if s.Audio != sha256.Sum256(audio) {
		t.Fatal("audio digest included the trailing tag")
	}
	if s.Digest != sha256.Sum256(data) {
		t.Fatal("file digest missed part of the trailing tag")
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
		var m music.Tags
		readID3(&m, b, version, 0)
		if m.Title != "Пісня 2" || m.Artist != "Музика" || m.Number != 7 || m.Year != 2012 || m.Album != "Album" {
			t.Fatal(m)
		}
	}
	if textTag([]byte{1, 255, 254, 0x22, 4}) != "Т" {
		t.Fatal("bad UTF-16")
	}
}

var transferStats = regexp.MustCompile(` (?:<0\.1|[0-9]+(?:\.[0-9])?) MB/s [0-9hm]+s`)

func TestPreviewSyncAndRepeat(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusicWithBadMP3(t), newDevice(t)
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
		var out, stderr bytes.Buffer
		code := runSync(t, source, dir, &out, &stderr, args...)
		if code != 1 || !strings.Contains(out.String(), want) || !strings.Contains(stderr.String(), "bad.mp3") {
			t.Fatalf("exit=%d out=%q stderr=%q", code, out.String(), stderr.String())
		}
		return out.String()
	}
	out := sync([]string{"-n", "--verbose"}, "Dry run. Would add 2 tracks, skip 1 duplicate. 1 track failed.")
	if !strings.HasPrefix(out, "Checking iPod database...\n") || !strings.Contains(out, "\nScanning MP3s... 0/4 (0%)\n") {
		t.Fatal(out)
	}
	if strings.Contains(out, "Copied") || !strings.Contains(out, "Band/Album/Band - Two.MP3") || !strings.Contains(out, "Skipped Band/Artist - Пісня.mp3\n") {
		t.Fatal(out)
	}
	must(t, verifyFile(dir, databasePath, original))
	if _, err := dir.Lstat(syncpodDir); !os.IsNotExist(err) {
		t.Fatalf("preview created the syncpod directory: %v", err)
	}
	for name, want := range map[string]int{itunesDir: 1, musicDir + "/F00": 0} {
		files, err := fs.ReadDir(dir.FS(), name)
		must(t, err)
		if len(files) != want {
			t.Fatalf("preview changed %s", name)
		}
	}
	out = sync(nil, "Added 2 tracks, skipped 1 duplicate. 1 track failed.")
	summary, elapsed, ok := strings.Cut(out, "Total time: ")
	duration, err := time.ParseDuration(strings.TrimSpace(elapsed))
	if !ok || err != nil || duration <= 0 {
		t.Fatalf("invalid total time in %q", out)
	}
	if transferStats.ReplaceAllString(summary, " ...") != "Checking iPod database...\nScanning MP3s... 0/4 (0%)\nScanning MP3s... 4/4 (100%)\n"+
		"Copied 0/2\nCopied 1/2 ...\nCopied 2/2 ...\n"+
		"Finalizing tracks... 0/2 (0%)\nFinalizing tracks... 2/2 (100%)\n"+
		"Syncing music directories...\nUpdating iPod database...\nSaving track cache...\n"+
		"Added 2 tracks, skipped 1 duplicate. 1 track failed.\n" {
		t.Fatal(out)
	}
	backups, err := fs.Glob(dir.FS(), databaseBase+".*.bak")
	must(t, err)
	if len(backups) != 1 {
		t.Fatalf("unexpected backups: %v", backups)
	}
	must(t, verifyFile(dir, backups[0], original))
	for name, want := range map[string]int{"iPod_Control/iTunes": 1, "iPod_Control/syncpod": 2} {
		files, err := fs.ReadDir(dir.FS(), name)
		must(t, err)
		if len(files) != want {
			t.Fatalf("unexpected contents of %s: %v", name, files)
		}
	}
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
	if out = sync(nil, "Added 0 tracks, skipped 3 duplicates. 1 track failed."); strings.Contains(out, "Copied") ||
		strings.Contains(out, "Finalizing") || strings.Contains(out, "Saving track cache") {
		t.Fatal(out)
	}
	must(t, verifyFile(dir, databasePath, updated))
}

func TestVerboseProgress(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	var out bytes.Buffer
	mustSync(t, source, dir, &out, &out, "--verbose")
	progress := transferStats.ReplaceAllString(out.String(), " ...")
	for _, want := range []string{"Copied 0/2\n", "Copied 1/2 ... Artist - Пісня.mp3 to " + musicDir, "Copied 2/2 ... Band - Two.MP3 to " + musicDir} {
		if !strings.Contains(progress, want) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
}

func TestDistinctTracksWithMatchingMetadata(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("Band - Two.MP3"))
	name := "Artist - Пісня.mp3"
	data, err := source.ReadFile(name)
	must(t, err)
	for i, album := range []string{"live", "studio"} {
		must(t, source.Mkdir(album, 0700))
		data[100] = byte(i + 1)
		must(t, source.WriteFile(album+"/"+name, data, 0600))
		var out bytes.Buffer
		mustSync(t, source, dir, &out, &out)
		want := []string{"Added 2 tracks.", "Added 1 track, skipped 2 duplicates."}[i]
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestMissingDeviceTrack(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	var out bytes.Buffer
	mustSync(t, source, dir, &out, &out)
	data, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(data)
	must(t, err)
	path := trackPath(db.Tracks[len(db.Tracks)-1])
	must(t, dir.Remove(path))
	out.Reset()
	code := runSync(t, source, dir, &out, &out)
	if code != 1 || !strings.Contains(out.String(), path) || !strings.Contains(out.String(), "Added 0 tracks, skipped 1 duplicate. 1 track failed.") {
		t.Fatalf("exit=%d out=%q", code, out.String())
	}
	must(t, verifyFile(dir, databasePath, data))
}

func TestMissingTrackAfterRetag(t *testing.T) {
	source, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	before, err := load(dir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	lib := loadLibrary(t, source, dir)
	path := trackPath(lib.db.Tracks[0])
	data, err := dir.ReadFile(path)
	must(t, err)
	must(t, dir.Remove(path))
	must(t, source.WriteFile("Artist - Пісня.mp3", append(data, testID3v1("2025")...), 0600))
	must(t, source.WriteFile("New.mp3", testMP3Frames(120), 0600))
	var out, stderr bytes.Buffer
	code := runSync(t, source, dir, &out, &stderr, "--verify")
	if code != 1 || !strings.Contains(stderr.String(), path) || !strings.Contains(out.String(), "Added 1 track, skipped 1 duplicate. 1 track failed.") {
		t.Fatalf("exit=%d out=%q stderr=%q", code, out.String(), stderr.String())
	}
	must(t, verifyFile(dir, backupName(before), before))
	if _, err := dir.Lstat(backupName(lib.original)); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup of incomplete library: %v", err)
	}
	after := loadLibrary(t, source, dir)
	if len(after.db.Tracks) != len(lib.db.Tracks)+1 || after.db.Tracks[len(lib.db.Tracks)].Title != "New" {
		t.Fatal("expected only the unrelated track to be added")
	}
}

func TestMissingTrackWithAnotherMatchingRecording(t *testing.T) {
	source, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	must(t, source.Remove("Band - Two.MP3"))
	name := "Artist - Пісня.mp3"
	must(t, source.Mkdir("live", 0700))
	must(t, source.WriteFile("live/"+name, testMP3Frames(150), 0600))
	before, err := load(dir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	lib := loadLibrary(t, source, dir)
	missing := trackPath(lib.db.Tracks[0])
	must(t, dir.Remove(missing))
	must(t, source.Remove(name))
	must(t, source.WriteFile("New.mp3", testMP3Frames(120), 0600))
	var out, stderr bytes.Buffer
	mustSync(t, source, dir, &out, &stderr)
	if !strings.Contains(stderr.String(), missing) || !strings.Contains(out.String(), "Added 1 track, skipped 1 duplicate.") {
		t.Fatalf("out=%q stderr=%q", out.String(), stderr.String())
	}
	must(t, verifyFile(dir, backupName(before), before))
}

func TestRenamedTrackAndMissingArtist(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("Band - Two.MP3"))
	must(t, source.Rename("Artist - Пісня.mp3", "a.mp3"))
	data, err := source.ReadFile("a.mp3")
	must(t, err)
	must(t, source.WriteFile("b.mp3", data, 0600))
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard, "-n")
	if !strings.Contains(out.String(), "Would add 1 track, skip 1 duplicate.") {
		t.Fatal("renamed source was not skipped")
	}
	must(t, dir.WriteFile(musicDir+"/F00/OLD.MP3", data, 0600))
	existing := itunesdb.Track{Path: ":iPod_Control:Music:F00:OLD.MP3", Tags: music.Tags{Title: "Original", Size: len(data)}}
	lib := loadLibrary(t, source, dir)
	data, err = lib.db.Update([]itunesdb.Track{existing})
	must(t, err)
	must(t, dir.WriteFile(databasePath, data, 0600))
	out.Reset()
	mustSync(t, source, dir, &out, io.Discard, "-n")
	if !strings.Contains(out.String(), "Would add 0 tracks, skip 2 duplicates.") {
		t.Fatal("missed identical device track without an artist")
	}
}

func TestAccentsAndSpacing(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newDevice(t)
	audio := testMP3Frames(100)
	write := func(name, artist, title string) {
		t.Helper()
		var tag []byte
		for id, value := range map[string]string{"TPE1": artist, "TIT2": title} {
			tag = append(tag, id...)
			tag = append(tag, 0, 0, 0, byte(len(value)+1), 0, 0, 3)
			tag = append(tag, value...)
		}
		header := []byte{'I', 'D', '3', 4, 0, 0, 0, 0, 0, byte(len(tag))}
		must(t, source.WriteFile(name, bytes.Join([][]byte{header, tag, audio}, nil), 0600))
	}
	write("a.mp3", "Björk", "Café  Noir")
	write("b.mp3", "BJORK", "Cafe\u0301\tNoir")
	mustSync(t, source, dir, io.Discard, io.Discard)
	first, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(first)
	must(t, err)
	if len(db.Tracks) != 4 || db.Tracks[3].Artist != "Björk" || db.Tracks[3].Title != "Café  Noir" {
		t.Fatal("expected one new track with its original spelling")
	}
	must(t, source.Remove("a.mp3"))
	write("b.mp3", "Bjo\u0308rk", "CAFE\u00a0NOIR")
	mustSync(t, source, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, databasePath, first))
	audio[100]++
	write("b.mp3", "Bjork", "Cafe Noir")
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard)
	if !strings.Contains(out.String(), "Added 1 track.") {
		t.Fatal("different recording skipped")
	}
}

func TestRetaggedSongAndReservedPath(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("Band - Two.MP3"))
	name := "Artist - Пісня.mp3"
	audio, err := source.ReadFile(name)
	must(t, err)
	syncTrack := func(title, year, trailingYear string) []itunesdb.Track {
		t.Helper()
		header := []byte("ID3\x04\x00\x00\x00\x00\x00\x1e")
		header = append(header, "TIT2\x00\x00\x00\x05\x00\x00\x03"+title...)
		header = append(header, "TDRC\x00\x00\x00\x05\x00\x00\x03"+year...)
		data := bytes.Join([][]byte{header, audio, testID3v1(trailingYear)}, nil)
		must(t, source.WriteFile(name, data, 0600))
		mustSync(t, source, dir, io.Discard, io.Discard)
		data, err := load(dir)
		must(t, err)
		db, err := itunesdb.Parse(data)
		must(t, err)
		return db.Tracks
	}
	first := syncTrack("Song", "2020", "2020")
	if tracks := syncTrack("Song", "2021", "2020"); len(tracks) != len(first) {
		t.Fatal("changing the ID3v2 year duplicated the song")
	}
	if tracks := syncTrack("Song", "2021", "2021"); len(tracks) != len(first) {
		t.Fatal("changing both years duplicated the song")
	}
	old := first[len(first)-1]
	must(t, dir.Remove(trackPath(old)))
	tracks := syncTrack("Next", "2021", "2021")
	if len(tracks) != len(first)+1 || strings.EqualFold(tracks[len(first)].Path, old.Path) {
		t.Fatal("reused the path of a missing track")
	}
}

func TestScanSkipsDeviceAndSymlinks(t *testing.T) {
	source := testMusicWithBadMP3(t)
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
	lib := repository{source: source, dir: device}
	paths, err := lib.SourcePaths(t.Context())
	must(t, err)
	if !slices.Equal(paths, []string{"Artist - Пісня.mp3", "Band - Two.MP3", "bad.mp3"}) {
		t.Fatalf("unexpected source paths %q", paths)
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
	mustSync(t, source, dir, &out, &out)
	if !strings.Contains(out.String(), "No MP3s found.\nNo new tracks.") {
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
