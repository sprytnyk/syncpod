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
	shuffle  bool
	extended bool
	order    []int
	sections map[int]*section
	Tracks   []Track
	ids      map[int]bool
	maxID    int
}

func (db *Database) Version() int { return db.header.num(16) }

func (db *Database) RegularPlaylistCount() int { return len(db.sections[2].items) - 1 }

func (db *Database) SameLibrary(other *Database) bool {
	return bytes.Equal(db.header[24:32], other.header[24:32]) && bytes.Equal(db.header[36:44], other.header[36:44])
}

func (db *Database) MatchesHeader(raw []byte) bool {
	h := db.header
	return len(raw) >= len(h) && le.Uint64(h[24:]) != 0 &&
		bytes.Equal(h[:8], raw[:8]) && bytes.Equal(h[12:20], raw[12:20]) &&
		bytes.Equal(h[48:50], raw[48:50]) && bytes.Equal(h[88:108], raw[88:108]) &&
		db.SameLibrary(&Database{header: raw})
}

var ErrUnsupported = errors.New("unsupported")

func Parse(data []byte) (*Database, error) {
	return parseDatabase(data, false)
}

func parseDatabase(data []byte, shuffle bool) (*Database, error) {
	root, extra, err := take(data, "mhbd", 244)
	if err != nil || len(extra) != 0 {
		return nil, errors.New("invalid iTunesDB header or size")
	}
	if root.num(12) != 1 || le.Uint16(root[48:]) != 0 || !bytes.Equal(root[88:108], make([]byte, 20)) {
		return nil, fmt.Errorf("%w iTunesDB header or protected database", ErrUnsupported)
	}
	sets, rest, err := records(root.body(), "mhsd", root.num(20), 16)
	if err != nil || len(rest) > 0 {
		return nil, errors.New("invalid database sections")
	}
	db := &Database{
		header:   root.header(),
		shuffle:  shuffle,
		sections: make(map[int]*section),
		ids:      make(map[int]bool),
		maxID:    51,
	}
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
			list, item, minSize = "mhlt", "mhit", legacyTrackHeader
		case 2, 3:
			list, item, minSize = "mhlp", "mhyp", 48
		case 4:
			list, item, minSize = "mhla", "mhia", 32
		case 8:
			list, item, minSize = "mhli", "mhii", 32
		default:
			continue
		}
		if !s.list.validList(list) {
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
	if err := db.readLayout(); err != nil {
		return nil, err
	}
	return db, nil
}

func (db *Database) readLayout() error {
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		if s == nil {
			continue
		}
		p, err := db.master(s)
		if err != nil {
			return err
		}
		extended := db.shuffle || p.hasVideoIndex()
		if kind == 2 {
			db.extended = extended
		} else if extended != db.extended {
			return errors.New("master playlists disagree on Video indexes")
		}
		if err := p.checkIndexes(extended); err != nil {
			return err
		}
	}
	for _, r := range db.sections[1].items {
		size := r.num(4)
		extended := size >= extendedTrackHeader
		if extended != db.extended {
			return fmt.Errorf("%w track header size %d for this playlist layout", ErrUnsupported, size)
		}
	}
	return nil
}

func (db *Database) reparse(data []byte) (*Database, error) {
	next, err := parseDatabase(data, db.shuffle)
	if err != nil {
		return nil, err
	}
	if next.Version() != db.Version() {
		return nil, errors.New("iTunesDB version changed")
	}
	if next.extended != db.extended {
		return nil, errors.New("iTunesDB layout changed")
	}
	return next, nil
}

func (db *Database) ValidateForSync() error {
	for _, kind := range []int{4, 8} {
		if _, err := readCatalog(db.sections[kind]); err != nil {
			return err
		}
	}
	return db.CheckPlaylistReferences()
}

func (original *Database) clone() *Database {
	db := *original
	db.sections = make(map[int]*section, len(original.sections))
	for kind, s := range original.sections {
		next := *s
		next.items = slices.Clone(s.items)
		db.sections[kind] = &next
	}
	return &db
}

func (original *Database) Update(newTracks []Track) ([]byte, error) {
	db := original.clone()
	albums, err := readCatalog(db.sections[4])
	if err != nil {
		return nil, err
	}
	artists, err := readCatalog(db.sections[8])
	if err != nil {
		return nil, err
	}
	if db.extended && artists.s == nil {
		artists.ids = make(map[catalogKey]int)
		for i, track := range db.Tracks {
			id := db.sections[1].items[i].num(480)
			artists.ids[catalogKey{name: track.Artist}] = id
			artists.last = max(artists.last, id)
		}
	}
	reserved, err := db.missingPlaylistIDs()
	if err != nil {
		return nil, err
	}
	if max(albums.last, artists.last)+len(newTracks) > math.MaxUint32 {
		return nil, errors.New("no track IDs available")
	}
	added := slices.Clone(newTracks)
	nextID, stride := db.maxID+1, 1
	if db.extended {
		stride = 2
		for _, t := range db.sections[1].items {
			nextID = max(nextID, t.num(500)+1)
		}
	}
	for i := range added {
		for reserved[nextID] {
			nextID++
		}
		if nextID+stride-1 > math.MaxUint32 {
			return nil, errors.New("no track IDs available")
		}
		t := &added[i]
		t.id = nextID
		nextID += stride
		album := albums.include(catalogKey{t.Album, t.Artist})
		artist := artists.include(catalogKey{name: t.Artist})
		db.sections[1].items = append(db.sections[1].items, t.encode(album, artist, db))
	}
	tracks := slices.Concat(db.Tracks, added)
	entries := playlistEntries(db.sections[1].items[len(db.Tracks):], db.extended)
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		if s == nil {
			continue
		}
		p, err := db.master(s)
		if err != nil {
			return nil, err
		}
		p.extend(s, tracks, entries, db.extended)
	}
	out, err := db.render()
	if err != nil {
		return nil, err
	}
	if err := original.verify(out, tracks); err != nil {
		return nil, err
	}
	return out, nil
}

func (db *Database) render() (record, error) {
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
	return out.complete(), nil
}

func (original *Database) verify(out []byte, tracks []Track) error {
	check, err := original.reparse(out)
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
