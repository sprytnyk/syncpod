package repository

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func (l *itunesLibrary) PendingArtwork() service.ArtworkRecovery {
	if l.artworkTemp == "" {
		return nil
	}
	return func(ctx context.Context, dryRun bool) error {
		pending, err := readArtwork(l.dir, l.original, l.artworkTemp)
		if err != nil {
			return err
		}
		if dryRun {
			l.artworkPreview = pending.updated
			return nil
		}
		if err := pending.finish(ctx, l.dir, l.original); err != nil {
			return err
		}
		l.artworkTemp = ""
		l.artworkPreview = nil
		return nil
	}
}

func thumbnailTemp(format itunesdb.ThumbnailFormat, id string) string {
	return syncpodDir + "/" + format.Filename() + "." + id + ".tmp"
}

func artworkPrefix(metadata []byte) string {
	return fmt.Sprintf("%s.%x.", artworkBase, sha256.Sum256(metadata))
}

func (a *artworkUpdate) tempBase(metadata, digests []byte, id string) string {
	digest := checksum(checksum(a.original), a.updated, digests)
	return fmt.Sprintf("%s%x.%s", artworkPrefix(metadata), digest, id)
}

func findArtwork(dir *os.Root, metadata []byte) (string, error) {
	entries, err := fs.ReadDir(dir.FS(), syncpodDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var prefix, found string
	for _, entry := range entries {
		path := syncpodDir + "/" + entry.Name()
		if !strings.HasPrefix(path, artworkBase+".") || !tempPath.MatchString(path) {
			continue
		}
		if prefix == "" {
			prefix = artworkPrefix(metadata)
		}
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		if found != "" {
			return "", errors.New("found multiple unfinished album cover updates")
		}
		found = path
	}
	return found, nil
}

type thumbnailAppend struct {
	name, temp   string
	start, end   int
	info, staged fs.FileInfo
	digest       [sha256.Size]byte
}

func (f thumbnailAppend) written() int64 {
	if f.info == nil {
		return 0
	}
	return f.info.Size() - int64(f.start)
}

func copyThumbnailRange(dst io.Writer, src *os.File, offset, size int64) error {
	_, err := io.CopyN(dst, io.NewSectionReader(src, offset, size), size)
	return err
}

func (f *thumbnailAppend) check(dir *os.Root) error {
	info, err := dir.Lstat(f.name)
	if errors.Is(err, fs.ErrNotExist) && f.start == 0 {
		info = nil
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() || info.Size() < int64(f.start) || info.Size() > int64(f.end) {
		return fmt.Errorf("unexpected thumbnail file at %s", f.name)
	}
	f.info = info
	h := sha256.New()
	written := f.written()
	if written > 0 {
		live, err := dir.Open(f.name)
		if err != nil {
			return err
		}
		defer live.Close()
		if err := copyThumbnailRange(h, live, int64(f.start), written); err != nil {
			return err
		}
	}
	remaining := int64(f.end-f.start) - written
	if remaining > 0 {
		f.staged, err = statRegularFile(dir, f.temp, f.end-f.start)
		if err != nil {
			return err
		}
		tmp, err := dir.Open(f.temp)
		if err != nil {
			return err
		}
		defer tmp.Close()
		if err := copyThumbnailRange(h, tmp, written, remaining); err != nil {
			return err
		}
	}
	copy(f.digest[:], h.Sum(nil))
	return nil
}

func (f thumbnailAppend) finish(dir *os.Root) error {
	if f.staged != nil {
		info, err := dir.Lstat(f.temp)
		if err != nil {
			return err
		}
		if !unchangedFile(f.staged, info) {
			return fmt.Errorf("staged thumbnail replaced: %s", f.temp)
		}
	}
	if f.info == nil {
		return publishSong(dir, f.temp, f.name)
	}
	info, err := statRegularFile(dir, f.name, int(f.info.Size()))
	if err != nil {
		return err
	}
	if !unchangedFile(f.info, info) {
		return fmt.Errorf("thumbnail replaced: %s", f.name)
	}
	if info.Size() == int64(f.end) {
		return nil
	}
	src, err := dir.Open(f.temp)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := dir.OpenFile(f.name, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	current, err := dst.Stat()
	if err == nil && !unchangedFile(info, current) {
		err = fmt.Errorf("thumbnail replaced: %s", f.name)
	}
	if err == nil {
		err = copyThumbnailRange(dst, src, f.written(), int64(f.end)-info.Size())
	}
	return errors.Join(err, dst.Sync(), dst.Close())
}

type pendingArtwork struct {
	artworkUpdate
	path  string
	files []thumbnailAppend
}

func readArtwork(dir *os.Root, metadata []byte, path string) (*pendingArtwork, error) {
	if err := checkPath(dir, artworkDir, fs.ModeDir); err != nil {
		return nil, err
	}
	a := &pendingArtwork{path: path}
	var err error
	a.original, err = readRegular(dir, artworkPath)
	if err == nil {
		index, err := itunesdb.ClearArtwork(a.original)
		if err != nil {
			return nil, err
		}
		a.sizes = index.Thumbnails
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	a.updated, err = readRegular(dir, path)
	if err != nil {
		return nil, err
	}
	index, err := itunesdb.ClearArtwork(a.updated)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(path, ".")
	id := parts[len(parts)-3]
	var digests []byte
	for _, format := range itunesdb.VideoFormats() {
		f := thumbnailAppend{
			name:  artworkDir + "/" + format.Filename(),
			temp:  thumbnailTemp(format, id),
			start: a.sizes[format.ID],
			end:   index.Thumbnails[format.ID],
		}
		if f.end <= f.start {
			return nil, errors.New("invalid thumbnail size")
		}
		if err := f.check(dir); err != nil {
			return nil, err
		}
		digests = append(digests, f.digest[:]...)
		a.files = append(a.files, f)
	}
	if !strings.HasPrefix(path, a.tempBase(metadata, digests, id)+".") {
		return nil, errors.New("album cover index or thumbnail changed during sync")
	}
	return a, nil
}

func (a *pendingArtwork) finish(ctx context.Context, dir *os.Root, metadata []byte) error {
	if err := verifyFile(dir, databasePath, metadata); err != nil {
		return err
	}
	if err := a.verify(dir); err != nil {
		return err
	}
	for _, f := range a.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f.finish(dir); err != nil {
			return err
		}
	}
	if err := syncDir(dir, artworkDir); err != nil {
		return err
	}
	if err := a.verify(dir); err != nil {
		return err
	}
	if err := verifyFile(dir, a.path, a.updated); err != nil {
		return err
	}
	if err := dir.Rename(a.path, artworkPath); err != nil {
		return err
	}
	if err := errors.Join(syncDir(dir, artworkDir), syncDir(dir, syncpodDir), verifyFile(dir, artworkPath, a.updated)); err != nil {
		return err
	}
	for _, f := range a.files {
		if f.info != nil && f.staged != nil {
			if err := dir.Remove(f.temp); err != nil {
				return err
			}
		}
	}
	return nil
}
