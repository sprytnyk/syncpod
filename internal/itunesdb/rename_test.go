package itunesdb

import (
	"bytes"
	"testing"
)

func TestRename(t *testing.T) {
	for _, file := range []string{"empty", "playlist"} {
		t.Run(file, func(t *testing.T) {
			raw := fixture(t, file)
			before := bytes.Clone(raw)
			db := parse(t, raw)
			for _, name := range []string{"iPod Blue", "Київ 🎵", "A"} {
				out, err := db.Rename(name)
				if err != nil {
					t.Fatal(err)
				}
				assertPreserved(t, raw, out, nil)
				got, err := parse(t, out).DeviceName()
				if err != nil || got != name {
					t.Fatalf("got %q, %v", got, err)
				}
				if !bytes.Equal(raw, before) {
					t.Fatal("modified original")
				}
			}
		})
	}
}

func TestInvalidMasterTitles(t *testing.T) {
	for _, props := range [][]record{nil, {textRecord(1, "Red"), textRecord(1, "Blue")}, {newRecord("mhod", 24)}} {
		if _, err := (playlist{props: props}).title(); err == nil {
			t.Fatal("accepted invalid master title")
		}
	}
	db := parse(t, fixture(t, "playlist"))
	s := db.sections[3]
	p, err := db.master(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, prop := range p.props {
		if prop.kind() == 1 {
			prop[40] ^= 1
		}
	}
	if _, err := db.DeviceName(); err == nil {
		t.Fatal("accepted conflicting names")
	}
}
