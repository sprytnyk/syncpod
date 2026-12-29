package itunesdb

import (
	"errors"
	"slices"
)

func (s *Shuffle) WithVoiceOver(enabled bool) ([]byte, error) {
	if s.playback[29] > 1 {
		return nil, errors.New("unknown iTunesSD VoiceOver setting")
	}
	sd := slices.Clone(s.playback)
	sd[29] = 0
	if enabled {
		sd[29] = 1
	}
	return sd, s.checkPlayback(sd)
}

func (s *Shuffle) VoiceOverPlaylists() (map[uint64]string, error) {
	lists := s.playback[s.playback.num(40):]
	regular := make(map[uint64]bool)
	for i := range lists.num(8) {
		list := s.playback[lists.num(listTable+4*i):]
		if id := le.Uint64(list[16:]); id != 0 && list.num(24) == 2 {
			regular[id] = true
		}
	}
	names := make(map[uint64]string)
	for _, kind := range []int{2, 3} {
		section := s.sections[kind]
		if section == nil {
			continue
		}
		for _, r := range section.items {
			id := le.Uint64(r[28:])
			if r[20] == 1 || !regular[id] {
				continue
			}
			p, err := readPlaylist(r)
			if err != nil {
				return nil, err
			}
			name, err := p.title()
			if err != nil {
				return nil, err
			}
			if previous, ok := names[id]; ok && previous != name {
				return nil, errors.New("playlist titles disagree")
			}
			names[id] = name
		}
	}
	return names, nil
}

func ClearVoiceOver(data record, tracks, playlists map[uint64]bool) ([]byte, error) {
	invalid := errors.New("unsupported or damaged VoiceOverDB")
	if len(data) < 46 || data.num(0) != 3 || data.num(4) != 46 {
		return nil, invalid
	}
	if data.num(40) > (len(data)-46)/108 {
		return nil, invalid
	}
	start := 46 + 108*data.num(40)
	hasExtra := len(data)-start >= 17 && le.Uint16(data[start:]) == 17
	if data.num(12) != 0 || data.num(20) != 0 {
		if !hasExtra || data.num(12) != 18 || data.num(20) != 1 {
			return nil, invalid
		}
	}
	if hasExtra {
		start += 17
	}
	rest := data[start:]
	if data.num(8) != 0 && data.num(8) != len(rest)+data.num(16) {
		return nil, invalid
	}
	out := slices.Clone(data[:start])
	out.put(16, 0)
	for range data.num(16) {
		if len(rest) < 25 {
			return nil, invalid
		}
		size := int(le.Uint16(rest))
		if size != 25+int(le.Uint16(rest[2:])) || size > len(rest) {
			return nil, invalid
		}
		r := rest[:size]
		rest = rest[size:]
		id := le.Uint64(r[8:])
		switch string(r[4:8]) {
		case "SSRT":
			tracks[id] = true
		case "SSLP":
			if playlists[id] {
				continue
			}
			fallthrough
		case "SSYS":
			out = append(out, r...)
			out.put(16, out.num(16)+1)
		default:
			return nil, invalid
		}
	}
	if len(rest) != 0 {
		return nil, invalid
	}
	if data.num(8) != 0 {
		out.put(8, len(out)-start+out.num(16))
	}
	return out, nil
}
