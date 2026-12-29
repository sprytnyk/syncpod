package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func TestBackupRefusesAmbiguousRecovery(t *testing.T) {
	dir := deviceWithDatabase(t, "empty.itdb")
	lib := loadLibrary(t, nil, dir)
	first, err := backupDatabase(dir, lib.original, nil)
	must(t, err)
	renamed, err := lib.db.Rename("Blue")
	must(t, err)
	second, err := backupDatabase(dir, renamed, nil)
	must(t, err)
	missing := itunesdb.Track{Path: ":iPod_Control:Music:F00:missing.MP3"}
	current, err := lib.db.Update([]itunesdb.Track{missing})
	must(t, err)
	must(t, dir.WriteFile(databasePath, current, 0600))
	if _, err := loadLibrary(t, nil, dir).backup(false); err == nil || !strings.Contains(err.Error(), "multiple matching") {
		t.Fatalf("expected ambiguous backups: %v", err)
	}
	must(t, verifyFile(dir, databasePath, current))
	must(t, verifyFile(dir, first, lib.original))
	must(t, verifyFile(dir, second, renamed))
}

func TestClearResumeRejectsChangedFiles(t *testing.T) {
	_, dir := clearTestDevice(t, false)
	art := testArtwork()
	must(t, dir.MkdirAll(path.Dir(artworkPath), 0700))
	must(t, dir.WriteFile(artworkPath, art, 0600))
	lib := loadLibrary(t, nil, dir)
	c := newCleanup(lib)
	must(t, c.prepare(t.Context()))
	must(t, c.save())
	track := lib.tracks[0].Path
	song, err := dir.ReadFile(track)
	must(t, err)
	backup := syncpodDir + "/ArtworkDB" + backupSuffix(art)
	reject := func(want string) {
		t.Helper()
		if _, err := lib.PrepareClear(t.Context()); err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q, got %v", want, err)
		}
		must(t, verifyFile(dir, databasePath, lib.original))
		must(t, verifyFile(dir, track, song))
	}
	must(t, dir.WriteFile(backup, []byte("damaged"), 0600))
	reject("changed backup")
	must(t, dir.WriteFile(backup, art, 0600))
	must(t, dir.WriteFile(artworkPath, []byte("new artwork"), 0600))
	reject("changed file during cleanup")
	must(t, dir.WriteFile(artworkPath, art, 0600))
	writeJournal := func() {
		t.Helper()
		data, err := json.Marshal(c.journal)
		must(t, err)
		must(t, dir.WriteFile(clearPending, data, 0600))
	}
	c.journal.Sidecars[artworkPath] = "/../other"
	writeJournal()
	reject("invalid backup name")
	c.journal.Sidecars[artworkPath] = backupSuffix(art)
	delete(c.journal.Files, track)
	writeJournal()
	reject("file changed since cleanup")
	c.journal.Backup = "unknown"
	writeJournal()
	reject("does not match")
	must(t, dir.WriteFile(clearPending, c.pending, 0600))
	clearCLI(t, dir, confirm(dir), 0)
	if _, err := dir.Stat(track); !os.IsNotExist(err) {
		t.Fatalf("resume left track behind: %v", err)
	}
}

