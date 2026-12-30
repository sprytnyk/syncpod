package repository

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"

	"syncpod/internal/itunesdb"
	"syncpod/internal/parallel"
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

func (p *installation) planArtwork(ctx context.Context, repairs map[string]service.Song, batch *service.Batch, progress service.CountProgress) error {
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
	if p.lib.artworkPreview != nil {
		art.original = p.lib.artworkPreview
	} else if err == nil {
		art.original, err = readRegular(p.dir, artworkPath)
	}
	if errors.Is(err, fs.ErrNotExist) {
		if !p.lib.db.VideoLayout() {
			return nil
		}
	} else if err != nil {
		return err
	}
	if err := art.assignSlots(ctx, p.source, covers, progress); err != nil {
		return err
	}
	art.updated, art.sizes, err = itunesdb.LinkArtwork(p.updated, art.original, covers)
	if err != nil {
		return err
	}
	for _, format := range itunesdb.VideoFormats() {
		name := artworkDir + "/" + format.Filename()
		size := art.sizes[format.ID]
		added := uint64(len(art.songs) * format.Size())
		batch.Required += added
		if size != 0 {
			batch.Required += added
		}
		if p.lib.artworkPreview != nil {
			continue
		}
		if size == 0 {
			if _, err := p.dir.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("unexpected thumbnail file at %s", name)
			}
		} else if _, err := statRegularFile(p.dir, name, size); err != nil {
			return err
		}
	}
	batch.Required += uint64(len(art.original) + len(art.updated))
	batch.Covers = len(art.songs)
	p.artwork = &art
	return nil
}

func (a *artworkUpdate) assignSlots(ctx context.Context, source *os.Root, covers []itunesdb.Cover, progress service.CountProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := progress(0, len(covers)); err != nil {
		return err
	}
	first := make(map[[sha256.Size]byte]int)
	for i, song := range a.songs {
		if _, ok := first[song.CoverDigest]; !ok {
			first[song.CoverDigest] = i
		}
	}
	render := func(i int) ([2][]byte, error) {
		song := a.songs[i]
		if first[song.CoverDigest] != i {
			return [2][]byte{}, nil
		}
		return loadThumbnails(source, song)
	}
	slots := thumbnailSlots{
		byDigest: make(map[[sha256.Size]byte]int),
		songs:    make([]service.Song, 0, len(first)),
	}
	i := 0
	for pair, err := range parallel.Ordered(ctx, len(a.songs), render) {
		if err != nil {
			return err
		}
		song := a.songs[i]
		if j := first[song.CoverDigest]; j != i {
			covers[i].Slot = covers[j].Slot
		} else {
			slot, err := slots.add(source, song, pair)
			if err != nil {
				return err
			}
			covers[i].Slot = slot
		}
		i++
		if err := progress(i, len(covers)); err != nil {
			return err
		}
	}
	a.songs = slots.songs
	return ctx.Err()
}

type thumbnailSlots struct {
	byDigest map[[sha256.Size]byte]int
	songs    []service.Song
}

func (s *thumbnailSlots) add(source *os.Root, song service.Song, pair [2][]byte) (int, error) {
	key := [sha256.Size]byte(checksum(pair[:]...))
	if slot, ok := s.byDigest[key]; ok {
		prior, err := loadThumbnails(source, s.songs[slot])
		if err != nil {
			return 0, err
		}
		if bytes.Equal(prior[0], pair[0]) && bytes.Equal(prior[1], pair[1]) {
			return slot, nil
		}
	}
	slot := len(s.songs)
	s.byDigest[key] = slot
	s.songs = append(s.songs, song)
	return slot, nil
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

type stagedThumbnail struct {
	file *os.File
	hash hash.Hash
}

func (a *artworkUpdate) stage(ctx context.Context, source, dir *os.Root, metadata []byte, progress service.Progress) (string, error) {
	if err := dir.Mkdir(artworkDir, 0755); err == nil {
		if err := syncDir(dir, "iPod_Control"); err != nil {
			return "", err
		}
	} else if !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	if err := a.verify(dir); err != nil {
		return "", err
	}
	if a.original != nil {
		if err := backupFile(dir, artworkBase+backupSuffix(a.original), a.original); err != nil {
			return "", err
		}
	}
	id := rand.Text()
	var files []stagedThumbnail
	for _, format := range itunesdb.VideoFormats() {
		name := thumbnailTemp(format, id)
		f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return "", err
		}
		defer f.Close()
		files = append(files, stagedThumbnail{f, sha256.New()})
	}
	if err := a.writeThumbnails(ctx, source, files, progress); err != nil {
		return "", err
	}
	var digests []byte
	for _, f := range files {
		if err := f.file.Sync(); err != nil {
			return "", err
		}
		digests = f.hash.Sum(digests)
	}
	staged, err := stageBytes(dir, a.tempBase(metadata, digests, id), a.updated)
	if err != nil {
		return "", err
	}
	if err := verifyFile(dir, staged.path, a.updated); err != nil {
		return "", err
	}
	if err := syncDir(dir, syncpodDir); err != nil {
		return "", err
	}
	return staged.path, nil
}

func (a *artworkUpdate) writeThumbnails(ctx context.Context, source *os.Root, files []stagedThumbnail, progress service.Progress) error {
	if err := progress(service.WritingArtwork, 0); err != nil {
		return err
	}
	render := func(i int) ([2][]byte, error) {
		return loadThumbnails(source, a.songs[i])
	}
	done := 0
	for pair, err := range parallel.Ordered(ctx, len(a.songs), render) {
		if err != nil {
			return err
		}
		for j, f := range files {
			if _, err := io.MultiWriter(f.file, f.hash).Write(pair[j]); err != nil {
				return err
			}
		}
		done++
		if err := progress(service.WritingArtwork, done); err != nil {
			return err
		}
	}
	return ctx.Err()
}
