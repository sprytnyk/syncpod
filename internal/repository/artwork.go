package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

const (
	artworkDir  = "iPod_Control/Artwork"
	artworkPath = artworkDir + "/ArtworkDB"
	artworkBase = syncpodDir + "/ArtworkDB"
)

type artworkUpdate struct {
	original, updated []byte
	songs             []service.Song
	sizes             map[int]int
}

func (p *installation) planArtwork(repairs map[string]service.Song, batch *service.Batch) error {
	if p.lib.shuffle != nil {
		return nil
	}
	var art artworkUpdate
	var covers []itunesdb.Cover
	add := func(i int, s service.Song) {
		if s.CoverSize <= 0 {
			return
		}
		covers = append(covers, itunesdb.Cover{Track: i, Size: s.CoverSize})
		art.songs = append(art.songs, s)
	}
	for i, t := range p.tracks {
		song, ok := repairs[t.Path]
		if !ok {
			continue
		}
		info, err := statRegularFile(p.dir, t.Path, t.Size)
		if err != nil {
			return err
		}
		p.reused[t.Path] = info
		add(i, song)
	}
	for i, s := range p.songs {
		add(i+len(p.tracks), s)
	}
	if len(covers) == 0 {
		return nil
	}
	err := checkPath(p.dir, artworkDir, fs.ModeDir)
	if err == nil {
		art.original, err = readRegular(p.dir, artworkPath)
	}
	if errors.Is(err, fs.ErrNotExist) {
		if !p.lib.db.VideoLayout() {
			return nil
		}
	} else if err != nil {
		return err
	}
	art.updated, art.sizes, err = itunesdb.LinkArtwork(p.updated, art.original, covers)
	if err != nil {
		return err
	}
	for _, format := range itunesdb.VideoFormats() {
		name := artworkDir + "/" + format.Filename()
		size := art.sizes[format.ID]
		if size == 0 {
			if _, err := p.dir.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("unexpected thumbnail file at %s", name)
			}
		} else if _, err := statRegularFile(p.dir, name, size); err != nil {
			return err
		}
		batch.Required += uint64(len(covers) * format.Size())
	}
	batch.Required += uint64(len(art.original) + len(art.updated))
	batch.Covers = len(covers)
	p.artwork = &art
	return nil
}

func (a *artworkUpdate) verify(dir *os.Root) error {
	if err := checkPath(dir, artworkDir, fs.ModeDir); err != nil {
		return err
	}
	if a.original != nil {
		return verifyFile(dir, artworkPath, a.original)
	}
	if _, err := dir.Lstat(artworkPath); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("unexpected ArtworkDB")
	}
	return nil
}

func (a *artworkUpdate) install(ctx context.Context, source, dir *os.Root, progress service.Progress) (err error) {
	if err := dir.Mkdir(artworkDir, 0755); err == nil {
		if err := syncDir(dir, "iPod_Control"); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := a.verify(dir); err != nil {
		return err
	}
	if a.original != nil {
		if err := backupFile(dir, artworkBase+backupSuffix(a.original), a.original); err != nil {
			return err
		}
	}
	staged, err := stageBytes(dir, artworkBase, a.updated)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			err = errors.Join(err, staged.remove(dir))
		}
	}()
	if err := verifyFile(dir, staged.path, a.updated); err != nil {
		return err
	}
	var files []*thumbnailFile
	for _, format := range itunesdb.VideoFormats() {
		f, err := openThumbnail(dir, format, a.sizes[format.ID])
		if err != nil {
			return err
		}
		files = append(files, f)
		defer func() { err = errors.Join(err, f.finish(dir, published)) }()
	}
	if err := a.writeFrames(ctx, source, files, progress); err != nil {
		return err
	}
	if err := syncDir(dir, artworkDir); err != nil {
		return err
	}
	if err := progress(service.UpdatingDatabase, 0); err != nil {
		return err
	}
	if err := a.verify(dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, f := range files {
		if err := f.check(dir); err != nil {
			return err
		}
	}
	if err := dir.Rename(staged.path, artworkPath); err != nil {
		return err
	}
	published = true
	if err := syncDir(dir, artworkDir); err != nil {
		return err
	}
	return verifyFile(dir, artworkPath, a.updated)
}

type thumbnailFile struct {
	file                    *os.File
	name                    string
	side, original, written int
}

func openThumbnail(dir *os.Root, format itunesdb.ThumbnailFormat, size int) (*thumbnailFile, error) {
	name := artworkDir + "/" + format.Filename()
	flags := os.O_WRONLY | os.O_APPEND
	if size == 0 {
		flags |= os.O_CREATE | os.O_EXCL
	} else if _, err := statRegularFile(dir, name, size); err != nil {
		return nil, err
	}
	f, err := dir.OpenFile(name, flags, 0644)
	if err != nil {
		return nil, err
	}
	return &thumbnailFile{file: f, name: name, side: format.Side, original: size}, nil
}

func (f *thumbnailFile) check(dir *os.Root) error {
	info, err := statRegularFile(dir, f.name, f.original+f.written)
	if err != nil {
		return err
	}
	opened, err := f.file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return fmt.Errorf("thumbnail file replaced: %s", f.name)
	}
	return nil
}

func (f *thumbnailFile) finish(dir *os.Root, published bool) error {
	if published {
		return f.file.Close()
	}
	if err := f.check(dir); err != nil {
		return errors.Join(err, f.file.Close())
	}
	if f.original == 0 {
		return errors.Join(f.file.Close(), dir.Remove(f.name))
	}
	return errors.Join(f.file.Truncate(int64(f.original)), f.file.Sync(), f.file.Close())
}

func (a *artworkUpdate) writeFrames(ctx context.Context, source *os.Root, files []*thumbnailFile, progress service.Progress) error {
	if err := progress(service.WritingArtwork, 0); err != nil {
		return err
	}
	for i, s := range a.songs {
		if err := ctx.Err(); err != nil {
			return err
		}
		img, err := loadCover(source, s)
		if err != nil {
			return fmt.Errorf("read cover for %s: %w", s.Source, err)
		}
		for _, f := range files {
			n, err := f.file.Write(thumbnail(img, f.side))
			f.written += n
			if err != nil {
				return err
			}
		}
		if err := progress(service.WritingArtwork, i+1); err != nil {
			return err
		}
	}
	for _, f := range files {
		if err := f.file.Sync(); err != nil {
			return err
		}
	}
	return nil
}
