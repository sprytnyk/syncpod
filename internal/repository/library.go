package repository

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"syncpod/internal/itunesdb"
	"syncpod/internal/music"
	"syncpod/internal/service"
)

const databasePath = itunesDir + "/iTunesDB"

type itunesLibrary struct {
	*musicStore
	original       []byte
	db             *itunesdb.Database
	playback       []byte
	pending        *pendingPlayback
	restore        *restoration
	shuffle        *itunesdb.Shuffle
	artworkTemp    string
	artworkPreview []byte
}

func OpenITunesDB(source, dir *os.Root) (service.Backend, error) {
	original, err := load(dir)
	if err != nil {
		return nil, err
	}
	return openLibrary(source, dir, original, nil)
}

func parseLibrary(metadata, sd []byte) (*itunesLibrary, error) {
	lib := &itunesLibrary{original: metadata, playback: sd}
	if sd != nil {
		pair, err := itunesdb.ParseShuffle(metadata, sd)
		if err != nil {
			return nil, err
		}
		lib.shuffle, lib.db = pair, pair.Database
	} else {
		db, err := itunesdb.Parse(metadata)
		if err != nil {
			return nil, err
		}
		lib.db = db
	}
	if err := lib.db.ValidateForSync(); err != nil {
		return nil, fmt.Errorf("invalid iTunesDB: %w", err)
	}
	return lib, nil
}

func openLibrary(source, dir *os.Root, metadata, sd []byte) (*itunesLibrary, error) {
	lib, err := parseLibrary(metadata, sd)
	if err != nil && sd != nil {
		path, data, findErr := findPlayback(dir, metadata, sd)
		if findErr != nil {
			return nil, findErr
		}
		if path != "" {
			lib, err = parseLibrary(metadata, data)
			if err != nil {
				return nil, err
			}
			lib.pending = &pendingPlayback{path: path, old: sd}
		}
	}
	if err != nil {
		if source == nil || errors.Is(err, itunesdb.ErrUnsupported) {
			return nil, err
		}
		lib, err = planRestore(dir, metadata, sd, err)
		if err != nil {
			return nil, err
		}
	}
	supportsArtwork := lib.db.VideoLayout()
	if lib.shuffle == nil {
		lib.artworkTemp, err = findArtwork(dir, lib.original)
		if err != nil {
			return nil, err
		}
		if !supportsArtwork {
			supportsArtwork = checkPath(dir, artworkDir, fs.ModeDir) == nil && checkPath(dir, artworkPath, 0) == nil
		}
	}
	tracks := make([]music.Track, len(lib.db.Tracks))
	for i, t := range lib.db.Tracks {
		tracks[i] = music.Track{
			Tags:           t.Tags,
			Path:           trackPath(t),
			MissingArtwork: supportsArtwork && lib.db.MissingArtwork(i),
		}
	}
	lib.musicStore = &musicStore{source: source, dir: dir, tracks: tracks, cache: loadCache(dir, lib.original)}
	return lib, nil
}

func load(dir *os.Root) ([]byte, error) {
	if err := checkLibraryPaths(dir); err != nil {
		return nil, err
	}
	return dir.ReadFile(databasePath)
}

func checkPath(dir *os.Root, name string, kind fs.FileMode) error {
	info, err := dir.Lstat(name)
	if err != nil {
		return err
	}
	if info.Mode().Type() != kind {
		return fmt.Errorf("unexpected file or symlink at %s", name)
	}
	return nil
}

func checkLibraryPaths(dir *os.Root) error {
	for _, path := range []string{"iPod_Control", musicDir, itunesDir} {
		if err := checkPath(dir, path, fs.ModeDir); err != nil {
			return err
		}
	}
	if err := checkPath(dir, databasePath, 0); err != nil {
		return err
	}
	if err := checkPath(dir, syncpodDir, fs.ModeDir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := dir.Lstat(itunesDir + "/iTunesCDB"); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("cannot use a compressed iPod database")
	}
	return nil
}

