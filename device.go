package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"syncpod/internal/itunesdb"
)

const (
	musicDir     = "iPod_Control/Music"
	itunesDir    = "iPod_Control/iTunes"
	databasePath = itunesDir + "/iTunesDB"
)

func openDevice(path string) (*os.Root, error) {
	if path == "" {
		return nil, errors.New("missing iPod mountpoint")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	ok, err := mounted(path)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s is not a mounted iPod", path)
	}
	return os.OpenRoot(path)
}

func load(dir *os.Root) ([]byte, error) {
	for _, path := range []string{"iPod_Control", musicDir, itunesDir, databasePath} {
		info, err := dir.Lstat(path)
		if err != nil {
			return nil, err
		}
		if path == databasePath && !info.Mode().IsRegular() || path != databasePath && !info.IsDir() {
			return nil, fmt.Errorf("unexpected file or symlink at %s", path)
		}
	}
	if _, err := dir.Lstat(itunesDir + "/iTunesCDB"); !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("cannot use a compressed iPod database")
	}
	return dir.ReadFile(databasePath)
}

func destinations(dir *os.Root, songs []song) ([]itunesdb.Track, error) {
	files, err := fs.ReadDir(dir.FS(), musicDir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	used := map[string]bool{}
	for _, entry := range files {
		name := entry.Name()
		if !entry.IsDir() || len(name) != 3 || (name[0] != 'F' && name[0] != 'f') || name[1] < '0' || name[1] > '9' || name[2] < '0' || name[2] > '9' {
			continue
		}
		dirs = append(dirs, name)
		entries, err := fs.ReadDir(dir.FS(), musicDir+"/"+name)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			used[name+"/"+strings.ToUpper(e.Name())] = true
		}
	}
	if len(dirs) == 0 {
		return nil, errors.New("no iPod music directories found")
	}
	var result []itunesdb.Track
	for i, s := range songs {
		musicDirName := dirs[i%len(dirs)]
		for salt := 0; ; salt++ {
			if salt >= 1000 {
				return nil, errors.New("no available music filename")
			}
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", s.source, s.Size, salt)))
			name := fmt.Sprintf("%X.MP3", sum[:4])
			key := musicDirName + "/" + name
			if used[key] {
				continue
			}
			used[key] = true
			result = append(result, itunesdb.Track{Tags: s.Tags, Path: ":iPod_Control:Music:" + musicDirName + ":" + name})
			break
		}
	}
	return result, nil
}

func trackPath(t itunesdb.Track) string {
	return strings.ReplaceAll(strings.TrimPrefix(t.Path, ":"), ":", "/")
}

func createFile(dir *os.Root, path string, source io.Reader, size int) (err error) {
	f, err := dir.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
		if err != nil {
			err = errors.Join(err, dir.Remove(path))
		}
	}()
	n, err := io.Copy(f, io.LimitReader(source, int64(size)+1))
	if err != nil {
		return err
	}
	if n != int64(size) {
		return fmt.Errorf("size changed while copying %s", path)
	}
	return f.Sync()
}

func verifyFile(dir *os.Root, name string, expected []byte) error {
	info, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(len(expected)) {
		return fmt.Errorf("unexpected file at %s", name)
	}
	data, err := dir.ReadFile(name)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return fmt.Errorf("contents changed at %s", name)
	}
	return nil
}

func backupDatabase(dir *os.Root, original []byte) (string, error) {
	digest := sha256.Sum256(original)
	name := fmt.Sprintf("%s.%x.bak", databasePath, digest[:8])
	err := createFile(dir, name, bytes.NewReader(original), len(original))
	if err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if err = verifyFile(dir, name, original); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	return name, syncDir(dir, itunesDir)
}

func copySong(source, dir *os.Root, s song, t itunesdb.Track) error {
	f, err := source.Open(s.source)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if err = createFile(dir, trackPath(t), io.TeeReader(f, h), s.Size); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), s.digest[:]) {
		return errors.Join(fmt.Errorf("source changed: %s", s.source), dir.Remove(trackPath(t)))
	}
	return nil
}

func install(ctx context.Context, source, dir *os.Root, original, updated []byte, songs []song, targets []itunesdb.Track, progress func(int)) (backup string, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if err = verifyFile(dir, databasePath, original); err != nil {
		return
	}
	backup, err = backupDatabase(dir, original)
	if err != nil {
		return
	}
	var created []string
	replaced := false
	defer func() {
		if !replaced && verifyFile(dir, databasePath, original) == nil {
			for _, name := range created {
				err = errors.Join(err, dir.Remove(name))
			}
		}
	}()
	changed := map[string]bool{}
	for i, t := range targets {
		if err = ctx.Err(); err != nil {
			return
		}
		if err = copySong(source, dir, songs[i], t); err != nil {
			return
		}
		created = append(created, trackPath(t))
		changed[filepath.Dir(trackPath(t))] = true
		progress(i + 1)
	}
	for d := range changed {
		if err = syncDir(dir, d); err != nil {
			return
		}
	}
	staged := databasePath + "." + rand.Text() + ".tmp"
	if err = createFile(dir, staged, bytes.NewReader(updated), len(updated)); err != nil {
		return
	}
	created = append(created, staged)
	if err = verifyFile(dir, staged, updated); err != nil {
		return
	}
	if err = verifyFile(dir, databasePath, original); err != nil {
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	if err = dir.Rename(staged, databasePath); err != nil {
		return
	}
	replaced = true
	if err = syncDir(dir, itunesDir); err == nil {
		err = verifyFile(dir, databasePath, updated)
	}
	if err != nil {
		err = fmt.Errorf("check iPod after replacing database (backup %s): %w", backup, err)
	}
	return
}
