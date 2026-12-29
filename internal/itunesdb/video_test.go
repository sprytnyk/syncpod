package itunesdb

import (
	"bytes"
	"testing"

	"syncpod/internal/music"
)

func macVideo(t *testing.T, version int) record {
	t.Helper()
	db := parse(t, fixture(t, "empty"))
	db.header.put(16, version)
	for _, kind := range []int{2, 3} {
		s := db.sections[kind]
		r := s.items[0]
		for _, field := range []int{3, 5, 4, 7, 18, 35, 36, 29, 30, 31} {
			index, letters := sortIndex(nil, field, nil, nil)
			r = append(r, index...)
			r.put(12, r.num(12)+1)
			if field <= 29 {
				r = append(r, letters...)
				r.put(12, r.num(12)+1)
			}
		}
		s.items[0] = r.complete()
	}
	data, err := db.render()
	must(t, err)
	return data
}

func TestConflictingVideoIndexes(t *testing.T) {
	db := parse(t, macVideo(t, 117))
	db.sections[3] = parse(t, fixture(t, "empty")).sections[3]
	data, err := db.render()
	must(t, err)
	if _, err := Parse(data); err == nil {
		t.Fatal("accepted conflicting master playlist layouts")
	}
}

func TestMacVideoLibrary(t *testing.T) {
	for _, version := range []int{48, 115, 117, 118} {
		data := macVideo(t, version)
		db := parse(t, data)
		name, err := db.DeviceName()
		must(t, err)
		renamed, err := db.Rename("Black")
		must(t, err)
		next := parse(t, renamed)
		restored, err := next.Rename(name)
		must(t, err)
		if !bytes.Equal(restored, data) {
			t.Fatal("rename changed unrelated metadata")
		}
		added := []Track{
			{Path: ":iPod_Control:Music:F00:B.MP3", Tags: music.Tags{Title: "B"}},
			{Path: ":iPod_Control:Music:F00:A.MP3", Tags: music.Tags{Title: "A"}},
		}
		out, err := next.Update(added)
		must(t, err)
		assertPreserved(t, renamed, out, added)
		full := parse(t, out)
		if full.header.num(16) != version || full.sections[1].items[0].num(4) != 624 {
			t.Fatal("changed Mac database format")
		}
		more, err := full.Update([]Track{{Path: ":iPod_Control:Music:F00:C.MP3"}})
		must(t, err)
		empty, err := parse(t, more).Clear()
		must(t, err)
		if !bytes.Equal(empty, renamed) {
			t.Fatal("clear lost the empty Video indexes")
		}
	}
}
