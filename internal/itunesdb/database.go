package itunesdb

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
)

type section struct {
	raw, list record
	items     []record
}

func (s *section) render() record {
	r := slices.Clone(s.raw.header())
	list := slices.Clone(s.list.header())
	list.put(8, len(s.items))
	r = append(r, list...)
	for _, item := range s.items {
		r = append(r, item...)
	}
	return r.complete()
}

type Database struct {
	header   record
	order    []int
	sections map[int]*section
	Tracks   []Track
	ids      map[int]bool
	maxID    int
}

func (db *Database) SameLibrary(other *Database) bool {
	return bytes.Equal(db.header[24:32], other.header[24:32]) && bytes.Equal(db.header[36:44], other.header[36:44])
}

func Parse(data []byte) (*Database, error) {
	root, extra, err := take(data, "mhbd", 244)
	if err != nil || len(extra) != 0 {
		return nil, errors.New("invalid iTunesDB header or size")
	}
	if root.num(16) != 48 || root.num(12) != 1 || le.Uint16(root[48:]) != 0 || !bytes.Equal(root[88:108], make([]byte, 20)) {
		return nil, errors.New("unsupported iTunesDB version or protected database")
	}
	sets, rest, err := records(root.body(), "mhsd", root.num(20), 16)
	if err != nil || len(rest) > 0 {
		return nil, errors.New("invalid database sections")
	}
	db := &Database{header: root.header(), sections: make(map[int]*section), ids: make(map[int]bool), maxID: 51}
	for _, set := range sets {
		kind := set.kind()
		if db.sections[kind] != nil {
			return nil, fmt.Errorf("duplicate database section %d", kind)
		}
		s := &section{raw: set, list: set.body()}
		db.sections[kind] = s
		db.order = append(db.order, kind)
		var list, item string
		var minSize int
		switch kind {
		case 1:
			list, item, minSize = "mhlt", "mhit", 584
		case 2, 3:
			list, item, minSize = "mhlp", "mhyp", 48
		case 4:
			list, item, minSize = "mhla", "mhia", 32
		case 8:
			list, item, minSize = "mhli", "mhii", 32
		default:
			continue
		}
		if len(s.list) < 12 || string(s.list[:4]) != list || s.list.num(4) < 12 || s.list.num(4) > len(s.list) {
			return nil, fmt.Errorf("invalid %s", list)
		}
		s.items, rest, err = records(s.list.body(), item, s.list.num(8), minSize)
		if err != nil || len(rest) > 0 {
			return nil, fmt.Errorf("invalid %s list", item)
		}
	}
	if db.sections[1] == nil || db.sections[2] == nil {
		return nil, errors.New("missing tracks or playlists")
	}
	for _, r := range db.sections[1].items {
		t, err := readTrack(r)
		if err != nil {
			return nil, err
		}
		if t.id == 0 || db.ids[t.id] {
			return nil, errors.New("invalid or repeated track ID")
		}
		db.ids[t.id] = true
		db.maxID = max(db.maxID, t.id)
		db.Tracks = append(db.Tracks, t)
	}
	for _, kind := range []int{2, 3} {
		if s := db.sections[kind]; s != nil {
			if _, err := db.master(s); err != nil {
				return nil, err
			}
		}
	}
	return db, nil
}

func (original *Database) Update(newTracks []Track) ([]byte, error) {
	db := *original
	db.sections = make(map[int]*section, len(original.sections))
	for kind, s := range original.sections {
		next := *s
		next.items = slices.Clone(s.items)
		db.sections[kind] = &next
	}
	albums, err := readCatalog(db.sections[4])
	if err != nil {
		return nil, err
	}
	artists, err := readCatalog(db.sections[8])
	if err != nil {
		return nil, err
	}
	reserved, err := db.missingPlaylistIDs()
	if err != nil {
		return nil, err
	}
	if max(albums.last, artists.last)+len(newTracks) > math.MaxUint32 {
		return nil, errors.New("no track IDs available")
	}
	added := slices.Clone(newTracks)
	nextID := db.maxID + 1
	for i := range added {
		for reserved[nextID] {
			nextID++
		}
		if nextID > math.MaxUint32 {
			return nil, errors.New("no track IDs available")
		}
		t := &added[i]
		t.id = nextID
		nextID++
		album := albums.include(catalogKey{t.Album, t.Artist})
		artist := artists.include(catalogKey{name: t.Artist})
		db.sections[1].items = append(db.sections[1].items, t.encode(album, artist, db.header[36:44]))
	}
	tracks := slices.Concat(db.Tracks, added)
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		if s == nil {
			continue
		}
		p, err := db.master(s)
		if err != nil {
			return nil, err
		}
		if err := p.extend(s, tracks, added); err != nil {
			return nil, err
		}
	}
	out := slices.Clone(db.header)
	for _, kind := range db.order {
		s := db.sections[kind]
		switch kind {
		case 1, 2, 3, 4, 8:
			out = append(out, s.render()...)
		default:
			out = append(out, s.raw...)
		}
	}
	if len(out) > math.MaxUint32 {
		return nil, errors.New("database too large")
	}
	out.complete()
	if err := original.verify(out, tracks); err != nil {
		return nil, err
	}
	return out, nil
}

func (original *Database) verify(out []byte, tracks []Track) error {
	check, err := Parse(out)
	if err != nil {
		return fmt.Errorf("verify iTunesDB: %w", err)
	}
	if !slices.Equal(check.Tracks, tracks) {
		return errors.New("track verification failed")
	}
	firstNew := len(original.Tracks)
	for _, r := range check.sections[1].items[firstNew:] {
		if r.num(24) != mp3Marker || r[29] != 1 || r[28] > 1 || r.num(208) != musicType {
			return errors.New("new track is not marked as MP3 music")
		}
	}
	for _, kind := range []int{2, 3} {
		s := check.sections[kind]
		if s == nil {
			continue
		}
		p, err := check.master(s)
		if err != nil {
			return err
		}
		for i := firstNew; i < len(tracks); i++ {
			if p.entries[i].num(24) != tracks[i].id {
				return errors.New("master playlist verification failed")
			}
		}
	}
	for kind, old := range original.sections {
		s := check.sections[kind]
		if s == nil {
			return errors.New("missing section after update")
		}
		if old.items == nil && len(s.items) == 0 && !bytes.Equal(s.raw, old.raw) {
			return fmt.Errorf("changed section %d", kind)
		}
		if len(s.items) < len(old.items) {
			return errors.New("lost existing database records")
		}
		for i, r := range old.items {
			if (kind == 2 || kind == 3) && r[20] == 1 {
				continue
			}
			if !bytes.Equal(r, s.items[i]) {
				return fmt.Errorf("changed record %d in section %d", i, kind)
			}
		}
	}
	return nil
}
