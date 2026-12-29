package itunesdb

import (
	"errors"
	"math"

	"syncpod/internal/music"
)

const (
	mp3Marker           = 0x4d503320
	musicType           = 1
	legacyTrackHeader   = 584
	extendedTrackHeader = 624
)

type Track struct {
	id           int
	composer     string
	PersistentID uint64
	Path         string
	music.Tags
}

func readTrack(r record) (Track, error) {
	t := Track{id: r.num(16), PersistentID: le.Uint64(r[112:])}
	t.VBR = le.Uint16(r[28:]) == 0x101
	t.Size, t.Duration, t.Number, t.Year = r.num(36), r.num(40), r.num(44), r.num(52)
	t.Bitrate, t.Rate, t.Disc = r.num(56), r.num(60)>>16, r.num(92)
	t.Gapless = music.Gapless{Delay: r.num(184), Samples: le.Uint64(r[188:]), Padding: r.num(200)}
	props, rest, err := records(r.body(), "mhod", r.num(12), 16)
	if err != nil || len(rest) > 0 {
		return t, errors.New("bad track metadata")
	}
	fields := map[int]*string{
		1: &t.Title, 2: &t.Path, 3: &t.Album,
		4: &t.Artist, 5: &t.Genre, 12: &t.composer,
	}
	for _, p := range props {
		field := fields[p.kind()]
		if field != nil {
			*field, err = p.text()
			if err != nil {
				return t, err
			}
		}
	}
	return t, nil
}

func (t *Track) encode(album, artist int, db *Database) record {
	size := legacyTrackHeader
	if db.extended {
		size = extendedTrackHeader
	}
	r := newRecord("mhit", size)
	r.put(16, t.id)
	r.put(20, 1)
	r.put(24, mp3Marker)
	r[29] = 1
	if t.VBR {
		r[28] = 1
	}
	r.put(36, t.Size)
	r.put(40, t.Duration)
	r.put(44, t.Number)
	r.put(52, t.Year)
	r.put(56, t.Bitrate)
	r.put(60, t.Rate<<16)
	r.put(92, t.Disc)
	t.PersistentID = randomID(r, 112)
	r.put(124, 0xffff0000)
	r.put(136, int(math.Float32bits(float32(t.Rate))))
	r.put(144, 12)
	r.put(176, 65536)
	if g := t.Gapless; g.Samples != 0 {
		r.put(184, g.Delay)
		le.PutUint64(r[188:], g.Samples)
		r.put(200, g.Padding)
		r.put(204, 1)
	}
	r.put(208, musicType)
	r.put(288, album)
	if db.extended {
		r[124] = 1
		r.put(164, 2)
		r.put(256, 1)
		r.put(500, t.id+1)
		r.put(524, 2)
	} else {
		copy(r[168:176], r[112:120])
		copy(r[292:300], db.header[36:44])
	}
	r.put(300, t.Size)
	r.put(308, 0x80808080)
	r.put(312, 0x8080)
	r.put(360, 1)
	r.put(480, artist)
	for _, p := range []struct {
		k int
		s string
	}{{1, t.Title}, {4, t.Artist}, {3, t.Album}, {6, "MPEG audio file"}, {2, t.Path}, {5, t.Genre}} {
		if p.s != "" {
			r = append(r, textRecord(p.k, p.s)...)
			r.put(12, r.num(12)+1)
		}
	}
	return r.complete()
}
