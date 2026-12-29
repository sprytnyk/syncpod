package itunesdb

import (
	"bytes"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"syncpod/internal/music"
)

func emptyShuffle(t *testing.T) *Shuffle {
	t.Helper()
	sd := make(record, 132)
	copy(sd, "bdhs")
	sd.put(4, 0x02010001)
	sd.put(8, 64)
	sd.put(40, 64)
	copy(sd[64:], "hphs")
	sd.put(68, 68)
	sd[76] = 0xff
	db, err := ParseShuffle(fixture(t, "empty"), sd)
	must(t, err)
	return db
}

func TestGaplessRecords(t *testing.T) {
	for _, samples := range []uint64{5935104, 1<<32 + 123} {
		timing := music.Gapless{Delay: 576, Padding: 1728, Samples: samples}
		tracks := []Track{
			{Path: ":Music:A.mp3", Tags: music.Tags{Gapless: timing}},
			{Path: ":Music:B.mp3"},
		}
		raw, sd, err := emptyShuffle(t).Update(tracks)
		must(t, err)
		db, err := ParseShuffle(raw, sd)
		must(t, err)
		playback := record(sd)
		for i, flag := range []int{1, 0} {
			want := tracks[i].Gapless
			r := db.sections[1].items[i]
			if db.Tracks[i].Gapless != want || r.num(184) != want.Delay || le.Uint64(r[188:]) != want.Samples ||
				r.num(200) != want.Padding || r.num(204) != flag {
				t.Fatalf("incorrect iTunesDB timing for track %d", i)
			}
			p := playback[playback.num(trackTable+4*i):]
			if p.num(288) != want.Delay || p.num(292) != want.Padding || le.Uint64(p[296:]) != want.Samples {
				t.Fatalf("incorrect iTunesSD timing for track %d", i)
			}
		}
	}
}

func TestShufflePlayback(t *testing.T) {
	empty := emptyShuffle(t)
	_, cleared, err := empty.Clear()
	must(t, err)
	if !bytes.Equal(cleared, empty.playback) {
		t.Fatal("clearing an empty Shuffle replaced its compact playback table")
	}
	first := Track{Path: ":Music:First.mp3", Tags: music.Tags{Number: 7, Duration: 12345}}
	raw, sd, err := empty.Update([]Track{first})
	must(t, err)
	if !ValidShuffleMetadata(raw) || len(sd) != 580 || sd[472] != 0xff {
		t.Fatal("incorrect first sync or lost playlist header")
	}
	db, err := ParseShuffle(raw, sd)
	must(t, err)
	r := record(sd[88:460])
	if r.num(12) != 12345 || r.num(316) != 7 || le.Uint64(r[328:]) != db.Tracks[0].PersistentID ||
		!bytes.HasPrefix(r[24:], []byte("/Music/First.mp3\x00")) {
		t.Fatal("playback record does not match the first track")
	}
	_, unchanged, err := db.Update(nil)
	must(t, err)
	if !bytes.Equal(unchanged, sd) {
		t.Fatal("empty update changed playback")
	}
	raw, next, err := db.Update([]Track{{Path: ":Music:Second.mp3"}})
	must(t, err)
	if !bytes.Equal(next[92:464], r) || !bytes.Equal(next[len(next)-8:], []byte{0, 0, 0, 0, 1, 0, 0, 0}) {
		t.Fatal("second sync changed the first track or playlist order")
	}
	full, err := ParseShuffle(raw, next)
	must(t, err)
	metadata, playback, err := full.Clear()
	must(t, err)
	reset, err := ParseShuffle(metadata, playback)
	must(t, err)
	if len(reset.Tracks) != 0 || len(playback) != 200 || playback[96] != 0xff {
		t.Fatal("clear did not preserve the empty playlist header")
	}
}

