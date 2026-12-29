package itunesdb

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"syncpod/internal/music"
)

func fixture(t *testing.T, name string) record {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".itdb")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func parse(t *testing.T, b record) *Database {
	t.Helper()
	db, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func assertPreserved(t *testing.T, a, b record, added []Track) {
	t.Helper()
	before, after := parse(t, a), parse(t, b)
	if len(after.Tracks) != len(before.Tracks)+len(added) {
		t.Fatal("wrong track count")
	}
	if !slices.Equal(before.order, after.order) {
		t.Fatal("changed sections")
	}
	for _, kind := range before.order {
		old, next := before.sections[kind], after.sections[kind]
		switch kind {
		case 1, 4, 8:
			for i, r := range old.items {
				if !bytes.Equal(r, next.items[i]) {
					t.Fatalf("changed record %d in section %d", i, kind)
				}
			}
		case 2, 3:
			if len(old.items) != len(next.items) {
				t.Fatal("changed playlist count")
			}
			for i, r := range old.items {
				if r[20] != 1 && !bytes.Equal(r, next.items[i]) {
					t.Fatal("changed regular playlist")
				}
			}
			p, err := before.master(old)
			if err != nil {
				t.Fatal(err)
			}
			q, err := after.master(next)
			if err != nil {
				t.Fatal(err)
			}
			for i, r := range p.entries {
				if !bytes.Equal(r, q.entries[i]) {
					t.Fatal("existing master entry changed")
				}
			}
			for i, newTrack := range added {
				pos := i + len(p.entries)
				tr := after.Tracks[pos]
				if tr.id != q.entries[pos].num(24) || q.entries[pos].body().num(24) != pos || tr.Tags != newTrack.Tags || tr.Path != newTrack.Path {
					t.Fatal("wrong master membership or metadata")
				}
			}
			for _, r := range q.props {
				if r.kind() == 53 {
					total := 0
					for j := 0; j < r.num(28); j++ {
						if r.num(44+j*12) != total {
							t.Fatal("bad letter position")
						}
						total += r.num(48 + j*12)
					}
					if total != len(q.entries) {
						t.Fatal("bad letter count")
					}
				}
			}
		default:
			if !bytes.Equal(old.raw, next.raw) {
				t.Fatalf("changed section %d", kind)
			}
		}
	}
}

func TestAppend(t *testing.T) {
	for _, name := range []string{"empty", "playlist"} {
		t.Run(name, func(t *testing.T) {
			b := fixture(t, name)
			db := parse(t, b)
			if name == "playlist" && (len(db.Tracks) != 3 || db.Tracks[0].Title != "Тест" || db.Tracks[1].Artist != "Alpha" || len(db.sections[2].items) != 2) {
				t.Fatal("reference database was parsed incorrectly")
			}
			first := Track{
				Tags: music.Tags{
					Artist: "Alpha", Title: "Пісня 🎸", Album: "Other", Genre: "Pop",
					Disc: 2, Year: 2005, Number: 12, Rate: 44100, Bitrate: 192,
					Duration: 76543, Size: 1234567,
				},
				Path: ":iPod_Control:Music:F00:AAA.MP3",
			}
			second := first
			second.Title, second.Path = "Other", ":iPod_Control:Music:F00:BBB.MP3"
			added := []Track{first, second}
			next, err := db.Update(added)
			if err != nil {
				t.Fatal(err)
			}
			assertPreserved(t, b, next, added)
			check := parse(t, next)
			if name == "playlist" && (len(check.sections[4].items) != 2 || len(check.sections[8].items) != 2) {
				t.Fatal("duplicate artist or album")
			}
			second.Title, second.Artist, second.Album, second.Path = "Song", "Beta 2", "New", ":iPod_Control:Music:F00:CCC.MP3"
			more, err := check.Update([]Track{second})
			if err != nil {
				t.Fatal(err)
			}
			assertPreserved(t, next, more, []Track{second})
		})
	}
}

func TestReservePlaylistIDs(t *testing.T) {
	b := fixture(t, "playlist")
	db := parse(t, b)
	for kind, id := range map[int]int{2: 55, 3: 57} {
		p, err := readPlaylist(db.sections[kind].items[1])
		must(t, err)
		p.entries[0].put(24, id)
	}
	db = parse(t, b)
	added := []Track{{Path: ":first"}, {Path: ":second"}}
	next, err := db.Update(added)
	must(t, err)
	assertPreserved(t, b, next, added)
	updated := parse(t, next)
	if updated.ids[55] || updated.ids[57] || updated.CheckPlaylistReferences() == nil {
		t.Fatal("a new song filled a missing playlist reference")
	}
}

func TestUpdateWithoutOptionalSections(t *testing.T) {
	data := fixture(t, "playlist")
	db := parse(t, data)
	for _, kind := range []int{3, 4, 8} {
		db.sections[kind].raw.put(12, kind+100)
	}
	db = parse(t, data)
	added := []Track{{Path: ":iPod_Control:Music:F00:NEW.MP3", Tags: music.Tags{Artist: "New", Album: "Album"}}}
	next, err := db.Update(added)
	must(t, err)
	assertPreserved(t, data, next, added)
	updated := parse(t, next)
	must(t, updated.CheckPlaylistReferences())
	if !db.SameLibrary(updated) {
		t.Fatal("update changed the library identity")
	}
	for _, offset := range []int{24, 36} {
		other := slices.Clone(next)
		other[offset] ^= 1
		if db.SameLibrary(parse(t, other)) {
			t.Fatalf("ignored changed library ID at %d", offset)
		}
	}
}

func TestUpdateRejectsDamagedRecords(t *testing.T) {
	for _, tc := range []struct {
		name   string
		damage func(*Database)
	}{
		{"album property count", func(db *Database) { db.sections[4].items[0].put(12, 0) }},
		{"artist name encoding", func(db *Database) { db.sections[8].items[0].body().put(24, 99) }},
		{"playlist properties", func(db *Database) { db.sections[2].items[1].put(12, 999) }},
		{"playlist entries", func(db *Database) { db.sections[3].items[1].put(16, 999) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fixture(t, "playlist")
			tc.damage(parse(t, data))
			db := parse(t, data)
			before := slices.Clone(data)
			if db.ValidateForSync() == nil {
				t.Fatal("accepted damaged records before sync")
			}
			if _, err := db.Update([]Track{{Path: ":new.mp3"}}); err == nil {
				t.Fatal("accepted damaged database")
			}
			if !bytes.Equal(data, before) {
				t.Fatal("failed update modified the input")
			}
		})
	}
}

func TestUpdateRejectsExhaustedCatalogIDs(t *testing.T) {
	data := fixture(t, "playlist")
	parse(t, data).sections[4].items[0].put(16, 0xffffffff)
	db := parse(t, data)
	before := slices.Clone(data)
	if _, err := db.Update([]Track{{Path: ":new.mp3"}}); err == nil {
		t.Fatal("accepted exhausted catalog IDs")
	}
	if !bytes.Equal(data, before) {
		t.Fatal("failed update modified the input")
	}
}

func TestMasterPlaylistIndexes(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind int
	}{
		{"sort index", 52},
		{"letter index", 53},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := fixture(t, "playlist")
			db := parse(t, data)
			p, err := db.master(db.sections[2])
			must(t, err)
			for _, prop := range p.props {
				if prop.kind() != tc.kind {
					continue
				}
				prop.put(28, prop.num(28)+1)
				if _, err := Parse(data); err == nil {
					t.Fatal("accepted invalid index length")
				}
				prop.put(28, prop.num(28)-1)
				if tc.kind == 53 {
					prop.put(44, 1)
					if _, err := Parse(data); err == nil {
						t.Fatal("accepted invalid letter range")
					}
					prop.put(44, 0)
				}
				prop.put(24, 999)
				if _, err := Parse(data); err == nil {
					t.Fatal("accepted an unsupported index")
				}
				return
			}
			t.Fatal("missing index in fixture")
		})
	}
}

