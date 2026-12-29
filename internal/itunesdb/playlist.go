package itunesdb

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type playlist struct {
	index          int
	props, entries []record
}

func readPlaylist(r record) (playlist, error) {
	props, body, err := records(r.body(), "mhod", r.num(12), 16)
	if err != nil {
		return playlist{}, err
	}
	entries, rest, err := records(body, "mhip", r.num(16), 28)
	if err != nil || len(rest) != 0 {
		return playlist{}, errors.New("invalid playlist entries")
	}
	return playlist{props: props, entries: entries}, nil
}

func (db *Database) playlistSections(yield func(int, *section) bool) {
	for _, kind := range []int{2, 3} {
		if s := db.sections[kind]; s != nil && !yield(kind, s) {
			return
		}
	}
}

func (db *Database) CheckPlaylistReferences() error {
	missing, err := db.missingPlaylistIDs()
	if err != nil {
		return err
	}
	if len(missing) != 0 {
		return errors.New("playlist references a missing track")
	}
	return nil
}

func (db *Database) missingPlaylistIDs() (map[int]bool, error) {
	missing := make(map[int]bool)
	for _, s := range db.playlistSections {
		for _, r := range s.items {
			if r[20] == 1 {
				continue
			}
			p, err := readPlaylist(r)
			if err != nil {
				return nil, err
			}
			for _, e := range p.entries {
				id := e.num(24)
				if !db.ids[id] {
					missing[id] = true
				}
			}
		}
	}
	return missing, nil
}

func (db *Database) master(s *section) (playlist, error) {
	p := playlist{index: -1}
	for i, r := range s.items {
		if r[20] != 1 {
			continue
		}
		if p.index != -1 {
			return p, errors.New("multiple master playlists")
		}
		var err error
		p, err = readPlaylist(r)
		if err != nil {
			return p, err
		}
		p.index = i
		if len(p.entries) != len(db.Tracks) {
			return p, errors.New("master playlist and track counts disagree")
		}
		seen := map[int]bool{}
		for _, e := range p.entries {
			id := e.num(24)
			if seen[id] || !db.ids[id] {
				return p, errors.New("invalid master playlist reference")
			}
			seen[id] = true
		}
	}
	if p.index < 0 {
		return p, errors.New("master playlist missing")
	}
	return p, nil
}

func (p playlist) hasVideoIndex() bool {
	return slices.ContainsFunc(p.props, func(prop record) bool {
		return prop.kind() == 52 && len(prop) >= 28 && prop.num(24) == 29
	})
}

func (p playlist) checkIndexes(extended bool) error {
	count := len(p.entries)
	indexes := make(map[int]bool)
	for _, prop := range p.props {
		switch prop.kind() {
		case 52:
			if len(prop) != 72+4*count || prop.num(28) != count {
				return errors.New("invalid playlist index")
			}
			kind := prop.num(24)
			standard := slices.Contains([]int{3, 4, 5, 7, 18}, kind)
			video := extended && slices.Contains([]int{29, 30, 31, 35, 36}, kind)
			if !standard && !video {
				return fmt.Errorf("%w master sort field %d", ErrUnsupported, kind)
			}
			indexes[kind] = true
			used := make([]bool, count)
			for i := range count {
				pos := prop.num(72 + i*4)
				if pos >= count || used[pos] {
					return errors.New("invalid playlist order")
				}
				used[pos] = true
			}
		case 53:
			if len(prop) < 40 || (len(prop)-40)%12 != 0 || prop.num(28) != (len(prop)-40)/12 {
				return errors.New("invalid playlist letter index")
			}
			start := 0
			for i := 40; i < len(prop); i += 12 {
				n := prop.num(i + 8)
				if prop.num(i+4) != start || n > count-start {
					return errors.New("invalid playlist letter range")
				}
				start += n
			}
			if start != count {
				return errors.New("incomplete playlist letter index")
			}
		}
	}
	for _, prop := range p.props {
		if prop.kind() == 53 && !indexes[prop.num(24)] {
			return errors.New("missing playlist sort index")
		}
	}
	return nil
}

func (t Track) sortField(kind int) string {
	switch kind {
	case 3, 29, 30, 31:
		return t.Title
	case 4:
		return t.Album
	case 5:
		return t.Artist
	case 7:
		return t.Genre
	case 18:
		return t.composer
	}
	return ""
}

