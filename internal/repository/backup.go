package repository

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"syncpod/internal/itunesdb"
)

func backupSuffix(files ...[]byte) string {
	h := sha256.New()
	for _, data := range files {
		h.Write(data)
	}
	return fmt.Sprintf(".%x.bak", h.Sum(nil)[:8])
}

func validBackupSuffix(s string) bool {
	if len(s) != 21 || s[0] != '.' || s[17:] != ".bak" {
		return false
	}
	_, err := hex.DecodeString(s[1:17])
	return err == nil
}

func backupPaths(metadata, playback []byte) (string, string) {
	suffix := backupSuffix(metadata, playback)
	if playback == nil {
		return databaseBase + suffix, ""
	}
	return databaseBase + suffix, playbackBase + suffix
}

func backupComplete(dir *os.Root, path string, original []byte) (bool, error) {
	info, err := dir.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(len(original)) {
		return false, fmt.Errorf("unexpected file at %s", path)
	}
	data, err := dir.ReadFile(path)
	if err != nil {
		return false, err
	}
	if int64(len(data)) != info.Size() || !bytes.HasPrefix(original, data) {
		return false, fmt.Errorf("contents changed at %s", path)
	}
	return len(data) == len(original), nil
}

func backupDatabase(dir *os.Root, original, playback []byte) (string, error) {
	if err := ensureSyncpodDir(dir); err != nil {
		return "", err
	}
	name, sd := backupPaths(original, playback)
	if err := backupFile(dir, name, original); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	if playback != nil {
		if err := backupFile(dir, sd, playback); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	return name, syncDir(dir, syncpodDir)
}

func backupFile(dir *os.Root, name string, original []byte) error {
	complete, err := backupComplete(dir, name, original)
	if err != nil {
		return err
	}
	if complete {
		return nil
	}
	if err := writeBackup(dir, name, original); err != nil {
		return err
	}
	return verifyFile(dir, name, original)
}

func writeBackup(dir *os.Root, name string, original []byte) error {
	staged, err := stageBytes(dir, name, original)
	if err != nil {
		return err
	}
	if err := verifyFile(dir, staged.path, original); err != nil {
		return errors.Join(err, staged.remove(dir))
	}
	complete, err := backupComplete(dir, name, original)
	if err != nil || complete {
		return errors.Join(err, staged.remove(dir))
	}
	if err := dir.Rename(staged.path, name); err != nil {
		return errors.Join(err, staged.remove(dir))
	}
	return nil
}

func readBackup(dir *os.Root, name string, shuffle bool) (*itunesLibrary, error) {
	suffix, ok := strings.CutPrefix(name, databaseBase)
	if !ok || !validBackupSuffix(suffix) {
		return nil, nil
	}
	read := func(file string) ([]byte, error) {
		info, err := dir.Lstat(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, nil
		}
		return dir.ReadFile(file)
	}
	raw, err := read(name)
	if err != nil || raw == nil {
		return nil, err
	}
	var sd []byte
	if shuffle {
		sd, err = read(playbackBase + suffix)
		if err != nil || sd == nil {
			return nil, err
		}
	}
	if want, _ := backupPaths(raw, sd); name != want {
		return nil, nil
	}
	backup, err := parseLibrary(raw, sd)
	if err != nil {
		return nil, nil
	}
	return backup, nil
}

func visitBackups(dir *os.Root, raw, sd []byte, visit func(*itunesLibrary) error) error {
	entries, err := fs.ReadDir(dir.FS(), syncpodDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := syncpodDir + "/" + e.Name()
		old, err := readBackup(dir, name, sd != nil)
		if err != nil {
			return err
		}
		if old == nil || !old.db.MatchesHeader(raw) {
			continue
		}
		if err := visit(old); err != nil {
			return err
		}
	}
	return nil
}

func trackFile(dir *os.Root, t itunesdb.Track) (fs.FileInfo, error) {
	name := trackPath(t)
	if !validTrackPath(name) {
		return nil, fmt.Errorf("invalid track path %q", name)
	}
	if err := checkDirs(dir, path.Dir(name)); err != nil {
		return nil, err
	}
	return statRegularFile(dir, name, t.Size)
}

func tracksPresent(dir *os.Root, tracks, shared []itunesdb.Track) bool {
	for i, t := range tracks {
		if i < len(shared) && shared[i].Path == t.Path && shared[i].Size == t.Size {
			continue
		}
		if _, err := trackFile(dir, t); err != nil {
			return false
		}
	}
	return true
}

func (l *itunesLibrary) backup(exact bool) (string, error) {
	keep := l
	var previous []createdFile
	err := visitBackups(l.dir, l.original, l.playback, func(old *itunesLibrary) error {
		if !exact && !tracksPresent(l.dir, l.db.Tracks, old.db.Tracks) && tracksPresent(l.dir, old.db.Tracks, nil) {
			if keep != l {
				return errors.New("multiple matching database backups")
			}
			keep = old
		}
		record := func(name string, data []byte) error {
			info, err := l.dir.Lstat(name)
			if err != nil {
				return err
			}
			previous = append(previous, createdFile{path: name, info: info, digest: sha256.Sum256(data)})
			return nil
		}
		db, sd := backupPaths(old.original, old.playback)
		if err := record(db, old.original); err != nil {
			return err
		}
		if sd != "" {
			return record(sd, old.playback)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	name, err := backupDatabase(l.dir, keep.original, keep.playback)
	if err != nil {
		return "", err
	}
	_, sd := backupPaths(keep.original, keep.playback)
	for _, file := range previous {
		if file.path == name || file.path == sd {
			continue
		}
		if err := file.remove(l.dir); err != nil {
			return "", fmt.Errorf("retire old database backup: %w", err)
		}
	}
	return name, syncDir(l.dir, syncpodDir)
}

type restoration struct {
	databaseUpdate
	tracks map[string]fs.FileInfo
}

func planRestore(dir *os.Root, metadata, sd []byte, damage error) (*itunesLibrary, error) {
	if sd != nil && !itunesdb.SupportedPlayback(sd) {
		return nil, damage
	}
	validMetadata := sd != nil && itunesdb.ValidShuffleMetadata(metadata)
	var selected *itunesLibrary
	err := visitBackups(dir, metadata, sd, func(old *itunesLibrary) error {
		if validMetadata && !bytes.Equal(old.original, metadata) && !bytes.Equal(old.playback, sd) {
			return nil
		}
		if sd != nil && !bytes.Equal(sd[:8], old.playback[:8]) {
			return nil
		}
		tracks := make(map[string]fs.FileInfo, len(old.db.Tracks))
		for _, t := range old.db.Tracks {
			info, err := trackFile(dir, t)
			if err != nil {
				return nil
			}
			tracks[trackPath(t)] = info
		}
		if selected != nil {
			return errors.New("multiple matching database backups")
		}
		old.restore = &restoration{
			databaseUpdate: databaseUpdate{device: dir, original: metadata, playback: sd, updated: old.original, newPlayback: old.playback},
			tracks:         tracks,
		}
		selected = old
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", damage, err)
	}
	if selected == nil {
		return nil, damage
	}
	return selected, nil
}

func (l *itunesLibrary) Recover(ctx context.Context, dryRun bool) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if l.restore == nil {
		if dryRun {
			return "", nil
		}
		return "", l.finishPlayback()
	}
	name, sd := backupPaths(l.original, l.playback)
	if err := checkWriteSpace(l.dir, len(l.original)+len(l.playback)); err != nil {
		return "", fmt.Errorf("restore database: %w", err)
	}
	path := filepath.Join(l.dir.Name(), name)
	if dryRun {
		return path, nil
	}
	if err := checkPendingClear(l.dir); err != nil {
		return "", err
	}
	if err := verifyFile(l.dir, name, l.original); err != nil {
		return "", err
	}
	if sd != "" {
		if err := verifyFile(l.dir, sd, l.playback); err != nil {
			return "", err
		}
	}
	if err := l.restore.verifyOriginal(); err != nil {
		return "", err
	}
	if err := l.restore.publish(ctx, name, l.restore.tracks); err != nil {
		return "", fmt.Errorf("restore backup: %w", err)
	}
	l.restore = nil
	return path, nil
}
