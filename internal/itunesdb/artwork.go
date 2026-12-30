package itunesdb

import (
	"errors"
	"slices"
)

type Artwork struct {
	Empty      []byte
	Thumbnails map[int]int
}

type artworkIndex struct {
	root, images, albums, formats record
	next                          int
	sizes                         map[int]int
}

func parseArtwork(data []byte) (artworkIndex, error) {
	invalid := errors.New("unsupported or damaged ArtworkDB")
	root, extra, err := take(data, "mhfd", 32)
	if err != nil || len(extra) != 0 || root.num(16) != 6 || root.num(20) != 3 {
		return artworkIndex{}, invalid
	}
	sets, rest, err := records(root.body(), "mhsd", 3, 16)
	if err != nil || len(rest) != 0 {
		return artworkIndex{}, invalid
	}
	for i, tag := range []string{"mhli", "mhla", "mhlf"} {
		list := sets[i].body()
		if sets[i].kind() != i+1 || !list.validList(tag) {
			return artworkIndex{}, invalid
		}
	}
	albums := sets[1].body()
	if albums.num(8) != 0 || len(albums.body()) != 0 {
		return artworkIndex{}, invalid
	}
	formats := sets[2].body()
	files, rest, err := records(formats.body(), "mhif", 2, 24)
	if err != nil || len(rest) != 0 || formats.num(8) != 2 {
		return artworkIndex{}, invalid
	}
	video := VideoFormats()
	byID := map[int]int{video[0].ID: 0, video[1].ID: 1}
	if files[0].num(16) == files[1].num(16) {
		return artworkIndex{}, invalid
	}
	for _, f := range files {
		i, ok := byID[f.num(16)]
		if !ok || f.num(20) != video[i].Size() {
			return artworkIndex{}, invalid
		}
	}
	images := sets[0].body()
	items, rest, err := records(images.body(), "mhii", images.num(8), 28)
	if err != nil || len(rest) != 0 {
		return artworkIndex{}, invalid
	}
	next := max(100, root.num(28))
	offsets := [2]map[int][2]int{{}, {}}
	for _, item := range items {
		next = max(next, item.num(16)+1)
		props, rest, err := records(item.body(), "mhod", item.num(12), 16)
		if err != nil || len(rest) != 0 {
			return artworkIndex{}, invalid
		}
		pair := [2]int{-1, -1}
		for _, prop := range props {
			if prop.kind() == 6 {
				continue
			}
			thumb, rest, err := take(prop.body(), "mhni", 28)
			if prop.kind() != 2 || err != nil || len(rest) != 0 {
				return artworkIndex{}, invalid
			}
			i, ok := byID[thumb.num(16)]
			size, offset := video[i].Size(), thumb.num(20)
			if !ok || pair[i] != -1 || thumb.num(24) != size || offset%size != 0 {
				return artworkIndex{}, invalid
			}
			pair[i] = offset
		}
		for i, offset := range pair {
			if offset < 0 {
				continue
			}
			if prior, ok := offsets[i][offset]; ok && (prior != pair || pair[0] < 0 || pair[1] < 0) {
				return artworkIndex{}, invalid
			}
			offsets[i][offset] = pair
		}
	}
	sizes := make(map[int]int)
	for i, frames := range offsets {
		format := video[i]
		for slot := range len(frames) {
			if _, ok := frames[slot*format.Size()]; !ok {
				return artworkIndex{}, invalid
			}
		}
		if len(frames) > 0 {
			sizes[format.ID] = len(frames) * format.Size()
		}
	}
	return artworkIndex{root: root, images: sets[0], albums: sets[1], formats: sets[2], next: next, sizes: sizes}, nil
}

func ClearArtwork(data []byte) (Artwork, error) {
	index, err := parseArtwork(data)
	if err != nil {
		return Artwork{}, err
	}
	list := slices.Clone(index.images.body().header())
	list.put(8, 0)
	empty := append(slices.Clone(index.images.header()), list...)
	out := slices.Concat(index.root.header(), empty.complete(), index.albums, index.formats)
	return Artwork{Empty: out.complete(), Thumbnails: index.sizes}, nil
}
