package itunesdb

import (
	"errors"
	"slices"
)

type Artwork struct {
	Empty      []byte
	Thumbnails map[int]int
}

func ClearArtwork(data []byte) (Artwork, error) {
	invalid := errors.New("unsupported or damaged ArtworkDB")
	root, extra, err := take(data, "mhfd", 32)
	if err != nil || len(extra) != 0 || root.num(16) != 6 || root.num(20) != 3 {
		return Artwork{}, invalid
	}
	sets, rest, err := records(root.body(), "mhsd", 3, 16)
	if err != nil || len(rest) != 0 {
		return Artwork{}, invalid
	}
	for i, tag := range []string{"mhli", "mhla", "mhlf"} {
		list := sets[i].body()
		if sets[i].kind() != i+1 || !list.validList(tag) {
			return Artwork{}, invalid
		}
	}
	albums := sets[1].body()
	if albums.num(8) != 0 || len(albums.body()) != 0 {
		return Artwork{}, invalid
	}
	formats := sets[2].body()
	files, rest, err := records(formats.body(), "mhif", 2, 24)
	if err != nil || len(rest) != 0 || formats.num(8) != 2 {
		return Artwork{}, invalid
	}
	frameSize := map[int]int{1028: 20000, 1029: 80000}
	offsets := make(map[int]map[int]bool)
	for _, f := range files {
		id := f.num(16)
		if frameSize[id] == 0 || frameSize[id] != f.num(20) || offsets[id] != nil {
			return Artwork{}, invalid
		}
		offsets[id] = make(map[int]bool)
	}
	images := sets[0].body()
	items, rest, err := records(images.body(), "mhii", images.num(8), 28)
	if err != nil || len(rest) != 0 {
		return Artwork{}, invalid
	}
	for _, item := range items {
		props, rest, err := records(item.body(), "mhod", item.num(12), 16)
		if err != nil || len(rest) != 0 {
			return Artwork{}, invalid
		}
		for _, prop := range props {
			if prop.kind() == 6 {
				continue
			}
			thumb, rest, err := take(prop.body(), "mhni", 28)
			if prop.kind() != 2 || err != nil || len(rest) != 0 {
				return Artwork{}, invalid
			}
			id, offset := thumb.num(16), thumb.num(20)
			size := frameSize[id]
			if size == 0 || thumb.num(24) != size || offset%size != 0 || offsets[id][offset] {
				return Artwork{}, invalid
			}
			offsets[id][offset] = true
		}
	}
	sizes := make(map[int]int)
	for id, frames := range offsets {
		for i := range len(frames) {
			if !frames[i*frameSize[id]] {
				return Artwork{}, invalid
			}
			sizes[id] += frameSize[id]
		}
	}
	list := slices.Clone(images.header())
	list.put(8, 0)
	empty := append(slices.Clone(sets[0].header()), list...)
	out := slices.Concat(root.header(), empty.complete(), sets[1], sets[2])
	return Artwork{Empty: out.complete(), Thumbnails: sizes}, nil
}
