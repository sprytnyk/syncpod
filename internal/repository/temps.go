package repository

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
)

var tempPath = regexp.MustCompile("^" + syncpodDir + `/(` +
	`syncpod\.(mp3|wav|cache)|` +
	`iTunesDB|ArtworkDB|iTunesPrefs(\.plist)?|` +
	`clear\.pending|` +
	`(iTunesDB|iTunesSD|iTunesPrefs(\.plist)?|ArtworkDB|VoiceOverDB|Play Counts|iTunesStats)\.[0-9a-f]{16}\.bak|` +
	`iTunesSD\.[0-9a-f]{64}\.[0-9a-f]{64}` +
	`)\.[A-Z2-7]{26}\.tmp$`)

func ensureSyncpodDir(dir *os.Root) error {
	if err := checkPath(dir, syncpodDir, fs.ModeDir); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := dir.Mkdir(syncpodDir, 0700); err != nil {
		return err
	}
	return syncDir(dir, "iPod_Control")
}

func (s *musicStore) CleanTemps() error {
	if err := checkPath(s.dir, syncpodDir, fs.ModeDir); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	entries, err := fs.ReadDir(s.dir.FS(), syncpodDir)
	if err != nil {
		return err
	}
	var result error
	removed := false
	for _, entry := range entries {
		path := syncpodDir + "/" + entry.Name()
		if !entry.Type().IsRegular() || !tempPath.MatchString(path) {
			continue
		}
		if err := s.dir.Remove(path); err != nil {
			result = errors.Join(result, err)
		} else {
			removed = true
		}
	}
	if removed {
		result = errors.Join(result, syncDir(s.dir, syncpodDir))
	}
	return result
}
