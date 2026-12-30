package repository

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"slices"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func BenchmarkArtwork(b *testing.B) {
	src, err := os.OpenRoot(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer src.Close()
	songs := benchmarkSongs(b, src)
	b.Run("Prepare", func(b *testing.B) {
		for b.Loop() {
			art := artworkUpdate{songs: slices.Clone(songs)}
			covers := make([]itunesdb.Cover, len(songs))
			if err := art.assignSlots(b.Context(), src, covers, ignoreCount); err != nil {
				b.Fatal(err)
			}
			if len(art.songs) != len(songs) {
				b.Fatal("expected distinct covers")
			}
		}
	})
	b.Run("Write", func(b *testing.B) {
		var files []stagedThumbnail
		for _, format := range itunesdb.VideoFormats() {
			file, err := src.Create(format.Filename())
			if err != nil {
				b.Fatal(err)
			}
			defer file.Close()
			files = append(files, stagedThumbnail{file, sha256.New()})
		}
		art := artworkUpdate{songs: songs}
		for b.Loop() {
			for _, f := range files {
				if _, err := f.file.Seek(0, io.SeekStart); err != nil {
					b.Fatal(err)
				}
			}
			if err := art.writeThumbnails(b.Context(), src, files, ignoreProgress); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func benchmarkSongs(b *testing.B, src *os.Root) []service.Song {
	b.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 800, 800))
	songs := make([]service.Song, 32)
	for i := range songs {
		for p := 0; p < len(img.Pix); p += 4 {
			x, y := p/4%800, p/4/800
			copy(img.Pix[p:], []byte{byte(x + 7*i), byte(y), byte(x * y / 256), 255})
		}
		var pic bytes.Buffer
		if err := jpeg.Encode(&pic, img, nil); err != nil {
			b.Fatal(err)
		}
		data := append([]byte("\x00image/jpeg\x00\x03\x00"), pic.Bytes()...)
		name := fmt.Sprintf("%d.mp3", i)
		if err := src.WriteFile(name, mp3WithPicture(3, 3, data), 0600); err != nil {
			b.Fatal(err)
		}
		song, err := metadata(src, name)
		if err != nil {
			b.Fatal(err)
		}
		songs[i] = song
	}
	return songs
}
