package repository

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"syncpod/internal/service"
)

const playbackPath = itunesDir + "/iTunesSD"

type pendingPlayback struct {
	path string
	old  []byte
}

func OpenShuffle(source, dir *os.Root) (service.Backend, error) {
	metadata, sd, err := loadShuffle(dir)
	if err != nil {
		return nil, err
	}
	return openLibrary(source, dir, metadata, sd)
}

func loadShuffle(dir *os.Root) ([]byte, []byte, error) {
	metadata, err := load(dir)
	if err != nil {
		return nil, nil, err
	}
	sd, err := readRegular(dir, playbackPath)
	return metadata, sd, err
}

func readRegular(dir *os.Root, path string) ([]byte, error) {
	info, err := dir.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("unexpected file or symlink at %s", path)
	}
	return dir.ReadFile(path)
}

func playbackTempPrefix(old []byte) string {
	return fmt.Sprintf("%s.%x.", playbackBase, sha256.Sum256(old))
}

func playbackTempBase(old, metadata, updated []byte) string {
	h := sha256.New()
	h.Write(metadata)
	h.Write(updated)
	return playbackTempPrefix(old) + fmt.Sprintf("%x", h.Sum(nil))
}

func findPlayback(dir *os.Root, metadata, old []byte) (string, []byte, error) {
	prefix := playbackTempPrefix(old)
	paths, err := fs.Glob(dir.FS(), prefix+"*.tmp")
	if err != nil {
		return "", nil, err
	}
	for _, path := range paths {
		if !tempPath.MatchString(path) {
			continue
		}
		data, err := readRegular(dir, path)
		if err != nil {
			return "", nil, err
		}
		if strings.HasPrefix(path, playbackTempBase(old, metadata, data)+".") {
			return path, data, nil
		}
	}
	return "", nil, nil
}

func (l *itunesLibrary) finishPlayback() error {
	if l.pending == nil {
		return nil
	}
	if err := verifyDatabases(l.dir, l.original, l.pending.old); err != nil {
		return err
	}
	if err := verifyFile(l.dir, l.pending.path, l.playback); err != nil {
		return err
	}
	if err := l.dir.Rename(l.pending.path, playbackPath); err != nil {
		return fmt.Errorf("finish interrupted iTunesSD update: %w", err)
	}
	l.pending = nil
	return errors.Join(syncDir(l.dir, itunesDir), syncDir(l.dir, syncpodDir), verifyFile(l.dir, playbackPath, l.playback))
}
