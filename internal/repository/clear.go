package repository

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"syncpod/internal/service"
)

const clearPending = syncpodDir + "/clear.pending"

type fileStamp struct {
	Size, Modified int64
}

type clearJournal struct {
	Backup   string
	Sidecars map[string]string
	Files    map[string]fileStamp
}

type cleanup struct {
	lib          *itunesLibrary
	change       databaseUpdate
	summary      service.ClearSummary
	journal      clearJournal
	pending      []byte
	files        map[string]fs.FileInfo
	originals    map[string][]byte
	replacements map[string][]byte
}

func newCleanup(l *itunesLibrary) *cleanup {
	return &cleanup{
		lib:          l,
		files:        make(map[string]fs.FileInfo),
		originals:    make(map[string][]byte),
		replacements: make(map[string][]byte),
		journal:      clearJournal{Sidecars: make(map[string]string), Files: make(map[string]fileStamp)},
	}
}

func (l *itunesLibrary) PrepareClear(ctx context.Context) (service.ClearPlan, error) {
	c := newCleanup(l)
	if err := c.prepare(ctx); err != nil {
		return service.ClearPlan{}, err
	}
	plan := service.ClearPlan{ClearSummary: c.summary}
	if c.summary.Resume || len(c.summary.Remove)+len(c.summary.Rewrite) > 0 {
		plan.Apply = c.apply
	}
	return plan, nil
}

func (c *cleanup) prepare(ctx context.Context) error {
	l := c.lib
	old, err := c.originalLibrary()
	if err != nil {
		return err
	}
	db := old.db
	var metadata, playback []byte
	if old.shuffle != nil {
		metadata, playback, err = old.shuffle.Clear()
	} else {
		metadata, err = db.Clear()
	}
	if err != nil {
		return err
	}
	c.change = l.databaseUpdate(metadata, playback)
	if !bytes.Equal(l.original, metadata) || !bytes.Equal(l.playback, playback) {
		if !bytes.Equal(l.original, old.original) || !bytes.Equal(l.playback, old.playback) {
			return errors.New("library changed during cleanup")
		}
		c.summary.Rewrite = append(c.summary.Rewrite, databasePath)
		if l.playback != nil {
			c.summary.Rewrite = append(c.summary.Rewrite, playbackPath)
		}
	}
	for _, t := range db.Tracks {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := trackPath(t)
		parts := strings.Split(name, "/")
		if !validTrackPath(name) || len(parts) != 4 || !isMusicDir(parts[2]) || !strings.EqualFold(path.Ext(name), ".mp3") {
			return fmt.Errorf("refusing to remove unexpected track path %q", name)
		}
		if err := c.removeFile(name, int64(t.Size)); err != nil {
			return err
		}
	}
	tracks, lists := db.MusicIDs()
	c.summary.Tracks = len(db.Tracks)
	c.summary.Playlists = len(lists)
	if err := c.planExtras(tracks, lists); err != nil {
		return err
	}
	if l.cache.previous != nil {
		if err := c.removeFile(cachePath, l.cache.previous.Size()); err != nil {
			return err
		}
	}
	slices.Sort(c.summary.Remove)
	return nil
}

func (c *cleanup) originalLibrary() (*itunesLibrary, error) {
	dir := c.lib.dir
	pending, err := readRegular(dir, clearPending)
	if errors.Is(err, fs.ErrNotExist) {
		c.journal.Backup, _ = backupPaths(c.lib.original, c.lib.playback)
		return c.lib, nil
	}
	if err != nil {
		return nil, err
	}
	var journal clearJournal
	if json.Unmarshal(pending, &journal) != nil || journal.Files == nil || journal.Sidecars == nil {
		return nil, errors.New("invalid pending cleanup")
	}
	c.pending = pending
	c.summary.Resume = true
	c.journal = journal
	old, err := readBackup(dir, c.journal.Backup, c.lib.shuffle != nil)
	if err != nil {
		return nil, err
	}
	if old == nil || !c.lib.db.SameLibrary(old.db) {
		return nil, errors.New("pending cleanup does not match the library")
	}
	return old, nil
}

func checkDirs(dir *os.Root, parent string) error {
	for ; parent != "."; parent = path.Dir(parent) {
		info, err := dir.Lstat(parent)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("unexpected directory or symlink at %s", parent)
		}
	}
	return nil
}

func (c *cleanup) removeFile(name string, size int64) error {
	if _, ok := c.files[name]; ok {
		return nil
	}
	dir := c.lib.dir
	if err := checkDirs(dir, path.Dir(name)); err != nil {
		return err
	}
	info, err := dir.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || size >= 0 && info.Size() != size {
		return fmt.Errorf("unexpected file or size at %s", name)
	}
	stamp := fileStamp{info.Size(), info.ModTime().UnixNano()}
	if before, ok := c.journal.Files[name]; c.summary.Resume && (!ok || before != stamp) {
		return fmt.Errorf("file changed since cleanup: %s", name)
	}
	c.journal.Files[name] = stamp
	c.files[name] = info
	c.summary.Remove = append(c.summary.Remove, name)
	c.summary.Bytes += info.Size()
	return nil
}

