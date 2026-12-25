package repository

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

type library struct {
	source, dir *os.Root
	original    []byte
	db          *itunesdb.Database
	cache       *trackCache
}

func Open(source, mount string) (service.Repository, error) {
	return openLibrary(source, mount, openDevice)
}

func openLibrary(source, mount string, open func(string) (*os.Root, error)) (service.Repository, error) {
	src, err := os.OpenRoot(source)
	if err != nil {
		return nil, err
	}
	dir, err := open(mount)
	if err != nil {
		src.Close()
		return nil, err
	}
	lib, err := loadLibrary(src, dir)
	if err != nil {
		dir.Close()
		src.Close()
		return nil, err
	}
	return lib, nil
}

func loadLibrary(source, dir *os.Root) (*library, error) {
	original, err := load(dir)
	if err != nil {
		return nil, err
	}
	db, err := itunesdb.Parse(original)
	if err != nil {
		return nil, err
	}
	lib := &library{source: source, dir: dir, original: original, db: db, cache: loadCache(dir, original)}
	if !lib.cache.loaded {
		lib.recoverMissingTracks()
	}
	return lib, nil
}

func (l *library) recoverMissingTracks() {
	backups, err := fs.Glob(l.dir.FS(), databasePath+".*.bak")
	if err == nil && len(backups) == 0 {
		return
	}
	for _, track := range l.db.Tracks {
		path := trackPath(track)
		if !validTrackPath(path) || !strings.HasSuffix(strings.ToLower(path), ".mp3") {
			continue
		}
		if _, err := statRegularFile(l.dir, path, track.Size); err != nil {
			l.cache.markMissing(path, track.Size)
		}
	}
}

func (l *library) Close() error {
	return errors.Join(l.dir.Close(), l.source.Close())
}

func (l *library) Name() string {
	return l.dir.Name()
}

func (l *library) Tracks() []itunesdb.Track {
	return l.db.Tracks
}

func (l *library) SaveCache() error {
	return l.cache.save(l.dir)
}

type installation struct {
	*library
	songs   []service.Song
	targets []itunesdb.Track
	reused  map[string]fs.FileInfo
	updated []byte
}

func (l *library) newInstallation(songs []service.Song) (*installation, error) {
	p := &installation{library: l, songs: songs}
	var err error
	p.targets, err = p.destinations()
	if err != nil {
		return nil, err
	}
	p.updated, err = l.db.Update(p.targets)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (l *library) Prepare(songs []service.Song) (service.Batch, error) {
	p, err := l.newInstallation(songs)
	if err != nil {
		return service.Batch{}, err
	}
	free, err := freeSpace(l.dir.Name())
	if err != nil {
		return service.Batch{}, err
	}
	batch := service.Batch{
		Required:  uint64(len(l.original) + len(p.updated)),
		Free:      free,
		Install:   p.install,
		Transfers: make([]service.Transfer, len(p.targets)),
	}
	for i, t := range p.targets {
		path := trackPath(t)
		reused := p.reused[path] != nil
		if !reused {
			batch.Required += uint64(t.Size)
		}
		batch.Transfers[i] = service.Transfer{Source: songs[i].Source, Destination: path, Reused: reused}
	}
	return batch, nil
}