func TestShuffleRejectsDamagedPlayback(t *testing.T) {
	empty := emptyShuffle(t)
	if _, err := ParseShuffle(nil, empty.playback); err == nil || ValidShuffleMetadata(nil) {
		t.Fatal("accepted missing metadata")
	}
	if _, _, err := empty.Update([]Track{{Path: strings.Repeat("x", 255)}}); err == nil {
		t.Fatal("accepted a path without space for the terminating zero")
	}
	raw, sd, err := empty.Update([]Track{{Path: ":Music:A.mp3"}})
	must(t, err)
	for _, offset := range []int{0, 8, 12, 32, 36, 40, 64, 68, 72, 84, 88, 92, 112, 416, 460, 464, 468, 528, 532, 536, 540, 544, 556, 576} {
		bad := bytes.Clone(sd)
		bad[offset] ^= 1
		if _, err := ParseShuffle(raw, bad); err == nil {
			t.Errorf("accepted damaged playback at offset %d", offset)
		}
	}
	if _, err := ParseShuffle(raw, append(sd, 0)); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unexpected error for trailing playback data: %v", err)
	}
}

func TestShuffleWithoutArtistSection(t *testing.T) {
	empty := emptyShuffle(t)
	raw, sd, err := empty.Update([]Track{{Path: ":A.mp3", Tags: music.Tags{Artist: "A"}}})
	must(t, err)
	db, err := ParseShuffle(raw, sd)
	must(t, err)
	db.sections[8].raw.put(12, 108)
	db, err = ParseShuffle(raw, sd)
	must(t, err)
	originalID := db.sections[1].items[0].num(480)
	raw, sd, err = db.Update([]Track{
		{Path: ":B.mp3", Tags: music.Tags{Artist: "A"}},
		{Path: ":C.mp3", Tags: music.Tags{Artist: "B"}},
	})
	must(t, err)
	updated, err := ParseShuffle(raw, sd)
	must(t, err)
	items := updated.sections[1].items
	if items[1].num(480) != originalID || items[2].num(480) != originalID+1 {
		t.Fatal("failed to reuse artist IDs from existing tracks")
	}
	if _, _, err := updated.Clear(); err == nil {
		t.Fatal("cleared a library with an unknown section")
	}
}

func TestShuffleVoiceOver(t *testing.T) {
	db := emptyShuffle(t)
	on, err := db.WithVoiceOver(true)
	must(t, err)
	if db.TrackVoiceOverEnabled() || on[29] != 1 {
		t.Fatal("VoiceOver did not change independently of the original")
	}
	db.playback = on
	off, err := db.WithVoiceOver(false)
	must(t, err)
	if !db.TrackVoiceOverEnabled() || off[29] != 0 {
		t.Fatal("failed to turn off VoiceOver")
	}
	db.playback[29] = 2
	if _, err := db.WithVoiceOver(true); err == nil {
		t.Fatal("overwrote an unknown VoiceOver value")
	}
}

func TestShufflePlaylistNames(t *testing.T) {
	db := emptyShuffle(t)
	for _, s := range db.playlistSections {
		list := newRecord("mhyp", 48)
		list.put(12, 1)
		list.put(28, 42)
		list = append(list, textRecord(1, "Morning")...)
		s.items = append(s.items, list.complete())
	}
	raw, sd, err := db.Update([]Track{{Path: ":Music:A.mp3"}})
	must(t, err)
	table := record(sd).num(40)
	master := record(sd).num(table + listTable)
	data := record(slices.Insert(sd, master, 0, 0, 0, 0))
	data.put(16, 2)
	data.put(table+4, listTable+8)
	data.put(table+8, 2)
	data.put(table+listTable, master+4)
	data.put(table+listTable+4, len(data))
	regular := newRecord("lphs", listHeader)
	regular.put(16, 42)
	regular.put(24, 2)
	pair, err := ParseShuffle(raw, append(data, regular...))
	must(t, err)
	names, err := pair.VoiceOverPlaylists()
	must(t, err)
	tracks, lists := pair.MusicIDs()
	if !maps.Equal(names, map[uint64]string{42: "Morning"}) || !lists[42] || !tracks[pair.Tracks[0].PersistentID] {
		t.Fatalf("names %v, music IDs %v %v", names, tracks, lists)
	}
	other := pair.sections[3].items[1]
	other.body()[40] ^= 1
	if _, err := pair.VoiceOverPlaylists(); err == nil {
		t.Fatal("accepted conflicting playlist names")
	}
}
