package repository

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

const (
	musicDir       = "iPod_Control/Music"
	itunesDir      = "iPod_Control/iTunes"
	databasePath   = itunesDir + "/iTunesDB"
	songTempDir    = "iPod_Control/syncpod.tmp"
	stagedSongBase = songTempDir + "/syncpod.mp3"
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
		valid := info.IsDir()
		if path == databasePath {
			valid = info.Mode().IsRegular()
		}
		if !valid {
			return nil, fmt.Errorf("unexpected file or symlink at %s", path)
		}
	}
	if _, err := dir.Lstat(itunesDir + "/iTunesCDB"); !errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("cannot use a compressed iPod database")
	}
	return dir.ReadFile(databasePath)
}

func isMusicDir(name string) bool {
	return len(name) == 3 && (name[0] == 'F' || name[0] == 'f') &&
		'0' <= name[1] && name[1] <= '9' && '0' <= name[2] && name[2] <= '9'
}

func (p *installation) destinations() ([]itunesdb.Track, error) {
	dir := p.dir
	files, err := fs.ReadDir(dir.FS(), musicDir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	used := map[string]bool{}
	unlisted := map[string][]string{}
	for _, t := range p.db.Tracks {
		used[strings.ToUpper(trackPath(t))] = true
	}
	for _, entry := range files {
		name := entry.Name()
		if !entry.IsDir() || !isMusicDir(name) {
			continue
		}
		subdir := musicDir + "/" + name
		dirs = append(dirs, subdir)
		entries, err := fs.ReadDir(dir.FS(), subdir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			path := subdir + "/" + e.Name()
			key := strings.ToUpper(path)
			if !used[key] && e.Type().IsRegular() {
				base := strings.ToUpper(e.Name())
				unlisted[base] = append(unlisted[base], path)
			}
			used[key] = true
		}
	}
	if len(dirs) == 0 {
		return nil, errors.New("no iPod music directories found")
	}
	var result []itunesdb.Track
	p.reused = make(map[string]fs.FileInfo)
	for i, s := range p.songs {
		path, err := p.songPath(s, dirs[i%len(dirs)], used, unlisted)
		if err != nil {
			return nil, err
		}
		result = append(result, itunesdb.Track{Tags: s.Tags, Path: ":" + strings.ReplaceAll(path, "/", ":")})
	}
	return result, nil
}

func (p *installation) songPath(s service.Song, dir string, used map[string]bool, unlisted map[string][]string) (string, error) {
	base := binary.BigEndian.Uint32(s.Digest[:4])
	for salt := range 1000 {
		name := fmt.Sprintf("%08X.MP3", base+uint32(salt))
		path, err := p.reuseCopy(s, unlisted[name])
		if err != nil || path != "" {
			return path, err
		}
		path = dir + "/" + name
		key := strings.ToUpper(path)
		if !used[key] {
			used[key] = true
			return path, nil
		}
	}
	return "", errors.New("no available music filename")
}

func (p *installation) reuseCopy(s service.Song, paths []string) (string, error) {
	for _, path := range paths {
		if p.reused[path] != nil {
			continue
		}
		info, err := p.dir.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() != int64(s.Size) {
			continue
		}
		digest, err := fileDigest(p.dir, path, s.Size)
		if err != nil {
			return "", err
		}
		if digest == s.Digest {
			p.reused[path] = info
			return path, nil
		}
	}
	return "", nil
}

func trackPath(t itunesdb.Track) string {
	return strings.ReplaceAll(strings.TrimPrefix(t.Path, ":"), ":", "/")
}

func statRegularFile(dir *os.Root, path string, size int) (fs.FileInfo, error) {
	info, err := dir.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(size) {
		return nil, fmt.Errorf("unexpected file or size at %s", path)
	}
	return info, nil
}

type createdFile struct {
	path   string
	info   fs.FileInfo
	digest [sha256.Size]byte
}

func (file createdFile) remove(dir *os.Root) error {
	digest, err := fileDigest(dir, file.path, int(file.info.Size()))
	if err != nil {
		return err
	}
	info, err := dir.Lstat(file.path)
	if err != nil {
		return err
	}
	if !os.SameFile(file.info, info) || file.digest != digest {
		return fmt.Errorf("leaving changed file at %s", file.path)
	}
	return dir.Remove(file.path)
}

type hashingWriter struct {
	dst io.Writer
	h   hash.Hash
}

func (w hashingWriter) Write(p []byte) (int, error) {
	n, err := w.dst.Write(p)
	w.h.Write(p[:n])
	return n, err
}

func createTemp(dir *os.Root, base string, source io.Reader, size int) (createdFile, error) {
	path := base + "." + rand.Text() + ".tmp"
	f, err := dir.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return createdFile{}, err
	}
	file := createdFile{path: path}
	h := sha256.New()
	n, err := io.Copy(hashingWriter{f, h}, io.LimitReader(source, int64(size)+1))
	copy(file.digest[:], h.Sum(nil))
	if err == nil && n != int64(size) {
		err = fmt.Errorf("size changed while copying %s", path)
	}
	if err == nil {
		err = f.Sync()
	}
	info, statErr := f.Stat()
	file.info = info
	err = errors.Join(err, statErr, f.Close())
	if err != nil && statErr == nil {
		err = errors.Join(err, file.remove(dir))
	}
	return file, err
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

func copySong(source, dir *os.Root, s service.Song) (createdFile, error) {
	f, err := source.Open(s.Source)
	if err != nil {
		return createdFile{}, err
	}
	defer f.Close()
	return writeSong(dir, f, s)
}

func writeSong(dir *os.Root, src io.Reader, s service.Song) (createdFile, error) {
	file, err := createTemp(dir, stagedSongBase, src, s.Size)
	if err != nil {
		return file, err
	}
	if file.digest != s.Digest {
		return file, fmt.Errorf("source changed: %s", s.Source)
	}
	return file, nil
}

func publishSong(dir *os.Root, staged, path string) error {
	f, err := dir.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	info, statErr := f.Stat()
	err = f.Close()
	if statErr != nil {
		return errors.Join(statErr, err)
	}
	if err == nil {
		err = dir.Rename(staged, path)
	}
	if err != nil {
		empty := createdFile{path: path, info: info, digest: sha256.Sum256(nil)}
		return errors.Join(err, empty.remove(dir))
	}
	return nil
}

func (file createdFile) verifyCopy(ctx context.Context, dir *os.Root, buf []byte) error {
	info, err := dir.Lstat(file.path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(file.info, info) || info.Size() != file.info.Size() {
		return errors.New("file changed after copying")
	}
	f, err := openForVerify(dir, file.path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	for left := info.Size(); left > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		if err != nil {
			return err
		}
		h.Write(buf[:n])
		left -= int64(n)
	}
	if !bytes.Equal(h.Sum(nil), file.digest[:]) {
		return errors.New("checksum mismatch")
	}
	return nil
}

func (p *installation) verifyCopies(ctx context.Context, files []createdFile, progress service.Progress) error {
	if err := progress(service.Verified, 0); err != nil {
		return err
	}
	buf := verificationBuffer()
	for i, file := range files {
		if err := file.verifyCopy(ctx, p.dir, buf); err != nil {
			return fmt.Errorf("verify %s: %w", p.songs[i].Source, err)
		}
		if err := progress(service.Verified, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (p *installation) stageSongs(ctx context.Context, progress service.Progress) ([]createdFile, error) {
	tracks := make([]createdFile, len(p.targets))
	for i, t := range p.targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := trackPath(t)
		action := service.Reused
		if info := p.reused[path]; info != nil {
			tracks[i] = createdFile{path: path, info: info, digest: p.songs[i].Digest}
		} else {
			action = service.Copied
			file, err := copySong(p.source, p.dir, p.songs[i])
			if err != nil {
				return nil, err
			}
			tracks[i] = file
		}
		if err := progress(action, i+1); err != nil {
			return nil, err
		}
	}
	return tracks, nil
}

func (p *installation) transfer(ctx context.Context, verify bool, progress service.Progress) (created []createdFile, err error) {
	if err := p.dir.Mkdir(songTempDir, 0700); err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, cleanSongTemps(p.dir))
	}()
	tracks, err := p.stageSongs(ctx, progress)
	if err != nil {
		return nil, err
	}
	if verify {
		if err := p.verifyCopies(ctx, tracks, progress); err != nil {
			return nil, err
		}
	}
	return p.publishSongs(ctx, tracks)
}

func (p *installation) publishSongs(ctx context.Context, tracks []createdFile) ([]createdFile, error) {
	var created []createdFile
	changedDirs := map[string]bool{}
	for i, file := range tracks {
		if err := ctx.Err(); err != nil {
			return created, err
		}
		path := trackPath(p.targets[i])
		if file.path != path {
			if err := publishSong(p.dir, file.path, path); err != nil {
				return created, err
			}
			info, err := statRegularFile(p.dir, path, p.songs[i].Size)
			if err != nil {
				return created, err
			}
			file.path, file.info = path, info
			created = append(created, file)
			changedDirs[filepath.Dir(path)] = true
		}
		p.cache.remember(path, file.info, &p.songs[i])
	}
	for dir := range changedDirs {
		if err := syncDir(p.dir, dir); err != nil {
			return created, err
		}
	}
	return created, nil
}

func (p *installation) install(ctx context.Context, verify bool, progress service.Progress) (backup string, err error) {
	dir, original, updated := p.dir, p.original, p.updated
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := verifyFile(dir, databasePath, original); err != nil {
		return "", err
	}
	backup, err = backupDatabase(dir, original)
	if err != nil {
		return backup, err
	}
	created, err := p.transfer(ctx, verify, progress)
	replaced := false
	defer func() {
		if replaced || len(created) == 0 || verifyFile(dir, databasePath, original) != nil {
			return
		}
		for _, file := range created {
			err = errors.Join(err, file.remove(dir))
		}
	}()
	if err != nil {
		return backup, err
	}
	staged, err := createTemp(dir, databasePath, bytes.NewReader(updated), len(updated))
	if err != nil {
		return backup, err
	}
	created = append(created, staged)
	if err := p.replaceDatabase(ctx, staged.path); err != nil {
		return backup, err
	}
	replaced = true
	if err = syncDir(dir, itunesDir); err == nil {
		err = verifyFile(dir, databasePath, updated)
	}
	if err != nil {
		return backup, fmt.Errorf("check iPod after replacing database (backup %s): %w", backup, err)
	}
	p.cache.database = updated
	return filepath.Join(dir.Name(), backup), nil
}

func (p *installation) replaceDatabase(ctx context.Context, staged string) error {
	if err := verifyFile(p.dir, staged, p.updated); err != nil {
		return err
	}
	for path, before := range p.reused {
		info, err := statRegularFile(p.dir, path, int(before.Size()))
		if err != nil {
			return err
		}
		if !os.SameFile(before, info) || !before.ModTime().Equal(info.ModTime()) {
			return fmt.Errorf("reused file changed: %s", path)
		}
	}
	if err := verifyFile(p.dir, databasePath, p.original); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return p.dir.Rename(staged, databasePath)
}