func trackPath(t itunesdb.Track) string {
	return strings.ReplaceAll(strings.TrimPrefix(t.Path, ":"), ":", "/")
}

type installation struct {
	artwork *artworkUpdate
	lib     *itunesLibrary
	*musicTransfer
	databaseUpdate
}

type databaseUpdate struct {
	device                *os.Root
	original, updated     []byte
	playback, newPlayback []byte
}

func (l *itunesLibrary) databaseUpdate(metadata, playback []byte) databaseUpdate {
	return databaseUpdate{
		device: l.dir, original: l.original, playback: l.playback,
		updated: metadata, newPlayback: playback,
	}
}

func (l *itunesLibrary) newInstallation(songs []service.Song) (*installation, error) {
	p, err := l.planTransfer(songs)
	if err != nil {
		return nil, err
	}
	added := make([]itunesdb.Track, len(p.targets))
	for i, t := range p.targets {
		added[i] = itunesdb.Track{Tags: t.Tags, Path: ":" + strings.ReplaceAll(t.Path, "/", ":")}
	}
	var updated, playback []byte
	if len(added) == 0 {
		updated = bytes.Clone(l.original)
	} else if l.shuffle != nil {
		updated, playback, err = l.shuffle.Update(added)
	} else {
		updated, err = l.db.Update(added)
	}
	if err != nil {
		return nil, err
	}
	return &installation{
		lib:            l,
		musicTransfer:  p,
		databaseUpdate: l.databaseUpdate(updated, playback),
	}, nil
}

func (l *itunesLibrary) Prepare(ctx context.Context, songs []service.Song, repairs map[string]service.Song, progress service.CountProgress) (service.Batch, error) {
	p, err := l.newInstallation(songs)
	if err != nil {
		return service.Batch{}, err
	}
	batch, err := p.batch()
	if err != nil {
		return service.Batch{}, err
	}
	batch.Required += uint64(len(p.original) + len(p.updated) + len(p.playback) + len(p.newPlayback))
	if err := p.planArtwork(ctx, repairs, &batch, progress); err != nil {
		return service.Batch{}, err
	}
	batch.Install = p.install
	return batch, nil
}

func (p *installation) install(ctx context.Context, verify bool, progress service.Progress) (backup string, err error) {
	dir := p.dir
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := p.verifyOriginal(); err != nil {
		return "", err
	}
	backup, err = p.lib.backup(false)
	if err != nil {
		return backup, err
	}
	var created []createdFile
	if len(p.targets) > 0 {
		created, err = p.transfer(ctx, verify, progress)
	}
	if err == nil {
		err = p.updateDatabases(ctx, backup, progress)
	}
	if err != nil {
		if len(created) != 0 && p.verifyOriginal() == nil {
			for _, file := range created {
				err = errors.Join(err, file.remove(dir))
			}
		}
		return backup, err
	}
	p.cache.database = p.updated
	p.cache.dirty = true
	return filepath.Join(dir.Name(), backup), nil
}

func (p *installation) updateDatabases(ctx context.Context, backup string, progress service.Progress) error {
	var pending *pendingArtwork
	if p.artwork != nil {
		path, err := p.artwork.stage(ctx, p.source, p.dir, p.updated, progress)
		if err != nil {
			return err
		}
		pending, err = readArtwork(p.dir, p.updated, path)
		if err != nil {
			return err
		}
	}
	if err := progress(service.UpdatingDatabase, 0); err != nil {
		return err
	}
	if err := p.publish(ctx, backup, p.reused); err != nil {
		return err
	}
	if pending == nil {
		return nil
	}
	if err := pending.finish(ctx, p.dir, p.updated); err != nil {
		return fmt.Errorf("%w: %w", service.ErrArtworkPending, err)
	}
	return nil
}

