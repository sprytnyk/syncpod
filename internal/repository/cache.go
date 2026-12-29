package repository

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"syncpod/internal/service"
)

const (
	cachePath   = syncpodDir + "/syncpod.cache"
	cacheHeader = "syncpod-v1\n"
	cacheLimit  = 16 << 20
)

type cachedTrack struct {
	Size, Modified int64
	Digest, Audio  []byte
}

type trackCache struct {
	files    map[string]cachedTrack
	database []byte
	previous fs.FileInfo
	dirty    bool
}

func (c *trackCache) checksum(data []byte) []byte {
	h := sha256.New()
	h.Write(c.database)
	h.Write(data)
	return h.Sum(nil)
}

func loadCache(dir *os.Root, database []byte) *trackCache {
	c := &trackCache{files: make(map[string]cachedTrack), database: database}
	info, err := dir.Lstat(cachePath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > cacheLimit {
		return c
	}
	data, err := dir.ReadFile(cachePath)
	if err != nil {
		return c
	}
	data, ok := bytes.CutPrefix(data, []byte(cacheHeader))
	if !ok {
		return c
	}
	c.previous = info
	if len(data) < sha256.Size {
		return c
	}
	checksum, body := data[:sha256.Size], data[sha256.Size:]
	if !bytes.Equal(checksum, c.checksum(body)) {
		return c
	}
	var files map[string]cachedTrack
	if json.Unmarshal(body, &files) != nil || files == nil {
		return c
	}
	c.files = files
	return c
}

func (c *trackCache) lookup(path string, info fs.FileInfo) *service.Song {
	entry, ok := c.files[path]
	if !ok || entry.Size != info.Size() || entry.Modified != info.ModTime().UnixNano() ||
		len(entry.Digest) != sha256.Size || len(entry.Audio) != sha256.Size {
		return nil
	}
	return &service.Song{Digest: [sha256.Size]byte(entry.Digest), Audio: [sha256.Size]byte(entry.Audio)}
}

func (c *trackCache) forget(path string) {
	if _, ok := c.files[path]; ok {
		delete(c.files, path)
		c.dirty = true
	}
}

func (c *trackCache) remember(path string, info fs.FileInfo, s *service.Song) {
	c.files[path] = cachedTrack{
		Size:     info.Size(),
		Modified: info.ModTime().UnixNano(),
		Digest:   s.Digest[:],
		Audio:    s.Audio[:],
	}
	c.dirty = true
}

func (c *trackCache) save(dir *os.Root) error {
	body, err := json.Marshal(c.files)
	if err != nil {
		return err
	}
	data := append([]byte(cacheHeader), c.checksum(body)...)
	data = append(data, body...)
	if len(data) > cacheLimit {
		return errors.New("track cache too large")
	}
	if err := ensureSyncpodDir(dir); err != nil {
		return err
	}
	tmp, err := stageBytes(dir, cachePath, data)
	if err != nil {
		return err
	}
	if err := c.replace(dir, tmp.path); err != nil {
		return errors.Join(err, tmp.remove(dir))
	}
	return syncDir(dir, syncpodDir)
}

func (c *trackCache) replace(dir *os.Root, staged string) error {
	info, err := dir.Lstat(cachePath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && (c.previous == nil || !os.SameFile(c.previous, info)) {
		return errors.New("leaving unexpected file at " + cachePath)
	}
	return dir.Rename(staged, cachePath)
}
