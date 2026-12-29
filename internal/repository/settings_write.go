package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type preferenceUpdate struct {
	name              string
	original, updated []byte
	staged            createdFile
}

func (f preferenceFiles) updates(data []byte) []preferenceUpdate {
	var updates []preferenceUpdate
	if f.binary != nil {
		updates = append(updates, preferenceUpdate{name: "iTunesPrefs", original: f.binary, updated: data})
	}
	if f.plist != nil {
		updates = append(updates, preferenceUpdate{name: "iTunesPrefs.plist", original: f.plist, updated: f.updatedPlist(data)})
	}
	return updates
}

func (l *itunesLibrary) checkPreferences(want preferenceFiles) error {
	if err := checkLibraryPaths(l.dir); err != nil {
		return err
	}
	if err := checkPendingClear(l.dir); err != nil {
		return err
	}
	got, err := readPreferences(l.dir)
	if err != nil {
		return err
	}
	if !bytes.Equal(want.binary, got.binary) || !bytes.Equal(want.plist, got.plist) {
		return errors.New("iPod preferences changed")
	}
	return nil
}

func (l *itunesLibrary) savePreferences(ctx context.Context, files preferenceFiles, data []byte) (backups []string, err error) {
	dir := l.dir
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := l.checkPreferences(files); err != nil {
		return nil, err
	}
	if err := checkWriteSpace(dir, 2*(len(files.binary)+len(files.plist))); err != nil {
		return nil, err
	}
	if err := ensureSyncpodDir(dir); err != nil {
		return nil, err
	}
	updates := files.updates(data)
	suffix := backupSuffix(files.binary, files.plist)
	defer func() {
		for _, u := range updates {
			if u.staged.path != "" {
				err = errors.Join(err, u.staged.remove(dir))
			}
		}
	}()
	for i := range updates {
		u := &updates[i]
		base := syncpodDir + "/" + u.name
		if err := backupFile(dir, base+suffix, u.original); err != nil {
			return nil, fmt.Errorf("back up %s: %w", u.name, err)
		}
		backups = append(backups, filepath.Join(dir.Name(), base+suffix))
		staged, err := stageBytes(dir, base, u.updated)
		if err != nil {
			return nil, err
		}
		u.staged = staged
		if err := verifyFile(dir, staged.path, u.updated); err != nil {
			return nil, err
		}
	}
	if err := syncDir(dir, syncpodDir); err != nil {
		return nil, err
	}
	if err := l.checkPreferences(files); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for i := range updates {
		u := &updates[i]
		target := itunesDir + "/" + u.name
		err = verifyFile(dir, target, u.original)
		if err == nil {
			err = dir.Rename(u.staged.path, target)
		}
		if err != nil {
			if i > 0 {
				if rollback := updates[0].restore(dir); rollback != nil {
					return nil, fmt.Errorf("restore preferences from %v: %w", backups, errors.Join(err, rollback))
				}
			}
			return nil, err
		}
		u.staged = createdFile{}
		if u.name == "iTunesPrefs" {
			files.binary = u.updated
		} else {
			files.plist = u.updated
		}
	}
	if err := errors.Join(syncDir(dir, itunesDir), syncDir(dir, syncpodDir), l.checkPreferences(files)); err != nil {
		return nil, fmt.Errorf("check updated preferences (backups %v): %w", backups, err)
	}
	return backups, nil
}

func (u preferenceUpdate) restore(dir *os.Root) error {
	path := itunesDir + "/" + u.name
	staged, err := stageBytes(dir, syncpodDir+"/"+u.name, u.original)
	if err != nil {
		return err
	}
	if err = verifyFile(dir, staged.path, u.original); err == nil {
		err = verifyFile(dir, path, u.updated)
	}
	if err == nil {
		err = dir.Rename(staged.path, path)
	}
	if err != nil {
		return errors.Join(err, staged.remove(dir))
	}
	return errors.Join(syncDir(dir, itunesDir), syncDir(dir, syncpodDir), verifyFile(dir, path, u.original))
}
