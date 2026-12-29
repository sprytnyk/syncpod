package itunesdb

import (
	"errors"
	"fmt"
	"slices"
)

func (original *Database) Clear() ([]byte, error) {
	db := original.clone()
	for _, t := range db.sections[1].items {
		if t.num(208) > musicType || (t.num(24) != 0 && t.num(24) != mp3Marker) {
			return nil, errors.New("cannot clear a library containing non-MP3 media")
		}
	}
	for kind, s := range db.sections {
		switch kind {
		case 1, 4, 8:
			s.items = nil
		case 2, 3:
			p, err := db.master(s)
			if err != nil {
				return nil, err
			}
			r := slices.Clone(s.items[p.index].header())
			r.put(16, 0)
			r.put(12, 0)
			for _, prop := range p.props {
				if prop.kind() == 52 || prop.kind() == 53 {
					if !db.extended {
						continue
					}
					size := 72
					if prop.kind() == 53 {
						size = 40
					}
					prop = slices.Clone(prop[:size])
					prop.put(28, 0)
					prop.complete()
				}
				r = append(r, prop...)
				r.put(12, r.num(12)+1)
			}
			s.items = []record{r.complete()}
		case 5:
			if !s.list.validList("mhlp") {
				return nil, errors.New("invalid smart playlists")
			}
			lists, rest, err := records(s.list.body(), "mhyp", s.list.num(8), 48)
			if err != nil || len(rest) != 0 {
				return nil, errors.New("invalid smart playlists")
			}
			for _, list := range lists {
				if list.num(16) != 0 {
					return nil, errors.New("unsupported smart playlist with track entries")
				}
			}
		case 6, 10:
			if !s.list.validList("mhlt") || s.list.num(8) != 0 || s.list.num(4) != len(s.list) {
				return nil, fmt.Errorf("unsupported tracks in section %d", kind)
			}
		default:
			return nil, fmt.Errorf("cannot clear unknown iTunesDB section %d", kind)
		}
	}
	out, err := db.render()
	if err != nil {
		return nil, err
	}
	empty, err := original.reparse(out)
	if err != nil {
		return nil, err
	}
	if len(empty.Tracks) != 0 || !original.SameLibrary(empty) {
		return nil, errors.New("failed to verify empty iTunesDB")
	}
	return out, empty.ValidateForSync()
}

func (db *Database) MusicIDs() (tracks, playlists map[uint64]bool) {
	tracks = make(map[uint64]bool)
	playlists = make(map[uint64]bool)
	for _, t := range db.Tracks {
		tracks[t.PersistentID] = true
	}
	for _, r := range db.sections[2].items {
		if r[20] != 1 {
			playlists[le.Uint64(r[28:])] = true
		}
	}
	return tracks, playlists
}

func (s *Shuffle) Clear() ([]byte, []byte, error) {
	metadata, err := s.Database.Clear()
	if err != nil {
		return nil, nil, err
	}
	old := s.playback
	if old.num(36) == 0 {
		return metadata, slices.Clone(old), nil
	}
	lists := old[old.num(40):]
	sd := slices.Clone(old[:trackTable])
	sd.put(12, 0)
	sd.put(16, 1)
	sd.put(32, 0)
	sd.put(40, trackTable)
	sd.put(68, trackTable-sdHeader)
	sd.put(72, 0)
	sd = append(sd, lists[:listTable+4]...)
	sd.put(trackTable+4, listTable+4)
	sd.put(trackTable+8, 1)
	sd.put(trackTable+listTable, len(sd))
	for i := range lists.num(8) {
		list := old[lists.num(listTable+4*i):]
		if list.num(24) == 1 {
			master := slices.Clone(list[:listHeader])
			master.put(4, listHeader)
			master.put(8, 0)
			master.put(12, 0)
			sd = append(sd, master...)
			break
		}
	}
	if _, err := ParseShuffle(metadata, sd); err != nil {
		return nil, nil, err
	}
	return metadata, sd, nil
}

func ClearPlayCounts(data []byte) ([]byte, error) {
	num := le.Uint32
	if len(data) < 96 || string(data[:4]) != "mhdp" || num(data[4:]) != 96 || num(data[8:]) != 28 || 96+28*int(num(data[12:])) != len(data) {
		return nil, errors.New("unsupported or damaged Play Counts")
	}
	return nil, nil
}

func ClearShuffleStats(data []byte) ([]byte, error) {
	num := le.Uint32
	if len(data) < 8 || 8+32*int(num(data)) != len(data) {
		return nil, errors.New("unsupported or damaged iTunesStats")
	}
	for i := 8; i < len(data); i += 32 {
		if num(data[i:]) != 32 {
			return nil, errors.New("invalid iTunesStats entry")
		}
	}
	return nil, nil
}