func TestLegacyLayoutPreservesVersion(t *testing.T) {
	for _, version := range []int{40, 47, 99, 117} {
		data := fixture(t, "playlist")
		data.put(16, version)
		db := parse(t, data)
		added := []Track{{Path: ":iPod_Control:Music:F00:A.MP3"}}
		out, err := db.Update(added)
		must(t, err)
		assertPreserved(t, data, out, added)
		next := parse(t, out)
		if next.Version() != version || next.sections[1].items[len(db.Tracks)].num(4) != 584 {
			t.Fatalf("changed legacy layout or version for v%d", version)
		}
	}
}

func TestBrokenDatabase(t *testing.T) {
	for _, test := range []struct {
		name          string
		offset, value int
	}{
		{"root size", 8, 244},
		{"section count", 20, 1000},
		{"section length", 252, 0},
		{"track count", 348, 100},
		{"track size", 440, 300},
		{"track ID", 448, 53},
		{"missing master", 3488, 0},
		{"bad playlist", 5024, 999},
		{"bad order", 4344, 300},
		{"bad text", 1044, 5000},
		{"protected", 48, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			b := fixture(t, "playlist")
			b.put(test.offset, test.value)
			if _, err := Parse(b); err == nil {
				t.Fatal("accepted bad input")
			}
		})
	}
}

