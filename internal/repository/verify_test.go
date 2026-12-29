package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"syncpod/internal/controller"
	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func TestInterruptedTransfer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action service.Action
		stopAt int
		want   error
	}{
		{"cancel during verification", service.Verified, 0, context.Canceled},
		{"cannot report start", service.Verified, 0, io.ErrClosedPipe},
		{"cannot report completion", service.Verified, 2, io.ErrClosedPipe},
		{"cancel after first rename", service.Finalizing, 1, context.Canceled},
		{"cannot report first rename", service.Finalizing, 1, io.ErrClosedPipe},
		{"cannot report directory sync", service.SyncingDirectories, 0, io.ErrClosedPipe},
		{"cannot report database update", service.UpdatingDatabase, 0, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source, dir := testMusic(t), newDevice(t)
			p := testInstallation(t, source, dir)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			_, err := p.install(ctx, true, func(action service.Action, done int) error {
				if action != tc.action || done != tc.stopAt {
					return nil
				}
				if tc.want == context.Canceled {
					cancel()
					return nil
				}
				return io.ErrClosedPipe
			})
			if !errors.Is(err, tc.want) {
				t.Fatalf("expected %v, got %v", tc.want, err)
			}
			assertNoStaging(t, dir)
			must(t, verifyFile(dir, databasePath, p.original))
			must(t, verifyFile(dir, backupName(p.original), p.original))
			for _, target := range p.targets {
				if _, err := dir.Stat(target.Path); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("unexpected published track %s: %v", target.Path, err)
				}
			}
		})
	}
}

func TestVerifyBeforeCommit(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, source.WriteFile("Long.mp3", testMP3Frames(1200), 0600))
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard, "-n", "--verify")
	if _, err := dir.Stat(cachePath); !os.IsNotExist(err) || strings.Contains(out.String(), "Verified") {
		t.Fatal("preview updated the cache or tried to verify copies")
	}
	out.Reset()
	mustSync(t, source, dir, &out, io.Discard, "--verify")
	progress := transferStats.ReplaceAllString(out.String(), " ...")
	if !strings.Contains(progress, "Copied 3/3 ...\nVerified 0/3") || !strings.Contains(progress, "Verified 3/3 ...\nFinalizing tracks... 0/3 (0%)") ||
		!strings.Contains(progress, "Saving track cache...\nAdded 3 tracks.\nTotal time: ") {
		t.Fatal(out.String())
	}
	data, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(data)
	must(t, err)
	if len(db.Tracks) != 6 {
		t.Fatal("missing new tracks")
	}
}