func (l *itunesLibrary) updateSettings(ctx context.Context, updated, playback []byte) (string, error) {
	change := l.databaseUpdate(updated, playback)
	needed := len(l.original) + len(l.playback) + len(playback)
	renamed := !bytes.Equal(updated, l.original)
	if renamed {
		needed += len(updated)
	}
	if err := checkWriteSpace(l.dir, needed); err != nil {
		return "", err
	}
	if err := change.verifyOriginal(); err != nil {
		return "", err
	}
	backup, err := l.backup(false)
	if err != nil {
		return "", err
	}
	if err := change.publish(ctx, backup, nil); err != nil {
		return "", err
	}
	if renamed && len(l.cache.files) > 0 {
		l.cache.database = updated
		l.cache.dirty = true
	}
	return filepath.Join(l.dir.Name(), backup), nil
}

func (p *databaseUpdate) publish(ctx context.Context, backup string, reused map[string]fs.FileInfo) (err error) {
	dir, updated := p.device, p.updated
	var created []createdFile
	replaced := false
	defer func() {
		if replaced {
			if err != nil {
				err = &service.UnverifiedUpdate{Err: err}
			}
			return
		}
		if p.verifyOriginal() != nil {
			return
		}
		for _, file := range created {
			err = errors.Join(err, file.remove(dir))
		}
	}()
	var staged, sd createdFile
	if !bytes.Equal(updated, p.original) {
		staged, err = stageBytes(dir, databaseBase, updated)
		if err != nil {
			return err
		}
		created = append(created, staged)
	}
	if p.newPlayback != nil && !bytes.Equal(p.newPlayback, p.playback) {
		base := playbackTempBase(p.playback, updated, p.newPlayback)
		sd, err = stageBytes(dir, base, p.newPlayback)
		if err != nil {
			return err
		}
		created = append(created, sd)
		if err := verifyFile(dir, sd.path, p.newPlayback); err != nil {
			return err
		}
		if err := syncDir(dir, syncpodDir); err != nil {
			return err
		}
	}
	if err := p.checkReplacement(ctx, staged.path, reused); err != nil {
		return err
	}
	if staged.path != "" {
		if err := dir.Rename(staged.path, databasePath); err != nil {
			return err
		}
		replaced = true
	}
	if sd.path != "" {
		if replaced {
			err = syncDir(dir, itunesDir)
		}
		if err == nil {
			err = dir.Rename(sd.path, playbackPath)
		}
		if err != nil {
			return fmt.Errorf("finish interrupted iTunesSD update (backup %s): %w", backup, err)
		}
		replaced = true
	}
	if err = errors.Join(syncDir(dir, itunesDir), syncDir(dir, syncpodDir)); err == nil {
		err = verifyDatabases(dir, updated, p.newPlayback)
	}
	if err != nil {
		return fmt.Errorf("check iPod after replacing database (backup %s): %w", backup, err)
	}
	return nil
}

func (p *databaseUpdate) verifyOriginal() error {
	if err := checkLibraryPaths(p.device); err != nil {
		return err
	}
	return verifyDatabases(p.device, p.original, p.playback)
}

func verifyDatabases(dir *os.Root, metadata, playback []byte) error {
	if err := verifyFile(dir, databasePath, metadata); err != nil {
		return err
	}
	if playback != nil {
		return verifyFile(dir, playbackPath, playback)
	}
	return nil
}

func (p *databaseUpdate) checkReplacement(ctx context.Context, staged string, reused map[string]fs.FileInfo) error {
	if staged != "" {
		if err := verifyFile(p.device, staged, p.updated); err != nil {
			return err
		}
	}
	for path, before := range reused {
		info, err := statRegularFile(p.device, path, int(before.Size()))
		if err != nil {
			return err
		}
		if !unchangedFile(before, info) {
			return fmt.Errorf("reused file changed: %s", path)
		}
	}
	if err := p.verifyOriginal(); err != nil {
		return err
	}
	return ctx.Err()
}
