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

	"syncpod/internal/music"
	"syncpod/internal/service"
)

const (
	musicDir           = "iPod_Control/Music"
	itunesDir          = "iPod_Control/iTunes"
	syncpodDir         = "iPod_Control/syncpod"
	songsPerStagingDir = 128
	stagedSongBase     = syncpodDir + "/syncpod.mp3"
	databaseBase       = syncpodDir + "/iTunesDB"
	playbackBase       = syncpodDir + "/iTunesSD"
)

func openMount(path string) (*os.Root, error) {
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

func isMusicDir(name string) bool {
	return len(name) == 3 && (name[0] == 'F' || name[0] == 'f') &&
		'0' <= name[1] && name[1] <= '9' && '0' <= name[2] && name[2] <= '9'
}

type musicStore struct {
	source, dir *os.Root
	tracks      []music.Track
	cache       *trackCache
}

func (s *musicStore) Tracks() []music.Track {
	return s.tracks
}

func (s *musicStore) CacheChanged() bool {
	return s.cache.dirty
}

func (s *musicStore) SaveCache() error {
	return s.cache.save(s.dir)
}

type musicTransfer struct {
	*musicStore
	songs   []service.Song
	targets []music.Track
	reused  map[string]fs.FileInfo
}

func (s *musicStore) planTransfer(songs []service.Song) (*musicTransfer, error) {
	p := &musicTransfer{musicStore: s, songs: songs, reused: make(map[string]fs.FileInfo)}
	dir := p.dir
	files, err := fs.ReadDir(dir.FS(), musicDir)
	if err != nil {
		return nil, err
	}
	var dirs []string
	used := map[string]bool{}
	unlisted := map[string][]string{}
	for _, t := range s.tracks {
		used[strings.ToUpper(t.Path)] = true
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
	for i, song := range songs {
		path, err := p.songPath(song, dirs[i%len(dirs)], used, unlisted)
		if err != nil {
			return nil, err
		}
		p.targets = append(p.targets, music.Track{Tags: song.Tags, Path: path})
	}
	return p, nil
}

func (p *musicTransfer) batch() (service.Batch, error) {
	free, err := freeSpace(p.dir.Name())
	if err != nil {
		return service.Batch{}, err
	}
	batch := service.Batch{Free: free, Transfers: make([]service.Transfer, len(p.targets))}
	for i, t := range p.targets {
		reused := p.reused[t.Path] != nil
		if !reused {
			batch.Required += uint64(t.Size)
		}
		batch.Transfers[i] = service.Transfer{Source: p.songs[i].Source, Destination: t.Path, Size: t.Size, Reused: reused}
	}
	return batch, nil
}

func checkWriteSpace(dir *os.Root, size int) error {
	free, err := freeSpace(dir.Name())
	if err != nil {
		return err
	}
	if free < service.SpaceReserve+uint64(size) {
		return errors.New("insufficient space with a 256 MiB reserve")
	}
	return nil
}

func (p *musicTransfer) songPath(s service.Song, dir string, used map[string]bool, unlisted map[string][]string) (string, error) {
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

func (p *musicTransfer) reuseCopy(s service.Song, paths []string) (string, error) {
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

func unchangedFile(before, after fs.FileInfo) bool {
	return os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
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

func stageBytes(dir *os.Root, base string, data []byte) (createdFile, error) {
	return createTemp(dir, base, bytes.NewReader(data), len(data))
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
	return verifyContents(dir, name, expected)
}

func verifyContents(dir *os.Root, name string, expected []byte) error {
	data, err := dir.ReadFile(name)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return fmt.Errorf("contents changed at %s", name)
	}
	return nil
}

func copySong(source, dir *os.Root, base string, s service.Song) (createdFile, error) {
	f, err := source.Open(s.Source)
	if err != nil {
		return createdFile{}, err
	}
	defer f.Close()
	return writeSong(dir, base, f, s)
}

func writeSong(dir *os.Root, base string, src io.Reader, s service.Song) (createdFile, error) {
	file, err := createTemp(dir, base, src, s.Size)
	if err != nil {
		return file, err
	}
	if file.digest != s.Digest {
		return file, fmt.Errorf("source changed: %s", s.Source)
	}
	return file, nil
}

func publishNew(dir *os.Root, staged, path string) error {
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

func (p *musicTransfer) verifyCopies(ctx context.Context, files []createdFile, progress service.Progress) error {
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

func (p *musicTransfer) stageSongs(ctx context.Context, progress service.Progress) ([]createdFile, error) {
	if err := progress(service.Copied, 0); err != nil {
		return nil, err
	}
	tracks := make([]createdFile, len(p.targets))
	base := stagedSongBase
	staged := 0
	for i, t := range p.targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		path := t.Path
		action := service.Reused
		if info := p.reused[path]; info != nil {
			tracks[i] = createdFile{path: path, info: info, digest: p.songs[i].Digest}
		} else {
			action = service.Copied
			if len(p.targets) > songsPerStagingDir && staged%songsPerStagingDir == 0 {
				name := syncpodDir + "/songs." + rand.Text()
				if err := p.dir.Mkdir(name, 0700); err != nil {
					return nil, err
				}
				base = name + "/syncpod.mp3"
			}
			file, err := copySong(p.source, p.dir, base, p.songs[i])
			if err != nil {
				return nil, err
			}
			staged++
			tracks[i] = file
		}
		if err := progress(action, i+1); err != nil {
			return nil, err
		}
	}
	return tracks, nil
}

func (p *musicTransfer) transfer(ctx context.Context, verify bool, progress service.Progress) (created []createdFile, err error) {
	if err := ensureSyncpodDir(p.dir); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, p.CleanTemps())
		}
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
	return p.publishSongs(ctx, tracks, progress)
}

func (p *musicTransfer) publishSongs(ctx context.Context, tracks []createdFile, progress service.Progress) ([]createdFile, error) {
	if err := progress(service.Finalizing, 0); err != nil {
		return nil, err
	}
	var created []createdFile
	stagingDirs := map[string]bool{}
	changedDirs := map[string]bool{}
	for i, file := range tracks {
		if err := ctx.Err(); err != nil {
			return created, err
		}
		path := p.targets[i].Path
		if file.path != path {
			if err := publishSong(p.dir, file.path, path); err != nil {
				return created, err
			}
			info, err := statRegularFile(p.dir, path, p.songs[i].Size)
			if err != nil {
				return created, err
			}
			if name := filepath.ToSlash(filepath.Dir(file.path)); name != syncpodDir {
				stagingDirs[name] = true
			}
			file.path, file.info = path, info
			created = append(created, file)
			changedDirs[filepath.Dir(path)] = true
		}
		p.cache.remember(path, file.info, &p.songs[i])
		if err := progress(service.Finalizing, i+1); err != nil {
			return created, err
		}
	}
	if len(changedDirs) > 0 {
		if err := progress(service.SyncingDirectories, 0); err != nil {
			return created, err
		}
		for name := range stagingDirs {
			if err := p.dir.Remove(name); err != nil {
				return created, err
			}
		}
		changedDirs[syncpodDir] = true
	}
	return created, syncDirs(p.dir, changedDirs)
}

func syncDirs(dir *os.Root, names map[string]bool) error {
	for name := range names {
		if err := syncDir(dir, name); err != nil {
			return err
		}
	}
	return nil
}