func TestCorruptCopyStopsCommit(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	p := testInstallation(t, source, dir)
	targets := p.targets
	_, err = p.install(t.Context(), true, func(action service.Action, i int) error {
		files, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
		must(t, err)
		if len(files) != 0 {
			t.Fatal("published music before verification finished")
		}
		if action != service.Verified || i != 1 {
			return nil
		}
		temps, err := fs.Glob(dir.FS(), stagedSongBase+".*.tmp")
		must(t, err)
		if len(temps) != len(targets) {
			t.Fatalf("expected the whole batch in staging, got %v", temps)
		}
		for _, path := range temps {
			info, err := dir.Stat(path)
			must(t, err)
			if info.Size() == int64(p.songs[1].Size) {
				return dir.WriteFile(path, make([]byte, info.Size()), 0600)
			}
		}
		t.Fatal("missing second temporary file")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") || !strings.Contains(err.Error(), p.songs[1].Source) {
		t.Fatalf("expected verification error, got %v", err)
	}
	must(t, verifyFile(dir, databasePath, original))
	must(t, verifyFile(dir, backupName(original), original))
	assertNoStaging(t, dir)
	for _, name := range []string{cachePath, targets[0].Path, targets[1].Path} {
		if _, err := dir.Stat(name); !os.IsNotExist(err) {
			t.Fatalf("left %s after verification failure", name)
		}
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "--verify")
	files, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
	must(t, err)
	if len(files) != len(targets) {
		t.Fatalf("unexpected MP3s after retry: %v", files)
	}
	for i, target := range targets {
		data, err := source.ReadFile(p.songs[i].Source)
		must(t, err)
		must(t, verifyFile(dir, target.Path, data))
	}
}

func TestReusedFileChangedBeforeCommit(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	p := testInstallation(t, source, dir)
	path := p.targets[0].Path
	data, err := source.ReadFile(p.songs[0].Source)
	must(t, err)
	must(t, dir.WriteFile(path, data, 0600))
	p, err = loadLibrary(t, source, dir).newInstallation(p.songs)
	must(t, err)
	data[100]++
	_, err = p.install(t.Context(), false, func(action service.Action, _ int) error {
		if action == service.Reused {
			must(t, dir.WriteFile(path, data, 0600))
			past := time.Now().Add(-time.Hour)
			return dir.Chtimes(path, past, past)
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "reused file changed: "+path) {
		t.Fatalf("expected a changed file error, got %v", err)
	}
	must(t, verifyFile(dir, databasePath, p.original))
	must(t, verifyFile(dir, path, data))
	if _, err := dir.Stat(p.targets[1].Path); !os.IsNotExist(err) {
		t.Fatal("new copy survived rollback")
	}
}

func TestCachedDeviceTracks(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	mustSync(t, source, dir, io.Discard, io.Discard)
	data, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(data)
	must(t, err)
	check := func(want string, dirty bool) {
		t.Helper()
		var cache *trackCache
		open := func(src, device *os.Root) (service.Backend, error) {
			lib := loadLibrary(t, src, device)
			cache = lib.cache
			return lib, nil
		}
		backends := Backends{ITunesDB: open}
		app := controller.New(service.New(backends.openTest), nil, "test")
		var out bytes.Buffer
		code := app.Run(t.Context(), []string{"-n", source.Name(), dir.Name()}, nil, &out, &out)
		if code != 0 || !strings.Contains(out.String(), want) || cache.dirty != dirty {
			t.Fatalf("expected %s, cache changed=%v, got %s", want, dirty, out.String())
		}
	}
	check("Would add 0 tracks, skip 2 duplicates.", false)
	must(t, source.Rename("Band - Two.MP3", "Renamed.mp3"))
	check("Would add 0 tracks, skip 2 duplicates.", false)
	if len(loadCache(dir, []byte("another database")).files) != 0 {
		t.Fatal("reused cache for another database")
	}
	broken, err := dir.ReadFile(cachePath)
	must(t, err)
	broken[len(cacheHeader)] ^= 1
	must(t, dir.WriteFile(cachePath, broken, 0600))
	check("Would add 0 tracks, skip 2 duplicates.", true)
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	must(t, verifyFile(dir, cachePath, broken))
	mustSync(t, source, dir, io.Discard, io.Discard)
	check("Would add 0 tracks, skip 2 duplicates.", false)
	path := trackPath(db.Tracks[3])
	file, err := dir.ReadFile(path)
	must(t, err)
	file[100]++
	must(t, dir.WriteFile(path, file, 0600))
	past := time.Now().Add(-time.Hour)
	must(t, dir.Chtimes(path, past, past))
	check("Would add 1 track, skip 1 duplicate.", true)
}

func TestUnrelatedCacheFile(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	must(t, dir.Mkdir(syncpodDir, 0700))
	other := []byte("unrelated")
	must(t, dir.WriteFile(cachePath, other, 0600))
	var warnings bytes.Buffer
	mustSync(t, source, dir, io.Discard, &warnings)
	must(t, verifyFile(dir, cachePath, other))
	if !strings.Contains(warnings.String(), "Could not save track cache") {
		t.Fatal(warnings.String())
	}
}

func TestDeviceErrorBoundsBackupsAndKeepsCache(t *testing.T) {
	source, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	before, err := load(dir)
	must(t, err)
	mustSync(t, source, dir, io.Discard, io.Discard)
	data, err := load(dir)
	must(t, err)
	db, err := itunesdb.Parse(data)
	must(t, err)
	missing := trackPath(db.Tracks[0])
	content, err := dir.ReadFile(missing)
	must(t, err)
	must(t, dir.Remove(missing))
	for i := range 4 {
		must(t, source.WriteFile("New.mp3", testMP3Frames(120+i), 0600))
		if code := runSync(t, source, dir, io.Discard, io.Discard); code != 1 {
			t.Fatalf("expected a device error, got exit code %d", code)
		}
		must(t, verifyFile(dir, backupName(before), before))
		backups, err := fs.Glob(dir.FS(), databaseBase+".*.bak")
		must(t, err)
		if len(backups) != 1 {
			t.Fatalf("sync %d left %d backups", i+1, len(backups))
		}
		data, err = load(dir)
		must(t, err)
		db, err = itunesdb.Parse(data)
		must(t, err)
		cache := loadCache(dir, data)
		if _, ok := cache.files[missing]; ok {
			t.Fatal("cached a missing track")
		}
		for _, track := range db.Tracks[1:] {
			path := trackPath(track)
			info, err := dir.Stat(path)
			must(t, err)
			if cache.lookup(path, info) == nil {
				t.Fatalf("cache missed %s after a partial sync", path)
			}
		}
	}
	must(t, dir.WriteFile(missing, content, 0600))
	must(t, source.WriteFile("New.mp3", testMP3Frames(130), 0600))
	mustSync(t, source, dir, io.Discard, io.Discard)
	backups, err := fs.Glob(dir.FS(), databaseBase+".*.bak")
	must(t, err)
	if len(backups) != 1 || backups[0] != backupName(data) {
		t.Fatalf("unexpected backups after recovery: %v", backups)
	}
}
