package repository

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"os"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

const maxCoverPixels = 16_000_000

func attachedPicture(data []byte) ([]byte, bool) {
	if len(data) < 4 || data[0] > 3 {
		return nil, false
	}
	_, picture, ok := bytes.Cut(data[1:], []byte{0})
	if !ok || len(picture) < 2 {
		return nil, false
	}
	front := picture[0] == 3
	step := 1
	if data[0] == 1 || data[0] == 2 {
		step = 2
	}
	rest := picture[1:]
	for len(rest) >= step {
		if rest[0] == 0 && rest[step-1] == 0 {
			pic := rest[step:]
			cfg, _, err := image.DecodeConfig(bytes.NewReader(pic))
			if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxCoverPixels/cfg.Height {
				return nil, false
			}
			return pic, front
		}
		rest = rest[step:]
	}
	return nil, false
}

func loadCover(src *os.Root, song service.Song) (image.Image, error) {
	f, err := src.Open(song.Source)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	pic, err := readTags(&song.Tags, bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	if len(pic) != song.CoverSize || sha256.Sum256(pic) != song.CoverDigest {
		return nil, errors.New("source artwork changed")
	}
	img, _, err := image.Decode(bytes.NewReader(pic))
	return img, err
}

func loadThumbnails(src *os.Root, song service.Song) ([2][]byte, error) {
	var pair [2][]byte
	img, err := loadCover(src, song)
	if err != nil {
		return pair, fmt.Errorf("read cover for %s: %w", song.Source, err)
	}
	for i, format := range itunesdb.VideoFormats() {
		pair[i] = thumbnail(img, format.Side)
	}
	return pair, nil
}

func thumbnail(img image.Image, side int) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	size := max(w, h)
	width, height := max(1, w*side/size), max(1, h*side/size)
	left, top := (side-width)/2, (side-height)/2
	frame := make([]byte, side*side*2)
	rgba, _ := img.(image.RGBA64Image)
	for y := range height {
		sy := b.Min.Y + (2*y+1)*h/(2*height)
		for x := range width {
			sx := b.Min.X + (2*x+1)*w/(2*width)
			var r, g, blue uint32
			if rgba != nil {
				r, g, blue, _ = rgba.RGBA64At(sx, sy).RGBA()
			} else {
				r, g, blue, _ = img.At(sx, sy).RGBA()
			}
			pixel := uint16(r>>11)<<11 | uint16(g>>10)<<5 | uint16(blue>>11)
			offset := ((top+y)*side + left + x) * 2
			binary.LittleEndian.PutUint16(frame[offset:], pixel)
		}
	}
	return frame
}