func FuzzDatabase(f *testing.F) {
	for _, name := range []string{"empty", "playlist"} {
		b, err := os.ReadFile("testdata/" + name + ".itdb")
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if db, err := Parse(b); err == nil {
			_, _ = db.Update([]Track{{Path: ":iPod_Control:Music:F00:AAA.MP3", Tags: music.Tags{Artist: "A", Title: "B"}}})
		}
	})
}

func TestMP3Music(t *testing.T) {
	db := parse(t, fixture(t, "playlist"))
	out, err := db.Update([]Track{
		{Path: ":iPod_Control:Music:F00:CBR.MP3"},
		{Path: ":iPod_Control:Music:F00:VBR.MP3", Tags: music.Tags{VBR: true}},
	})
	must(t, err)
	updated := parse(t, out)
	added := updated.sections[1].items[len(db.Tracks):]
	for i, format := range []uint16{0x100, 0x101} {
		r := added[i]
		if r.num(24) != 0x4d503320 || le.Uint16(r[28:]) != format || r.num(208) != 1 {
			t.Fatalf("MP3 marker %#x, format %#x, media type %d", r.num(24), le.Uint16(r[28:]), r.num(208))
		}
	}
	added[0].put(208, 0)
	if err := db.verify(out, updated.Tracks); err == nil {
		t.Fatal("accepted an unclassified new song")
	}
}

func TestArtistIndexUsesExistingLetters(t *testing.T) {
	tracks := []Track{
		{Tags: music.Tags{Artist: "1975"}},
		{Tags: music.Tags{Artist: "Alpha"}},
		{Tags: music.Tags{Artist: "Jack"}},
		{Tags: music.Tags{Artist: "June"}},
		{Tags: music.Tags{Artist: "Action"}},
		{Tags: music.Tags{Artist: "Jon"}},
	}
	index, groups := sortIndex(tracks[:4], 5, nil, nil)
	tracks[0].Artist = "The 1975"
	next, letters := sortIndex(tracks, 5, index, groups)
	for i, want := range []int{0, 4, 1, 2, 5, 3} {
		if got := next.num(72 + i*4); got != want {
			t.Fatalf("at %d got track %d, want %d", i, got, want)
		}
	}
	if letters.num(28) != 3 || letters.num(60) != 2 || letters.num(72) != 3 {
		t.Fatal("split existing letter groups")
	}
}

func TestLibgpodLayout(t *testing.T) {
	reference := parse(t, fixture(t, "playlist"))
	empty := parse(t, fixture(t, "empty"))
	additions := slices.Clone(reference.Tracks)
	out, err := empty.Update(additions)
	must(t, err)
	generated := parse(t, out)
	for i, r := range reference.sections[1].items {
		item := slices.Clone(generated.sections[1].items[i])
		copy(item[112:120], r[112:120])
		copy(item[168:176], r[168:176])
		want := slices.Clone(r)
		want.put(24, 0x4d503320)
		want.put(28, 0x100)
		want.put(208, 1)
		if !bytes.Equal(item, want) {
			t.Fatalf("new track %d differs from libgpod", i)
		}
	}
	for _, kind := range []int{2, 3} {
		got, err := generated.master(generated.sections[kind])
		must(t, err)
		want, err := reference.master(reference.sections[kind])
		must(t, err)
		for i, r := range want.entries {
			if !bytes.Equal(got.entries[i], r) {
				t.Fatalf("playlist entry %d differs from libgpod", i)
			}
		}
		for i, r := range want.props {
			if r.kind() == 52 || r.kind() == 53 {
				if !bytes.Equal(got.props[i], r) {
					t.Fatalf("sort index %d/%d differs from libgpod", r.kind(), r.num(24))
				}
			}
		}
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
