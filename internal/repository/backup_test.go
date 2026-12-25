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
)

func TestNoOpCleansOnlySyncpodTemps(t *testing.T) {
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newDevice(t)
	must(t, dir.Mkdir(songTempDir, 0700))
	original, err := load(dir)
	must(t, err)
	partial := bytes.Clone(original[:len(original)/2])
	partial[8] ^= 1
	other := bytes.Clone(original)
	other[36] ^= 1
	stale := map[string][]byte{
		backupName(original) + ".tmp":                   original[:len(original)/2],
		databasePath + "." + rand.Text() + ".tmp":       partial,
		cachePath + "." + rand.Text() + ".tmp":          []byte(cacheHeader + "partial"),
		legacySongTempBase + "." + rand.Text() + ".tmp": nil,
		stagedSongBase + "." + rand.Text() + ".tmp":     testMP3Frames(100),
	}
	keep := map[string][]byte{
		databasePath + ".manual.tmp":              original,
		databasePath + "." + rand.Text() + ".tmp": other,
		cachePath + "." + rand.Text() + ".tmp":    []byte("unrelated"),
		legacySongTempBase + ".manual.tmp":        []byte("other"),
		backupName(other) + ".tmp":                other,
		itunesDir + "/notes.tmp":                  []byte("notes"),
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
	assertNoStaging(t, dir)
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

func TestStagingCleanupPreservesUnrelatedFiles(t *testing.T) {
	dir := newDevice(t)
	must(t, dir.Mkdir(songTempDir, 0700))
	other := songTempDir + "/notes.txt"
	must(t, dir.WriteFile(other, []byte("notes"), 0600))
	temp := stagedSongBase + "." + rand.Text() + ".tmp"
	must(t, dir.WriteFile(temp, []byte("partial"), 0600))
	if err := cleanSongTemps(dir); err == nil {
		t.Fatal("expected a warning about the unexpected file")
	}
	must(t, verifyFile(dir, other, []byte("notes")))
	if _, err := dir.Stat(temp); !os.IsNotExist(err) {
		t.Fatal("temporary file survived cleanup")
	}
}

func TestStagingCleanupRejectsSymlink(t *testing.T) {
	dir := newDevice(t)
	if err := dir.Symlink("Music/F00", songTempDir); err != nil {
		t.Skip(err)
	}
	path := musicDir + "/F00/syncpod.mp3." + rand.Text() + ".tmp"
	must(t, dir.WriteFile(path, []byte("existing"), 0600))
	if err := cleanSongTemps(dir); err == nil {
		t.Fatal("accepted linked staging directory")
	}
	must(t, verifyFile(dir, path, []byte("existing")))
}

func TestInterruptedBackup(t *testing.T) {
	for _, mode := range []string{"partial", "empty", "staged", "complete", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			must(t, source.Remove("bad.mp3"))
			original, err := load(dir)
			must(t, err)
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

func TestDamagedPlaylistKeepsBackup(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
	original, err := load(dir)
	must(t, err)
	_, err = backupDatabase(dir, original)
	must(t, err)
	damaged := bytes.Clone(original)
	entry := bytes.LastIndex(damaged, []byte("mhip"))
	if entry < 0 || binary.LittleEndian.Uint32(damaged[entry+24:]) != 54 {
		t.Fatal("missing regular playlist entry in fixture")
	}
	binary.LittleEndian.PutUint32(damaged[entry+24:], 55)
	must(t, dir.WriteFile(databasePath, damaged, 0600))
	var warnings bytes.Buffer
	mustSync(t, source, dir, io.Discard, &warnings)
	if !strings.Contains(warnings.String(), "playlist references a missing track") {
		t.Fatal(warnings.String())
	}
	must(t, verifyFile(dir, backupName(original), original))
	must(t, verifyFile(dir, backupName(damaged), damaged))
	lib, err := loadLibrary(source, dir)
	must(t, err)
	if lib.db.CheckPlaylistReferences() == nil {
		t.Fatal("new song acquired a missing playlist ID")
	}
	must(t, source.WriteFile("Next.mp3", testMP3Frames(120), 0600))
	mustSync(t, source, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, backupName(original), original))
}

func TestMissingTrackAcrossSourceDirectories(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
	before, err := os.ReadFile("../itunesdb/testdata/empty.itdb")
	must(t, err)
	must(t, dir.WriteFile(databasePath, before, 0600))
	mustSync(t, source, dir, io.Discard, io.Discard)
	lib, err := loadLibrary(source, dir)
	must(t, err)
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
	syncAlbum := func(frames, count int) {
		t.Helper()
		latest, err := load(dir)
		must(t, err)
		must(t, album.WriteFile("Other.mp3", testMP3Frames(frames), 0600))
		mustSync(t, album, dir, io.Discard, io.Discard)
		backups, err := fs.Glob(dir.FS(), databasePath+".*.bak")
		must(t, err)
		if len(backups) != count {
			t.Fatalf("found %d backups, want %d", len(backups), count)
		}
		must(t, verifyFile(dir, backupName(latest), latest))
		if count == 2 {
			must(t, verifyFile(dir, backupName(before), before))
		}
	}
	syncAlbum(130, 2)
	must(t, dir.Remove(cachePath))
	syncAlbum(131, 2)
	must(t, dir.WriteFile(missing, data[:10], 0600))
	syncAlbum(132, 2)
	must(t, dir.WriteFile(missing, data, 0600))
	syncAlbum(133, 1)
}

func TestBackupRetention(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, source.Remove("bad.mp3"))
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
		databasePath + ".manual.bak":           first,
		databasePath + ".0123456789abcdef.bak": first,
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
	before, err := fs.ReadDir(dir.FS(), itunesDir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	after, err := fs.ReadDir(dir.FS(), itunesDir)
	must(t, err)
	if len(before) != len(after) {
		t.Fatal("no-op sync changed backup count")
	}
	must(t, verifyFile(dir, latest, second))
}

func TestPartialSyncPrunesOlderBackups(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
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
		backups, err := fs.Glob(dir.FS(), databasePath+".*.bak")
		must(t, err)
		if len(backups) != 1 {
			t.Fatalf("sync %d left %d backups, want 1", i+1, len(backups))
		}
	}
}
