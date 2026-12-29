package itunesdb

import (
	"bytes"
	"maps"
	"testing"
)

func artworkDB(offsets ...int) record {
	root := newRecord("mhfd", 32)
	root.put(16, 6)
	root.put(20, 3)
	add := func(kind int, tag string, items ...record) {
		set := newRecord("mhsd", 16)
		set.put(12, kind)
		list := newRecord(tag, 12)
		list.put(8, len(items))
		set = append(set, list...)
		for _, item := range items {
			set = append(set, item...)
		}
		root = append(root, set.complete()...)
	}
	var images []record
	for _, offset := range offsets {
		item := newRecord("mhii", 28)
		item.put(12, 2)
		label := newRecord("mhod", 16)
		label.put(12, 6)
		item = append(item, label.complete()...)
		prop := newRecord("mhod", 16)
		prop.put(12, 2)
		thumb := newRecord("mhni", 28)
		thumb.put(16, 1028)
		thumb.put(20, offset)
		thumb.put(24, 20000)
		prop = append(prop, thumb.complete()...)
		item = append(item, prop.complete()...)
		images = append(images, item.complete())
	}
	add(1, "mhli", images...)
	add(2, "mhla")
	format := func(id, size int) record {
		f := newRecord("mhif", 24)
		f.put(16, id)
		f.put(20, size)
		return f.complete()
	}
	add(3, "mhlf", format(1028, 20000), format(1029, 80000))
	return root.complete()
}

func TestClearArtwork(t *testing.T) {
	data := artworkDB(20000, 0)
	before := bytes.Clone(data)
	art, err := ClearArtwork(data)
	must(t, err)
	if !maps.Equal(art.Thumbnails, map[int]int{1028: 40000}) || !bytes.Equal(art.Empty, artworkDB()) {
		t.Fatalf("unexpected thumbnails %v or changed format records", art.Thumbnails)
	}
	if !bytes.Equal(data, before) {
		t.Fatal("modified original artwork")
	}
	again, err := ClearArtwork(art.Empty)
	must(t, err)
	if len(again.Thumbnails) != 0 || !bytes.Equal(again.Empty, art.Empty) {
		t.Fatal("repeated clear changed empty artwork")
	}
}

func TestRejectDamagedArtwork(t *testing.T) {
	reject := func(data record) {
		t.Helper()
		if art, err := ClearArtwork(data); err == nil || art.Empty != nil || len(art.Thumbnails) != 0 {
			t.Fatal("accepted invalid thumbnail layout")
		}
	}
	reject(artworkDB(0, 0))
	reject(artworkDB(0, 40000))
	reject(artworkDB(1))
	data := artworkDB(0)
	for _, offset := range []int{0, 32, 48, 56, 72, 116, 144, 172, 200, 220} {
		bad := bytes.Clone(data)
		bad[offset] ^= 1
		if _, err := ClearArtwork(bad); err == nil {
			t.Errorf("accepted damaged artwork at offset %d", offset)
		}
	}
}
