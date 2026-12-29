package itunesdb

import (
	"bytes"
	"testing"
)

func TestVideoArtworkLinks(t *testing.T) {
	db := parse(t, macVideo(t, 117))
	data, err := db.Update([]Track{{Path: ":iPod_Control:Music:F00:A.MP3"}, {Path: ":iPod_Control:Music:F00:B.MP3"}})
	must(t, err)
	original := bytes.Clone(data)
	art, _, err := LinkArtwork(data, nil, []Cover{{0, 12345}})
	must(t, err)
	first := bytes.Clone(art)
	art, sizes, err := LinkArtwork(data, art, []Cover{{1, 45678}})
	must(t, err)
	if sizes[1028] != 20000 || sizes[1029] != 80000 || !bytes.Equal(art[320:920], first[320:920]) {
		t.Fatal("did not preserve the first cover")
	}
	before := parse(t, original)
	after := parse(t, data)
	if !after.VideoLayout() || !before.MissingArtwork(0) || !bytes.Equal(art[:4], []byte("mhfd")) || len(art) != 944+1200 {
		t.Fatal("wrong Video layout")
	}
	for i, size := range []int{12345, 45678} {
		track := after.sections[1].items[i]
		item := record(art[320+i*600:])
		if track[164] != 1 || le.Uint16(track[124:]) != 1 || track.num(128) != size {
			t.Fatalf("invalid artwork fields for track %d", i)
		}
		if track.num(352) != 100+i || item.num(16) != track.num(352) ||
			le.Uint64(item[20:]) != after.Tracks[i].PersistentID || item.num(48) != size+1 {
			t.Fatalf("invalid track link %d", i)
		}
		for j, side := range []int{100, 200} {
			thumb := item[176+j*164:]
			frameSize := side * side * 2
			if thumb.num(16) != 1028+j || thumb.num(20) != i*frameSize ||
				thumb.num(24) != frameSize || thumb.num(32) != side|side<<16 {
				t.Fatalf("invalid thumbnail %d for track %d", j, i)
			}
		}
	}
	if _, _, err := LinkArtwork(data, art, []Cover{{0, 12345}}); err == nil {
		t.Fatal("overwrote a cover")
	}
	cleared, err := ClearArtwork(art)
	must(t, err)
	if len(cleared.Empty) != 944 || cleared.Thumbnails[1028] != 40000 || cleared.Thumbnails[1029] != 160000 {
		t.Fatal("wrong thumbnail lengths")
	}
}