func (c *cleanup) checkFile(ctx context.Context, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := c.lib.dir
	if err := checkDirs(dir, path.Dir(name)); err != nil {
		return err
	}
	old := c.files[name]
	info, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !unchangedFile(old, info) {
		return fmt.Errorf("file changed before cleanup: %s", name)
	}
	return nil
}

func (c *cleanup) save() error {
	dir := c.lib.dir
	if c.summary.Resume {
		return verifyFile(dir, clearPending, c.pending)
	}
	for name, data := range c.originals {
		c.journal.Sidecars[name] = backupSuffix(data)
	}
	data, err := json.Marshal(c.journal)
	if err != nil {
		return err
	}
	if _, err := dir.Lstat(clearPending); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("unexpected pending cleanup")
	}
	if _, err := c.lib.backup(true); err != nil {
		return err
	}
	for name, original := range c.originals {
		if err := backupFile(dir, syncpodDir+"/"+path.Base(name)+c.journal.Sidecars[name], original); err != nil {
			return err
		}
	}
	free, err := freeSpace(dir.Name())
	if err != nil {
		return err
	}
	needed := len(data) + len(c.change.updated) + len(c.change.newPlayback)
	for _, replacement := range c.replacements {
		needed += len(replacement)
	}
	if free < uint64(needed) {
		return errors.New("insufficient space for the empty library")
	}
	if err := backupFile(dir, clearPending, data); err != nil {
		return err
	}
	c.pending = data
	return syncDir(dir, syncpodDir)
}

func (c *cleanup) verifySidecar(name string) error {
	if err := checkDirs(c.lib.dir, path.Dir(name)); err != nil {
		return err
	}
	return verifyFile(c.lib.dir, name, c.originals[name])
}

func (c *cleanup) apply(ctx context.Context, progress service.Progress) (string, error) {
	dir := c.lib.dir
	if err := checkDirs(dir, itunesDir); err != nil {
		return "", err
	}
	if err := checkPath(dir, syncpodDir, fs.ModeDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := c.change.verifyOriginal(); err != nil {
		return "", err
	}
	if len(c.summary.Remove) > 0 {
		if err := progress(service.CheckingFiles, 0); err != nil {
			return "", err
		}
	}
	for i, name := range c.summary.Remove {
		if err := c.checkFile(ctx, name); err != nil {
			return "", err
		}
		if err := progress(service.CheckingFiles, i+1); err != nil {
			return "", err
		}
	}
	for name := range c.originals {
		if err := c.verifySidecar(name); err != nil {
			return "", err
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := c.save(); err != nil {
		return "", err
	}
	if err := c.finish(ctx, progress); err != nil {
		return "", fmt.Errorf("music cleanup stopped: %w. Run 'syncpod clear' again on this iPod", err)
	}
	return filepath.Join(dir.Name(), c.journal.Backup), nil
}

func (c *cleanup) finish(ctx context.Context, progress service.Progress) error {
	if len(c.summary.Rewrite) > 0 {
		if err := progress(service.UpdatingDatabase, 0); err != nil {
			return err
		}
	}
	if err := c.replaceDatabases(ctx); err != nil {
		return err
	}
	if err := c.deleteFiles(ctx, progress); err != nil {
		return err
	}
	dir := c.lib.dir
	if err := verifyFile(dir, clearPending, c.pending); err != nil {
		return err
	}
	if err := dir.Remove(clearPending); err != nil {
		return err
	}
	return syncDir(dir, syncpodDir)
}

func (c *cleanup) replaceDatabases(ctx context.Context) error {
	dir := c.lib.dir
	if slices.Contains(c.summary.Rewrite, databasePath) {
		if err := c.change.publish(ctx, c.journal.Backup, nil); err != nil {
			return err
		}
	}
	for name, data := range c.replacements {
		if err := c.verifySidecar(name); err != nil {
			return err
		}
		tmp, err := stageBytes(dir, databaseBase, data)
		if err != nil {
			return err
		}
		if err := verifyFile(dir, tmp.path, data); err != nil {
			return err
		}
		if err := dir.Rename(tmp.path, name); err != nil {
			return err
		}
		if err := syncDir(dir, path.Dir(name)); err != nil {
			return err
		}
		if err := verifyFile(dir, name, data); err != nil {
			return err
		}
	}
	return verifyDatabases(dir, c.change.updated, c.change.newPlayback)
}

func (c *cleanup) deleteFiles(ctx context.Context, progress service.Progress) error {
	if len(c.summary.Remove) == 0 {
		return nil
	}
	if err := progress(service.Deleted, 0); err != nil {
		return err
	}
	dir := c.lib.dir
	dirs := make(map[string]bool)
	for i, name := range c.summary.Remove {
		if err := c.checkFile(ctx, name); err != nil {
			return err
		}
		if err := dir.Remove(name); err != nil {
			return err
		}
		dirs[path.Dir(name)] = true
		if err := progress(service.Deleted, i+1); err != nil {
			return errors.Join(err, syncDirs(dir, dirs))
		}
	}
	err := progress(service.SyncingDirectories, 0)
	return errors.Join(err, syncDirs(dir, dirs))
}
