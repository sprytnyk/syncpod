package itunesdb

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

const (
	sdHeader   = 64
	trackTable = sdHeader + 20
	trackSize  = 372
	listTable  = 68
	listHeader = 44
)

type Shuffle struct {
	*Database
	playback record
}

func ParseShuffle(metadata, playback []byte) (*Shuffle, error) {
	db, err := parseDatabase(metadata, true)
	if err != nil {
		return nil, fmt.Errorf("iPod shuffle: %w", err)
	}
	if err := db.checkPlayback(playback); err != nil {
		return nil, err
	}
	return &Shuffle{Database: db, playback: playback}, nil
}

func (s *Shuffle) TrackVoiceOverEnabled() bool {
	return s.playback[29] == 1
}

func playbackPath(t Track) string {
	return "/" + strings.ReplaceAll(strings.TrimPrefix(t.Path, ":"), ":", "/")
}

func ValidShuffleMetadata(metadata []byte) bool {
	db, err := parseDatabase(metadata, true)
	return err == nil && db.ValidateForSync() == nil
}

func SupportedPlayback(data []byte) bool {
	sd := record(data)
	if len(sd) < sdHeader || string(sd[:4]) != "bdhs" || sd.num(8) != sdHeader {
		return false
	}
	if sd.num(36) == 0 {
		lists := sd[sdHeader:]
		return sd.num(4) == 0x02010001 && sd.num(12) == 0 && sd.num(16) == 0 &&
			sd.num(32) == 0 && sd.num(40) == sdHeader && len(lists) == listTable &&
			string(lists[:4]) == "hphs" && lists.num(4) == listTable && lists.num(8) == 0
	}
	return sd.num(36) == sdHeader && (len(sd) < 68 || string(sd[64:68]) == "hths")
}

func (db *Database) checkPlayback(sd record) error {
	if !SupportedPlayback(sd) {
		return fmt.Errorf("%w iTunesSD format, expected a bdhs shuffle database", ErrUnsupported)
	}
	count := len(db.Tracks)
	if sd.num(36) == 0 && count == 0 {
		return nil
	}
	first := trackTable + 4*count
	end := first + trackSize*count
	if len(sd) < trackTable || sd.num(12) != count || sd.num(32) != count || sd.num(72) != count ||
		sd.num(68) != first-sdHeader || sd.num(40) != end || end > len(sd) {
		return errors.New("iTunesSD track table does not match iTunesDB")
	}
	paths := make(map[uint64]string, count)
	for _, t := range db.Tracks {
		paths[t.PersistentID] = playbackPath(t)
	}
	for i := range count {
		offset := first + trackSize*i
		r := sd[offset : offset+trackSize]
		if sd.num(trackTable+4*i) != offset || string(r[:4]) != "rths" || r.num(4) != trackSize {
			return fmt.Errorf("invalid iTunesSD track %d", i)
		}
		id := le.Uint64(r[328:])
		path, _, _ := bytes.Cut(r[24:280], []byte{0})
		if paths[id] == "" || paths[id] != string(path) {
			return fmt.Errorf("iTunesSD track %d does not match iTunesDB", i)
		}
		delete(paths, id)
	}
	lists := sd[end:]
	if len(lists) < listTable || string(lists[:4]) != "hphs" || lists.num(8) != sd.num(16) ||
		lists.num(4) != listTable+4*lists.num(8) || lists.num(4) > len(lists) {
		return errors.New("invalid iTunesSD playlist table")
	}
	offset := lists.num(4)
	master := false
	for i := range lists.num(8) {
		list := lists[offset:]
		if lists.num(listTable+4*i) != end+offset || len(list) < listHeader || string(list[:4]) != "lphs" ||
			list.num(4) != listHeader+4*list.num(8) || list.num(4) > len(list) {
			return fmt.Errorf("invalid iTunesSD playlist %d", i)
		}
		if list.num(24) == 1 {
			if master || list.num(8) != count || list.num(12) != count {
				return errors.New("invalid iTunesSD master playlist")
			}
			master = true
		}
		for j := range list.num(8) {
			if list.num(listHeader+4*j) >= count {
				return fmt.Errorf("invalid track in iTunesSD playlist %d", i)
			}
		}
		offset += list.num(4)
	}
	if offset != len(lists) || !master {
		return fmt.Errorf("%w iTunesSD playlist layout", ErrUnsupported)
	}
	return nil
}

