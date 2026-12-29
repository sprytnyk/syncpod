package itunesdb

import (
	"bytes"
	"testing"
)

func TestClearVoiceOver(t *testing.T) {
	data := make(record, 46+108+17)
	data.put(0, 3)
	data.put(4, 46)
	data.put(16, 4)
	data.put(40, 1)
	data.put(46+108, 17)
	for i, tag := range []string{"SSRT", "SSLP", "SSYS", "SSLP"} {
		r := make(record, 27)
		le.PutUint16(r, 27)
		le.PutUint16(r[2:], 2)
		copy(r[4:], tag)
		r.put(8, i+1)
		data = append(data, r...)
	}
	tracks := make(map[uint64]bool)
	out, err := ClearVoiceOver(data, tracks, map[uint64]bool{2: true})
	if err != nil || !tracks[1] || record(out).num(16) != 2 || !bytes.Equal(out[171:], data[171+54:]) {
		t.Fatal("expected only system and retained playlist records", err)
	}
	if _, err := ClearVoiceOver(data[:len(data)-1], tracks, nil); err == nil {
		t.Fatal("accepted truncated announcement")
	}
}

func TestClearVoiceOverWithoutExtraEntry(t *testing.T) {
	data := make(record, 46+29*108)
	data.put(0, 3)
	data.put(4, 46)
	data.put(40, 29)
	for _, size := range []int{48, 25, 48, 25, 25, 61, 47, 47, 47, 47, 58, 25, 25} {
		r := make(record, size)
		le.PutUint16(r, uint16(size))
		le.PutUint16(r[2:], uint16(size-25))
		copy(r[4:], "SSYS")
		data = append(data, r...)
	}
	data.put(8, 541)
	data.put(16, 13)
	before := bytes.Clone(data)
	out, err := ClearVoiceOver(data, nil, nil)
	must(t, err)
	if !bytes.Equal(out, before) || !bytes.Equal(data, before) {
		t.Fatal("changed system announcements")
	}
	for _, offset := range []int{8, 12, 16, 20, 40, 3178, 3180, 3182} {
		bad := bytes.Clone(data)
		bad[offset] ^= 1
		if _, err := ClearVoiceOver(bad, nil, nil); err == nil {
			t.Fatalf("accepted damaged VoiceOverDB at %d", offset)
		}
	}
}

func TestClearVoiceOverRecordSizes(t *testing.T) {
	for _, extra := range []int{0, 17} {
		start := 46 + extra
		data := make(record, start+50)
		data.put(0, 3)
		data.put(4, 46)
		data.put(8, 52)
		data.put(16, 2)
		if extra != 0 {
			data.put(12, 18)
			data.put(20, 1)
			le.PutUint16(data[46:], 17)
			le.PutUint16(data[48:], 2)
		}
		data.put(start, 25)
		copy(data[start+4:], "SSRT")
		data.put(start+8, 42)
		data.put(start+25, 25)
		copy(data[start+29:], "SSYS")
		tracks := make(map[uint64]bool)
		out, err := ClearVoiceOver(data, tracks, nil)
		must(t, err)
		if !tracks[42] || record(out).num(8) != 26 || record(out).num(16) != 1 ||
			!bytes.Equal(out[20:start], data[20:start]) || !bytes.Equal(out[start:], data[start+25:]) {
			t.Fatal("incorrect retained records or header")
		}
		again, err := ClearVoiceOver(out, nil, nil)
		must(t, err)
		if !bytes.Equal(again, out) {
			t.Fatal("repeat cleanup changed VoiceOverDB")
		}
	}
}

func TestClearMusic(t *testing.T) {
	for _, name := range []string{"playlist", "empty"} {
		raw := fixture(t, name)
		before := bytes.Clone(raw)
		db := parse(t, raw)
		out, err := db.Clear()
		if err != nil {
			t.Fatal(err)
		}
		empty := parse(t, out)
		if !db.SameLibrary(empty) || !bytes.Equal(before, raw) || len(empty.Tracks) != 0 {
			t.Fatal("unexpected library after clearing")
		}
		for _, k := range []int{1, 4, 8} {
			if len(empty.sections[k].items) != 0 {
				t.Fatalf("section %d not cleared", k)
			}
		}
		for _, k := range []int{2, 3} {
			s := empty.sections[k]
			if len(s.items) != 1 {
				t.Fatal("regular playlists remain")
			}
			p, err := empty.master(s)
			if err != nil || len(p.entries) != 0 {
				t.Fatal("invalid master playlist")
			}
			for _, prop := range p.props {
				if prop.kind() == 52 || prop.kind() == 53 {
					t.Fatal("stale index")
				}
			}
		}
		again, err := empty.Clear()
		if err != nil || !bytes.Equal(again, out) {
			t.Fatal("repeat clear changed library")
		}
		if _, err := empty.Update(db.Tracks); err != nil {
			t.Fatal(err)
		}
	}
}