func sortIndex(tracks []Track, kind int, original, previousGroups record) (record, record) {
	existing := 0
	if original != nil {
		existing = original.num(28)
	}
	keys := make([]string, len(tracks))
	initials := make([]rune, len(tracks))
	for i, t := range tracks {
		keys[i] = strings.ToUpper(strings.TrimSpace(t.sortField(kind)))
		if kind == 29 {
			continue
		}
		first, _ := utf8.DecodeRuneInString(keys[i])
		if first > 65535 || !unicode.IsLetter(first) {
			first = '0'
		}
		initials[i] = first
	}
	type span struct{ start, count int }
	groups := make(map[rune]span)
	for i := 40; i < len(previousGroups); i += 12 {
		start := previousGroups.num(i + 4)
		n := previousGroups.num(i + 8)
		initial := rune(previousGroups.num(i))
		if n > groups[initial].count {
			groups[initial] = span{start, n}
		}
		for j := start; j < start+n; j++ {
			initials[original.num(72+4*j)] = initial
		}
	}
	compare := func(i, j int) int {
		a, b := tracks[i], tracks[j]
		if n := cmp.Compare(keys[i], keys[j]); n != 0 {
			return n
		}
		if kind == 3 || kind == 18 || kind >= 29 {
			return 0
		}
		if kind == 7 {
			if n := cmp.Compare(a.Artist, b.Artist); n != 0 {
				return n
			}
		}
		return cmp.Or(cmp.Compare(a.Album, b.Album), cmp.Compare(a.Disc, b.Disc), cmp.Compare(a.Number, b.Number), cmp.Compare(a.Title, b.Title))
	}
	pending := make([]int, len(tracks)-existing)
	at := make([]int, len(tracks))
	for i := range pending {
		pos := existing + i
		pending[i] = pos
		group, ok := groups[initials[pos]]
		if !ok {
			group = span{0, existing}
		}
		at[pos] = group.start + sort.Search(group.count, func(j int) bool {
			return compare(pos, original.num(72+4*(group.start+j))) < 0
		})
	}
	slices.SortStableFunc(pending, func(i, j int) int {
		return cmp.Or(cmp.Compare(at[i], at[j]), compare(i, j))
	})
	order := make([]int, 0, len(tracks))
	for i := range existing {
		old := original.num(72 + 4*i)
		for len(pending) > 0 && at[pending[0]] == i {
			order = append(order, pending[0])
			pending = pending[1:]
		}
		order = append(order, old)
	}
	order = append(order, pending...)
	return encodeSortIndex(kind, original, order, initials)
}

func encodeSortIndex(kind int, original record, order []int, initials []rune) (record, record) {
	index := newRecord("mhod", 24)
	index = append(index, make([]byte, 48+4*len(order))...)
	if original != nil {
		copy(index, original[:72])
	}
	index.put(12, 52)
	index.put(24, kind)
	index.put(28, len(order))
	letters := newRecord("mhod", 24)
	letters = append(letters, make([]byte, 16)...)
	letters.put(12, 53)
	letters.put(24, kind)
	var previous rune
	for i, pos := range order {
		index.put(72+4*i, pos)
		first := initials[pos]
		if i == 0 || first != previous {
			letters = append(letters, make([]byte, 12)...)
			letters.put(len(letters)-12, int(first))
			letters.put(len(letters)-8, i)
			letters.put(28, letters.num(28)+1)
			previous = first
		}
		letters.put(len(letters)-4, letters.num(len(letters)-4)+1)
	}
	return index.complete(), letters.complete()
}

func playlistEntries(tracks []record, extended bool) []record {
	entries := make([]record, len(tracks))
	for i, track := range tracks {
		item := newRecord("mhip", 76)
		item.put(12, 1)
		item.put(24, track.num(16))
		if extended {
			copy(item[44:52], track[112:120])
			randomID(item, 60)
		}
		pos := newRecord("mhod", 24)
		pos = append(pos, make([]byte, 20)...)
		pos.put(12, 100)
		item = append(item, pos.complete()...)
		entries[i] = item.complete()
	}
	return entries
}

func (s *section) extendMaster(tracks []Track, added []record, extended bool) {
	p := s.master
	r := slices.Clone(s.items[p.index].header())
	r.put(16, len(tracks))
	count := len(p.props)
	indexes := map[int]record{}
	groups := map[int]record{}
	oldGroups := map[int]record{}
	for _, prop := range p.props {
		if prop.kind() == 53 {
			oldGroups[prop.num(24)] = prop
		}
	}
	for _, prop := range p.props {
		if prop.kind() == 52 {
			kind := prop.num(24)
			indexes[kind], groups[kind] = sortIndex(tracks, kind, prop, oldGroups[kind])
		}
	}
	for _, prop := range p.props {
		switch prop.kind() {
		case 52:
			prop = indexes[prop.num(24)]
		case 53:
			next := groups[prop.num(24)]
			copy(next[32:40], prop[32:40])
			prop = next
		}
		r = append(r, prop...)
	}
	if !extended && len(indexes) == 0 && len(p.entries) == 0 {
		for _, kind := range []int{3, 5, 4, 7, 18} {
			index, letters := sortIndex(tracks, kind, nil, nil)
			r = append(r, index...)
			r = append(r, letters...)
			count += 2
		}
	}
	r.put(12, count)
	position := len(p.entries)
	entryID := 0
	for _, e := range p.entries {
		r = append(r, e...)
		if extended {
			entryID = max(entryID, e.num(20))
			if len(e.body()) >= 28 {
				position = max(position, e.body().num(24)+1)
			}
		}
	}
	for i, item := range added {
		if extended {
			item.put(20, entryID+i+1)
		}
		item.body().put(24, position+i)
		r = append(r, item...)
	}
	s.items[p.index] = r.complete()
}
