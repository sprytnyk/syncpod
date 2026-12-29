package repository

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"syncpod/internal/service"
)

func backupName(data []byte) string {
	name, _ := backupPaths(data, nil)
	return name
}

func TestNoOpCleansOnlySyncpodTemps(t *testing.T) {
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newDevice(t)
	must(t, dir.Mkdir(syncpodDir, 0700))
	original, err := load(dir)
	must(t, err)
	stale := map[string][]byte{
		backupName([]byte("older database")) + "." + rand.Text() + ".tmp": []byte("damaged"),
		databaseBase + "." + rand.Text() + ".tmp":                         nil,
		databaseBase + "." + rand.Text() + ".tmp":                         []byte("invalid header"),
		cachePath + "." + rand.Text() + ".tmp":                            nil,
		stagedSongBase + "." + rand.Text() + ".tmp":                       testMP3Frames(100),
	}
	keep := map[string][]byte{
		backupName(original):         original,
		databaseBase + ".manual.tmp": original,
		databaseBase + ".0123456789abcdeg.bak." + rand.Text() + ".tmp": nil,
		cachePath + ".manual.tmp":                                      []byte("unrelated"),
		stagedSongBase + ".manual.tmp":                                 []byte("other"),
		syncpodDir + "/notes.tmp":                                      []byte("notes"),
		databasePath + "." + rand.Text() + ".tmp":                      original,
	}
	for _, files := range []map[string][]byte{stale, keep} {
		for path, data := range files {
			must(t, dir.WriteFile(path, data, 0600))
		}
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	for path, data := range stale {
		must(t, verifyFile(dir, path, data))
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	for path := range stale {
		if _, err := dir.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("temporary file left behind: %s", path)
		}
	}
	for path, data := range keep {
		must(t, verifyFile(dir, path, data))
	}
	must(t, verifyFile(dir, databasePath, original))
}

func TestCleanupPreservesSymlinksAndDirectories(t *testing.T) {
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newDevice(t)
	must(t, dir.Mkdir(syncpodDir, 0700))
	link := databaseBase + "." + rand.Text() + ".tmp"
	subdir := stagedSongBase + "." + rand.Text() + ".tmp"
	must(t, dir.Mkdir(subdir, 0700))
	if err := dir.Symlink("../iTunes/iTunesDB", link); err != nil {
		t.Skip(err)
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	for _, path := range []string{link, subdir} {
		if _, err := dir.Lstat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSyncRejectsLinkedSyncpodDirectory(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	if err := dir.Symlink("Music/F00", syncpodDir); err != nil {
		t.Skip(err)
	}
	original, err := dir.ReadFile(databasePath)
	must(t, err)
	path := musicDir + "/F00/syncpod.mp3." + rand.Text() + ".tmp"
	must(t, dir.WriteFile(path, []byte("existing"), 0600))
	if runSync(t, source, dir, io.Discard, io.Discard) == 0 {
		t.Fatal("accepted linked syncpod directory")
	}
	must(t, verifyFile(dir, path, []byte("existing")))
	must(t, verifyFile(dir, databasePath, original))
}

func assertRejectedBeforeScan(t *testing.T, source, dir *os.Root, want string) {
	t.Helper()
	for _, flags := range [][]string{{"--verbose", "--dry-run"}, {"--verbose"}} {
		var out, stderr bytes.Buffer
		code := runSync(t, source, dir, &out, &stderr, flags...)
		if code != 1 || out.String() != "Checking iPod database...\n" || !strings.Contains(stderr.String(), want) {
			t.Fatalf("flags %v: exit %d, stdout %q, stderr %q", flags, code, out.String(), stderr.String())
		}
	}
}

func TestInvalidDatabasePreventsCleanup(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	backup, err := backupDatabase(dir, original, nil)
	must(t, err)
	temp := stagedSongBase + "." + rand.Text() + ".tmp"
	must(t, dir.WriteFile(temp, []byte("unfinished"), 0600))
	must(t, dir.WriteFile(databasePath, original[:20], 0600))
	assertRejectedBeforeScan(t, source, dir, "invalid iTunesDB header or size")
	must(t, verifyFile(dir, databasePath, original[:20]))
	must(t, verifyFile(dir, backup, original))
	must(t, verifyFile(dir, temp, []byte("unfinished")))
	files, err := fs.ReadDir(dir.FS(), syncpodDir)
	must(t, err)
	if len(files) != 2 {
		t.Fatalf("unexpected files after rejected sync: %v", files)
	}
}

func TestInterruptedBackup(t *testing.T) {
	for _, mode := range []string{"partial", "empty", "staged", "complete", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			original, err := load(dir)
			must(t, err)
			must(t, dir.Mkdir(syncpodDir, 0700))
			name := backupName(original)
			path := name + "." + rand.Text() + ".tmp"
			data := original[:len(original)/2]
			switch mode {
			case "partial":
				path = name
			case "empty":
				data = nil
			case "complete":
				data = original
			case "conflict":
				path = name + ".tmp"
				data = []byte("unrelated")
			}
			must(t, dir.WriteFile(path, data, 0600))
			mustSync(t, source, dir, io.Discard, io.Discard, "-n")
			must(t, verifyFile(dir, path, data))
			mustSync(t, source, dir, io.Discard, io.Discard)
			must(t, verifyFile(dir, name, original))
			if mode == "conflict" {
				must(t, verifyFile(dir, path, data))
				return
			}
			temps, err := fs.Glob(dir.FS(), name+"*.tmp")
			must(t, err)
			if len(temps) != 0 {
				t.Fatalf("unexpected temporary backups: %v", temps)
			}
		})
	}
}

func TestDamagedCatalogPreventsScan(t *testing.T) {
	for name, device := range map[string]func(*testing.T) *os.Root{"video": newDevice, "shuffle": newShuffle} {
		t.Run(name, func(t *testing.T) {
			source, dir := testMusic(t), device(t)
			mustSync(t, source, dir, io.Discard, io.Discard)
			data, err := load(dir)
			must(t, err)
			if name == "shuffle" {
				files, err := fs.Glob(dir.FS(), playbackBase+".*.bak")
				must(t, err)
				if len(files) != 1 {
					t.Fatalf("unexpected backups %v", files)
				}
				must(t, dir.Remove(files[0]))
			}
			album := bytes.Index(data, []byte("mhia"))
			if album < 0 {
				t.Fatal("missing album in fixture")
			}
			binary.LittleEndian.PutUint32(data[album+12:], 0)
			must(t, dir.WriteFile(databasePath, data, 0600))
			temp := databaseBase + "." + rand.Text() + ".tmp"
			must(t, dir.WriteFile(temp, nil, 0600))
			assertRejectedBeforeScan(t, source, dir, "invalid artist or album")
			must(t, verifyFile(dir, databasePath, data))
			must(t, verifyFile(dir, temp, nil))
		})
	}
}

func TestDamagedPlaylistKeepsBackup(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	_, err = backupDatabase(dir, original, nil)
	must(t, err)
	damaged := bytes.Clone(original)
	entry := bytes.LastIndex(damaged, []byte("mhip"))
	if entry < 0 || binary.LittleEndian.Uint32(damaged[entry+24:]) != 54 {
		t.Fatal("missing regular playlist entry in fixture")
	}
	binary.LittleEndian.PutUint32(damaged[entry+24:], 55)
	must(t, dir.WriteFile(databasePath, damaged, 0600))
	assertRejectedBeforeScan(t, source, dir, "playlist references a missing track")
	must(t, verifyFile(dir, databasePath, damaged))
	must(t, verifyFile(dir, backupName(original), original))
	if _, err := dir.Stat(backupName(damaged)); !os.IsNotExist(err) {
		t.Fatalf("unexpected backup for damaged library: %v", err)
	}
	files, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
	must(t, err)
	if len(files) != 0 {
		t.Fatalf("copied music to a damaged library: %v", files)
	}
}

func TestMissingTrackAcrossSourceDirectories(t *testing.T) {
	source, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	before, err := load(dir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	lib := loadLibrary(t, source, dir)
	missing := trackPath(lib.db.Tracks[0])
	data, err := dir.ReadFile(missing)
	must(t, err)
	must(t, dir.Remove(missing))
	must(t, source.WriteFile("Another.mp3", testMP3Frames(120), 0600))
	if code := runSync(t, source, dir, io.Discard, io.Discard); code != 1 {
		t.Fatalf("expected missing track, got exit code %d", code)
	}
	album, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer album.Close()
	syncAlbum := func(frames int, want []byte) {
		t.Helper()
		must(t, album.WriteFile("Other.mp3", testMP3Frames(frames), 0600))
		mustSync(t, album, dir, io.Discard, io.Discard)
		backups, err := fs.Glob(dir.FS(), databaseBase+".*.bak")
		must(t, err)
		if len(backups) != 1 {
			t.Fatalf("unexpected backups: %v", backups)
		}
		must(t, verifyFile(dir, backupName(want), want))
	}
	syncAlbum(130, before)
	must(t, dir.Remove(cachePath))
	syncAlbum(131, before)
	must(t, dir.WriteFile(missing, data[:10], 0600))
	syncAlbum(132, before)
	must(t, dir.WriteFile(missing, data, 0600))
	latest, err := load(dir)
	must(t, err)
	syncAlbum(133, latest)
}

func TestBackupRetention(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	first, err := load(dir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	second, err := load(dir)
	must(t, err)
	if bytes.Equal(first, second) {
		t.Fatal("database did not change")
	}
	old := backupName(first)
	must(t, verifyFile(dir, old, first))
	data, err := source.ReadFile("Band - Two.MP3")
	must(t, err)
	data[100] = 1
	must(t, source.WriteFile("New.mp3", data, 0600))
	other := bytes.Clone(first)
	other[36] ^= 1
	unrelated := map[string][]byte{
		databaseBase + ".manual.bak":           first,
		databaseBase + ".0123456789abcdef.bak": first,
		backupName(other):                      other,
		backupName([]byte("not a database")):   []byte("not a database"),
	}
	for path, content := range unrelated {
		must(t, dir.WriteFile(path, content, 0600))
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	must(t, verifyFile(dir, old, first))
	latest := backupName(second)
	if _, err := dir.Stat(latest); !os.IsNotExist(err) {
		t.Fatal("preview created a backup")
	}
	must(t, dir.WriteFile(latest, []byte("other"), 0600))
	if runSync(t, source, dir, io.Discard, io.Discard) == 0 {
		t.Fatal("accepted a damaged backup")
	}
	must(t, verifyFile(dir, old, first))
	must(t, verifyFile(dir, latest, []byte("other")))
	must(t, dir.Remove(latest))
	mustSync(t, source, dir, io.Discard, io.Discard)
	if _, err := dir.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old backup still present")
	}
	must(t, verifyFile(dir, latest, second))
	for path, content := range unrelated {
		must(t, verifyFile(dir, path, content))
	}
	before, err := fs.ReadDir(dir.FS(), syncpodDir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	after, err := fs.ReadDir(dir.FS(), syncpodDir)
	must(t, err)
	if len(before) != len(after) {
		t.Fatal("no-op sync changed backup count")
	}
	must(t, verifyFile(dir, latest, second))
}

func TestPartialSyncPrunesOlderBackups(t *testing.T) {
	source, dir := testMusicWithBadMP3(t), newDevice(t)
	for i := range 5 {
		before, err := load(dir)
		must(t, err)
		data, err := source.ReadFile("Band - Two.MP3")
		must(t, err)
		data[100] = byte(i + 1)
		must(t, source.WriteFile("New.mp3", data, 0600))
		if code := runSync(t, source, dir, io.Discard, io.Discard); code != 1 {
			t.Fatalf("expected a partial failure, got exit code %d", code)
		}
		must(t, verifyFile(dir, backupName(before), before))
		backups, err := fs.Glob(dir.FS(), databaseBase+".*.bak")
		must(t, err)
		if len(backups) != 1 {
			t.Fatalf("sync %d left %d backups, want 1", i+1, len(backups))
		}
	}
}

func TestRestoreAndReuseMusic(t *testing.T) {
	for _, kind := range []string{"video", "shuffle"} {
		t.Run(kind, func(t *testing.T) {
			source, dir := clearTestDevice(t, kind == "shuffle")
			before, err := load(dir)
			must(t, err)
			var sd []byte
			if kind == "shuffle" {
				_, sd = readPair(t, dir)
			}
			backup, pair := backupPaths(before, sd)
			must(t, source.WriteFile("Third.mp3", testMP3Frames(130), 0600))
			mustSync(t, source, dir, io.Discard, io.Discard)
			data, err := load(dir)
			must(t, err)
			if kind == "shuffle" {
				album := bytes.Index(data, []byte("mhia"))
				if album < 0 {
					t.Fatal("missing album")
				}
				binary.LittleEndian.PutUint32(data[album+12:], 0)
			} else {
				data = data[:244]
			}
			must(t, dir.WriteFile(databasePath, data, 0600))
			var out bytes.Buffer
			mustSync(t, source, dir, &out, io.Discard, "-n", "--verbose")
			if !strings.Contains(out.String(), "Would restore iPod database") || !strings.Contains(out.String(), "Would reuse Third.mp3") {
				t.Fatal(out.String())
			}
			must(t, verifyFile(dir, databasePath, data))
			out.Reset()
			mustSync(t, source, dir, &out, io.Discard)
			if !strings.Contains(out.String(), "Restored iPod database") || !strings.Contains(out.String(), "Reused 1/1") || !strings.Contains(out.String(), "Added 1 track, skipped 2 duplicates.") {
				t.Fatal(out.String())
			}
			must(t, verifyFile(dir, backup, before))
			if pair != "" {
				must(t, verifyFile(dir, pair, sd))
				readPair(t, dir)
			}
			out.Reset()
			mustSync(t, source, dir, &out, io.Discard)
			if strings.Contains(out.String(), "Restored") || !strings.Contains(out.String(), "No new tracks. Skipped 3 duplicates.") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestRecoveryAfterMissingTrackReturns(t *testing.T) {
	for _, kind := range []string{"video", "shuffle"} {
		t.Run(kind, func(t *testing.T) {
			source, dir := clearTestDevice(t, kind == "shuffle")
			must(t, source.WriteFile("Third.mp3", testMP3Frames(130), 0600))
			mustSync(t, source, dir, io.Discard, io.Discard)
			backends := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
			lib, err := backends.openBackend(source, dir)
			must(t, err)
			missing := lib.Tracks()[2].Path
			data, err := dir.ReadFile(missing)
			must(t, err)
			must(t, dir.Remove(missing))
			must(t, source.WriteFile("Fourth.mp3", testMP3Frames(140), 0600))
			if runSync(t, source, dir, io.Discard, io.Discard) != 1 {
				t.Fatal("expected missing track")
			}
			for _, base := range []string{databaseBase, playbackBase} {
				files, err := fs.Glob(dir.FS(), base+".*.bak")
				must(t, err)
				if base == playbackBase && kind == "video" {
					continue
				}
				if len(files) != 1 {
					t.Fatalf("expected one backup of %s, got %v", base, files)
				}
			}
			must(t, dir.WriteFile(missing, data, 0600))
			raw, err := load(dir)
			must(t, err)
			must(t, dir.WriteFile(databasePath, raw[:244], 0600))
			var out bytes.Buffer
			mustSync(t, source, dir, &out, io.Discard, "--verify")
			if !strings.Contains(out.String(), "Reused 2/2") || !strings.Contains(out.String(), "Added 2 tracks, skipped 2 duplicates.") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestInterruptedSecondShuffleSync(t *testing.T) {
	source, dir := clearTestDevice(t, true)
	db, sd := readPair(t, dir)
	backend, err := OpenShuffle(source, dir)
	must(t, err)
	must(t, source.WriteFile("Third.mp3", testMP3Frames(125), 0600))
	song, err := metadata(source, "Third.mp3")
	must(t, err)
	p, err := backend.(*itunesLibrary).newInstallation([]service.Song{song})
	must(t, err)
	_, err = p.install(t.Context(), false, func(service.Action, int) error { return io.ErrClosedPipe })
	if err == nil {
		t.Fatal("expected interrupted transfer")
	}
	backups, err := fs.Glob(dir.FS(), syncpodDir+"/*.bak")
	must(t, err)
	if len(backups) != 2 {
		t.Fatalf("ambiguous backup pairs %v", backups)
	}
	must(t, source.Remove("Third.mp3"))
	for _, mode := range []string{"metadata only", "truncated playback"} {
		if mode == "metadata only" {
			must(t, dir.WriteFile(databasePath, p.updated, 0600))
		} else {
			must(t, dir.WriteFile(playbackPath, sd[:64], 0600))
		}
		var out bytes.Buffer
		mustSync(t, source, dir, &out, io.Discard)
		if !strings.Contains(out.String(), "Restored iPod database") {
			t.Fatal(out.String())
		}
		checkPair(t, dir, db, sd)
	}
}

func TestRestoreRejectsUncertainLibrary(t *testing.T) {
	for _, mode := range []string{"ambiguous", "different library", "protected", "unsupported", "pending clear", "mismatched backup", "missing music"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := clearTestDevice(t, true)
			db, sd := readPair(t, dir)
			backups, err := fs.Glob(dir.FS(), playbackBase+".*.bak")
			must(t, err)
			if len(backups) != 1 {
				t.Fatalf("unexpected playback backups %v", backups)
			}
			want := "invalid iTunesDB header or size"
			switch mode {
			case "ambiguous":
				_, err = backupDatabase(dir, db, sd)
				must(t, err)
				want = "multiple matching"
			case "different library":
				db[24] ^= 1
			case "protected":
				db[88] = 1
			case "unsupported":
				db[16]++
			case "pending clear":
				must(t, dir.WriteFile(clearPending, nil, 0600))
				want = "syncpod clear IPOD"
			case "mismatched backup":
				must(t, dir.WriteFile(backups[0], sd, 0600))
			case "missing music":
				lib, err := OpenShuffle(source, dir)
				must(t, err)
				_, err = lib.(*itunesLibrary).backup(false)
				must(t, err)
				must(t, dir.Remove(lib.Tracks()[0].Path))
			}
			must(t, dir.WriteFile(databasePath, db[:244], 0600))
			assertRejectedBeforeScan(t, source, dir, want)
			checkPair(t, dir, db[:244], sd)
		})
	}
}

func TestRecoveryRechecksFiles(t *testing.T) {
	for _, mode := range []string{"database", "playback", "backup", "track", "pending clear"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := clearTestDevice(t, true)
			lib, err := OpenShuffle(source, dir)
			must(t, err)
			backup, err := lib.(*itunesLibrary).backup(false)
			must(t, err)
			db, sd := readPair(t, dir)
			db = db[:244]
			must(t, dir.WriteFile(databasePath, db, 0600))
			lib, err = OpenShuffle(source, dir)
			must(t, err)
			switch mode {
			case "database":
				db[0]++
				must(t, dir.WriteFile(databasePath, db, 0600))
			case "playback":
				sd[0]++
				must(t, dir.WriteFile(playbackPath, sd, 0600))
			case "backup":
				must(t, dir.WriteFile(backup, nil, 0600))
			case "track":
				must(t, dir.Remove(lib.Tracks()[0].Path))
			case "pending clear":
				must(t, dir.WriteFile(clearPending, nil, 0600))
			}
			if _, err := lib.Recover(t.Context(), false); err == nil {
				t.Fatal("overwrote changed files")
			}
			checkPair(t, dir, db, sd)
			assertNoStaging(t, dir)
		})
	}
}
