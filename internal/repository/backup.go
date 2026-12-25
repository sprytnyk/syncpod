package repository

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"syncpod/internal/itunesdb"
)

func backupName(data []byte) string {
	digest := sha256.Sum256(data)
	return fmt.Sprintf("%s.%x.bak", databasePath, digest[:8])
}

func inspectBackup(dir *os.Root, path string, original []byte) (createdFile, error) {
	info, err := dir.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createdFile{}, nil
	}
	if err != nil {
		return createdFile{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(len(original)) {
		return createdFile{}, fmt.Errorf("unexpected file at %s", path)
	}
	data, err := dir.ReadFile(path)
	if err != nil {
		return createdFile{}, err
	}
	if int64(len(data)) != info.Size() || !bytes.HasPrefix(original, data) {
		return createdFile{}, fmt.Errorf("contents changed at %s", path)
	}
	return createdFile{path: path, info: info, digest: sha256.Sum256(data)}, nil
}

func backupDatabase(dir *os.Root, original []byte) (string, error) {
	name := backupName(original)
	current, err := inspectBackup(dir, name, original)
	if err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	if current.info == nil || current.info.Size() != int64(len(original)) {
		if err := writeBackup(dir, name, original); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
		if err := verifyFile(dir, name, original); err != nil {
			return "", fmt.Errorf("backup: %w", err)
		}
	}
	return name, syncDir(dir, itunesDir)
}

func writeBackup(dir *os.Root, name string, original []byte) error {
	staged, err := createTemp(dir, name, bytes.NewReader(original), len(original))
	if err != nil {
		return err
	}
	if err := verifyFile(dir, staged.path, original); err != nil {
		return errors.Join(err, staged.remove(dir))
	}
	current, err := inspectBackup(dir, name, original)
	if err != nil || current.info != nil && current.info.Size() == int64(len(original)) {
		return errors.Join(err, staged.remove(dir))
	}
	if err := dir.Rename(staged.path, name); err != nil {
		return errors.Join(err, staged.remove(dir))
	}
	return nil
}

func isTempFor(path, base string) bool {
	id, ok := strings.CutPrefix(path, base+".")
	if !ok {
		return false
	}
	id, ok = strings.CutSuffix(id, ".tmp")
	return ok && len(id) == 26 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

func cleanSongTemps(dir *os.Root) error {
	info, err := dir.Lstat(songTempDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("unexpected file or symlink at %s", songTempDir)
	}
	entries, err := fs.ReadDir(dir.FS(), songTempDir)
	if err != nil {
		return err
	}
	var result error
	for _, entry := range entries {
		path := songTempDir + "/" + entry.Name()
		if !entry.Type().IsRegular() || !isTempFor(path, stagedSongBase) {
			result = errors.Join(result, fmt.Errorf("leaving unexpected file at %s", path))
			continue
		}
		result = errors.Join(result, dir.Remove(path))
	}
	if result != nil {
		return result
	}
	if err := dir.Remove(songTempDir); err != nil {
		return err
	}
	return syncDir(dir, "iPod_Control")
}

const legacySongTempBase = itunesDir + "/syncpod.mp3"

func (l *library) CleanTemps() error {
	dir, original := l.dir, l.original
	result := cleanSongTemps(dir)
	entries, err := fs.ReadDir(dir.FS(), itunesDir)
	if err != nil {
		return errors.Join(result, err)
	}
	var backup string
	removed := false
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".tmp") {
			continue
		}
		path := itunesDir + "/" + entry.Name()
		if isTempFor(path, legacySongTempBase) {
			result = errors.Join(result, dir.Remove(path))
			removed = true
			continue
		}
		if backup == "" {
			backup = backupName(original)
		}
		var file createdFile
		switch {
		case isTempFor(path, databasePath), isTempFor(path, cachePath):
			file, err = inspectTemp(dir, path, original)
		case path == backup+".tmp" || isTempFor(path, backup):
			file, err = inspectBackup(dir, path, original)
		default:
			continue
		}
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if file.info != nil {
			result = errors.Join(result, file.remove(dir))
			removed = true
		}
	}
	if removed {
		result = errors.Join(result, syncDir(dir, itunesDir))
	}
	return result
}

func inspectTemp(dir *os.Root, path string, original []byte) (createdFile, error) {
	info, err := dir.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return createdFile{}, err
	}
	f, err := dir.Open(path)
	if err != nil {
		return createdFile{}, err
	}
	defer f.Close()
	header, err := io.ReadAll(io.LimitReader(f, 44))
	if err != nil {
		return createdFile{}, err
	}
	if isTempFor(path, cachePath) {
		if !bytes.HasPrefix(header, []byte(cacheHeader)) {
			return createdFile{}, nil
		}
	} else if len(header) != 44 || !bytes.Equal(header[:8], original[:8]) || !bytes.Equal(header[12:], original[12:44]) {
		return createdFile{}, nil
	}
	h := sha256.New()
	h.Write(header)
	if _, err := io.Copy(h, f); err != nil {
		return createdFile{}, err
	}
	return createdFile{path: path, info: info, digest: [sha256.Size]byte(h.Sum(nil))}, nil
}

type backupCandidate struct {
	file    createdFile
	healthy bool
	tracks  int
}

func (b backupCandidate) preferredTo(other backupCandidate) bool {
	if other.file.info == nil {
		return true
	}
	if b.healthy != other.healthy {
		return b.healthy
	}
	return b.tracks < other.tracks
}

func (l *library) PruneBackups(deviceError bool) error {
	dir, original, db := l.dir, l.original, l.db
	playlistErr := db.CheckPlaylistReferences()
	keep := backupName(original)
	if err := verifyFile(dir, keep, original); err != nil {
		return err
	}
	entries, err := fs.ReadDir(dir.FS(), itunesDir)
	if err != nil {
		return err
	}
	result := playlistErr
	keepPrevious := deviceError || playlistErr != nil || len(l.cache.missing) != 0
	var previous backupCandidate
	for _, entry := range entries {
		path := itunesDir + "/" + entry.Name()
		if path == keep || len(path) != len(keep) {
			continue
		}
		if !strings.HasPrefix(path, databasePath+".") || !strings.HasSuffix(path, ".bak") || !entry.Type().IsRegular() {
			continue
		}
		info, err := dir.Lstat(path)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		data, err := dir.ReadFile(path)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if backupName(data) != path {
			continue
		}
		old, err := itunesdb.Parse(data)
		if err != nil || !db.SameLibrary(old) {
			continue
		}
		file := createdFile{path: path, info: info, digest: sha256.Sum256(data)}
		if keepPrevious {
			candidate := backupCandidate{
				file:    file,
				healthy: old.CheckPlaylistReferences() == nil,
				tracks:  len(old.Tracks),
			}
			if candidate.preferredTo(previous) {
				previous, file = candidate, previous.file
			}
			if file.info == nil {
				continue
			}
		}
		result = errors.Join(result, file.remove(dir))
	}
	return errors.Join(result, syncDir(dir, itunesDir))
}