func (s *Shuffle) Update(added []Track) ([]byte, []byte, error) {
	metadata, err := s.Database.Update(added)
	if err != nil {
		return nil, nil, err
	}
	if len(added) == 0 {
		return metadata, slices.Clone(s.playback), nil
	}
	db, err := s.reparse(metadata)
	if err != nil {
		return nil, nil, err
	}
	sd, err := s.appendTracks(db)
	if err != nil {
		return nil, nil, err
	}
	if err := db.checkPlayback(sd); err != nil {
		return nil, nil, fmt.Errorf("verify iTunesSD: %w", err)
	}
	return metadata, sd, nil
}

func emptyPlayback(old record) record {
	lists := old[old.num(40):]
	const master = trackTable + listTable + 4
	sd := make(record, master+listHeader)
	if old.num(36) == 0 {
		copy(sd, old[:sdHeader])
		copy(sd[sdHeader:], "hths")
		copy(sd[master:], "lphs")
		sd.put(master+24, 1)
	} else {
		copy(sd, old[:trackTable])
		for i := range lists.num(8) {
			list := old[lists.num(listTable+4*i):]
			if list.num(24) == 1 {
				copy(sd[master:], list[:listHeader])
				break
			}
		}
	}
	sd.put(12, 0)
	sd.put(16, 1)
	sd.put(32, 0)
	sd.put(36, sdHeader)
	sd.put(40, trackTable)
	sd.put(sdHeader+4, trackTable-sdHeader)
	sd.put(sdHeader+8, 0)
	copy(sd[trackTable:], lists[:listTable])
	sd.put(trackTable+4, listTable+4)
	sd.put(trackTable+8, 1)
	sd.put(trackTable+listTable, master)
	sd.put(master+4, listHeader)
	sd.put(master+8, 0)
	sd.put(master+12, 0)
	return sd
}

func (s *Shuffle) appendTracks(db *Database) (record, error) {
	old := s.playback
	if old.num(36) == 0 {
		old = emptyPlayback(old)
	}
	count := len(db.Tracks)
	if len(old)+(trackSize+8)*(count-len(s.Tracks)) > math.MaxUint32 {
		return nil, errors.New("iTunesSD too large")
	}
	first := trackTable + 4*count
	end := first + trackSize*count
	out := make(record, end)
	copy(out, old[:trackTable])
	out.put(12, count)
	out.put(32, count)
	out.put(40, end)
	out.put(68, first-sdHeader)
	out.put(72, count)
	copy(out[first:], old[trackTable+4*len(s.Tracks):old.num(40)])
	for i, t := range db.Tracks {
		offset := first + i*trackSize
		out.put(trackTable+4*i, offset)
		if i < len(s.Tracks) {
			continue
		}
		path := playbackPath(t)
		if len(path) >= 256 {
			return nil, errors.New("iTunesSD track path too long")
		}
		r := out[offset : offset+trackSize]
		copy(r, "rths")
		r.put(4, trackSize)
		r.put(12, t.Duration)
		r.put(20, 1)
		copy(r[24:280], path)
		r.put(284, 1)
		r.put(288, t.Gapless.Delay)
		r.put(292, t.Gapless.Padding)
		le.PutUint64(r[296:], t.Gapless.Samples)
		mhit := db.sections[1].items[i]
		r.put(312, mhit.num(288))
		r.put(316, t.Number)
		le.PutUint64(r[328:], t.PersistentID)
		r.put(336, mhit.num(480))
	}
	lists := old[old.num(40):]
	out = append(out, lists[:lists.num(4)]...)
	for i := range lists.num(8) {
		out.put(end+listTable+4*i, len(out))
		list := old[lists.num(listTable+4*i):]
		list = list[:list.num(4)]
		if list.num(24) == 1 {
			list = slices.Grow(slices.Clone(list), 4*(count-len(s.Tracks)))
			for j := len(s.Tracks); j < count; j++ {
				list = le.AppendUint32(list, uint32(j))
			}
			list.put(4, len(list))
			list.put(8, count)
			list.put(12, count)
		}
		out = append(out, list...)
	}
	return out, nil
}