func TestClearRechecksBeforeWriting(t *testing.T) {
	_, dir := clearTestDevice(t, false)
	lib := loadLibrary(t, nil, dir)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := lib.PrepareClear(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preview: %v", err)
	}
	must(t, dir.MkdirAll(path.Dir(artworkPath), 0700))
	must(t, dir.WriteFile(artworkPath, testArtwork(), 0600))
	plan, err := lib.PrepareClear(t.Context())
	must(t, err)
	if _, err := plan.Apply(ctx, ignoreProgress); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled cleanup: %v", err)
	}
	renamed, err := lib.db.Rename("Blue")
	must(t, err)
	must(t, dir.WriteFile(databasePath, renamed, 0600))
	if _, err := plan.Apply(t.Context(), ignoreProgress); err == nil {
		t.Fatal("overwrote a changed database")
	}
	must(t, verifyFile(dir, databasePath, renamed))
	must(t, dir.WriteFile(databasePath, lib.original, 0600))
	conflict := []byte("another cleanup")
	must(t, dir.WriteFile(clearPending, conflict, 0600))
	if _, err := plan.Apply(t.Context(), ignoreProgress); err == nil || !strings.Contains(err.Error(), "unexpected pending cleanup") {
		t.Fatalf("ignored conflicting cleanup: %v", err)
	}
	must(t, verifyFile(dir, clearPending, conflict))
	must(t, dir.Remove(clearPending))
	must(t, dir.WriteFile(artworkPath, []byte("replacement"), 0600))
	if _, err := plan.Apply(t.Context(), ignoreProgress); err == nil {
		t.Fatal("overwrote changed artwork")
	}
	must(t, verifyFile(dir, artworkPath, []byte("replacement")))
	must(t, verifyFile(dir, databasePath, lib.original))
	if _, err := dir.Stat(clearPending); !os.IsNotExist(err) {
		t.Fatalf("started cleanup: %v", err)
	}
}

func TestInterruptedClearRetainsJournal(t *testing.T) {
	_, dir := clearTestDevice(t, false)
	lib := loadLibrary(t, nil, dir)
	c := newCleanup(lib)
	must(t, c.prepare(t.Context()))
	must(t, c.save())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.finish(ctx, ignoreProgress); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled database replacement: %v", err)
	}
	must(t, verifyFile(dir, databasePath, lib.original))
	must(t, verifyFile(dir, clearPending, c.pending))
	track := lib.tracks[0].Path
	replacement := []byte("other song")
	must(t, dir.WriteFile(track, replacement, 0600))
	if err := c.finish(t.Context(), ignoreProgress); err == nil || !strings.Contains(err.Error(), "file changed before cleanup") {
		t.Fatalf("ignored replacement during cleanup: %v", err)
	}
	must(t, verifyFile(dir, databasePath, c.change.updated))
	must(t, verifyFile(dir, clearPending, c.pending))
	must(t, verifyFile(dir, track, replacement))
}

func TestPreferenceRollback(t *testing.T) {
	dir := newDevice(t)
	must(t, ensureSyncpodDir(dir))
	u := preferenceUpdate{name: "iTunesPrefs", original: []byte("original"), updated: []byte("updated")}
	target := itunesDir + "/" + u.name
	must(t, dir.WriteFile(target, u.updated, 0600))
	must(t, u.restore(dir))
	must(t, verifyFile(dir, target, u.original))
	other := []byte("changed")
	must(t, dir.WriteFile(target, other, 0600))
	if err := u.restore(dir); err == nil {
		t.Fatal("rollback overwrote another writer's changes")
	}
	must(t, verifyFile(dir, target, other))
	assertNoStaging(t, dir)
}

func TestPreferenceBackupConflict(t *testing.T) {
	dir := newDevice(t)
	raw := make([]byte, 236)
	copy(raw, "frpd")
	plist := preferencePlist(raw)
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", raw, 0600))
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", plist, 0600))
	lib := loadLibrary(t, nil, dir)
	change := service.SettingsChange{Preferences: service.Preferences{DiskUse: service.On}}
	plan, err := lib.PrepareSettings(t.Context(), change)
	must(t, err)
	must(t, ensureSyncpodDir(dir))
	backup := syncpodDir + "/iTunesPrefs.plist" + backupSuffix(raw, plist)
	other := bytes.Repeat([]byte{'x'}, len(plist))
	must(t, dir.WriteFile(backup, other, 0600))
	if _, err := plan.SavePreferences(t.Context()); err == nil || !strings.Contains(err.Error(), "back up iTunesPrefs.plist") {
		t.Fatalf("ignored conflicting backup: %v", err)
	}
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", raw))
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs.plist", plist))
	must(t, verifyFile(dir, backup, other))
	assertNoStaging(t, dir)
}
