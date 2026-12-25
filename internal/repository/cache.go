package repository

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"

	"syncpod/internal/service"
)

const (
	cachePath   = itunesDir + "/syncpod.cache"
	cacheHeader = "syncpod-v1\n"
	cacheLimit  = 16 << 20
)

type cachedTrack struct {
	Size, Modified int64
	Digest, Audio  []byte
	Missing        bool `json:",omitempty"`
}

type trackCache struct {
	files    map[string]cachedTrack
	missing  map[string]int
	database []byte
	previous fs.FileInfo
	loaded   bool
	dirty    bool
}

func (c *trackCache) checksum(data []byte) []byte {
	h := sha256.New()
	h.Write(c.database)
	h.Write(data)
	return h.Sum(nil)
}

func loadCache(dir *os.Root, database []byte) *trackCache {
	c := &trackCache{files: make(map[string]cachedTrack), missing: make(map[string]int), database: database}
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
	c.loaded = true
	c.files = files
	for path, entry := range files {
		if !entry.Missing {
			continue
		}
		delete(c.files, path)
		if validTrackPath(path) {
			c.missing[path] = int(entry.Size)
		}
	}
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

func (c *trackCache) markMissing(path string, size int) {
	c.forget(path)
	if _, known := c.missing[path]; !known {
		c.missing[path] = size
		c.dirty = true
	}
}

func (c *trackCache) remember(path string, info fs.FileInfo, s *service.Song) {
	delete(c.missing, path)
	c.files[path] = cachedTrack{
		Size:     info.Size(),
		Modified: info.ModTime().UnixNano(),
		Digest:   s.Digest[:],
		Audio:    s.Audio[:],
	}
	c.dirty = true
}

func (c *trackCache) save(dir *os.Root) error {
	for path, size := range c.missing {
		if _, err := statRegularFile(dir, path, size); err == nil {
			delete(c.missing, path)
			c.dirty = true
		}
	}
	if !c.dirty {
		return nil
	}
	files := c.files
	if len(c.missing) != 0 {
		files = maps.Clone(files)
		for path, size := range c.missing {
			files[path] = cachedTrack{Size: int64(size), Missing: true}
		}
	}
	body, err := json.Marshal(files)
	if err != nil {
		return err
	}
	data := append([]byte(cacheHeader), c.checksum(body)...)
	data = append(data, body...)
	if len(data) > cacheLimit {
		return errors.New("track cache too large")
	}
	tmp, err := createTemp(dir, cachePath, bytes.NewReader(data), len(data))
	if err != nil {
		return err
	}
	if err := c.replace(dir, tmp.path); err != nil {
		return errors.Join(err, tmp.remove(dir))
	}
	return syncDir(dir, itunesDir)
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
