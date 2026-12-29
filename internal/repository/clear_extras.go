package repository

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"syncpod/internal/itunesdb"
)

const (
	artworkPath = "iPod_Control/Artwork/ArtworkDB"
	voicePath   = speakableDir + "/VoiceOverDB"
	countsPath  = itunesDir + "/Play Counts"
	statsPath   = itunesDir + "/iTunesStats"
)

func (c *cleanup) extra(name string, transform func([]byte) ([]byte, error)) error {
	dir := c.lib.dir
	if err := checkDirs(dir, path.Dir(name)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if !c.summary.Resume {
			return nil
		}
	}
	current, err := readRegular(dir, name)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	original := current
	if c.summary.Resume {
		suffix, ok := c.journal.Sidecars[name]
		if !ok {
			return nil
		}
		if !validBackupSuffix(suffix) {
			return errors.New("invalid backup name")
		}
		original, err = readRegular(dir, syncpodDir+"/"+path.Base(name)+suffix)
		if err != nil {
			return err
		}
		if backupSuffix(original) != suffix {
			return fmt.Errorf("changed backup for %s", name)
		}
	} else if err != nil {
		return nil
	}
	updated, err := transform(original)
	if err != nil {
		return err
	}
	if bytes.Equal(updated, current) {
		return nil
	}
	if !bytes.Equal(original, current) {
		return fmt.Errorf("changed file during cleanup: %s", name)
	}
	c.originals[name] = original
	if updated == nil {
		return c.removeFile(name, int64(len(original)))
	}
	c.summary.Rewrite = append(c.summary.Rewrite, name)
	c.replacements[name] = updated
	return nil
}

func (c *cleanup) planExtras(tracks, playlists map[uint64]bool) error {
	if c.lib.shuffle == nil {
		if err := c.extra(countsPath, itunesdb.ClearPlayCounts); err != nil {
			return err
		}
		return c.extra(artworkPath, func(data []byte) ([]byte, error) {
			art, err := itunesdb.ClearArtwork(data)
			if err != nil {
				return nil, err
			}
			for id, size := range art.Thumbnails {
				name := fmt.Sprintf("iPod_Control/Artwork/F%d_1.ithmb", id)
				if err := c.removeFile(name, int64(size)); err != nil {
					return nil, err
				}
			}
			return art.Empty, nil
		})
	}
	if err := c.extra(statsPath, itunesdb.ClearShuffleStats); err != nil {
		return err
	}
	if err := c.extra(voicePath, func(data []byte) ([]byte, error) {
		return itunesdb.ClearVoiceOver(data, tracks, playlists)
	}); err != nil {
		return err
	}
	if err := c.announcements(voiceTracks, tracks); err != nil {
		return err
	}
	return c.announcements(voicePlaylists, playlists)
}

func (c *cleanup) announcements(base string, ids map[uint64]bool) error {
	if err := checkDirs(c.lib.dir, base); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	entries, err := fs.ReadDir(c.lib.dir.FS(), base)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if len(name) != 20 || !strings.EqualFold(name[16:], ".wav") {
			continue
		}
		id, err := strconv.ParseUint(name[:16], 16, 64)
		if err != nil || !ids[id] {
			continue
		}
		if err := c.removeFile(base+"/"+name, -1); err != nil {
			return err
		}
	}
	return nil
}
