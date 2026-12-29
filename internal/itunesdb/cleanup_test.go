package itunesdb

import (
	"bytes"
	"testing"
)

func TestClearPlaybackHistory(t *testing.T) {
	counts := newRecord("mhdp", 96)
	counts.put(8, 28)
	counts.put(12, 1)
	counts = append(counts, make([]byte, 28)...)
	stats := make(record, 72)
	stats.put(0, 2)
	stats.put(8, 32)
	stats.put(40, 32)
	for _, tc := range []struct {
		name  string
		data  record
		clear func([]byte) ([]byte, error)
	}{
		{"Play Counts", counts, ClearPlayCounts},
		{"iTunesStats", stats, ClearShuffleStats},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if result, err := tc.clear(tc.data); result != nil || err != nil {
				t.Fatalf("expected deletion, got %v, %v", result, err)
			}
			if _, err := tc.clear(tc.data[:len(tc.data)-1]); err == nil {
				t.Fatal("accepted truncated history")
			}
			tc.data[8]++
			if _, err := tc.clear(tc.data); err == nil {
				t.Fatal("accepted incorrect record size")
			}
		})
	}
}

func TestClearRejectsUnsupportedMedia(t *testing.T) {
	for _, kind := range []int{5, 6, 10, 99} {
		db := parse(t, fixture(t, "empty"))
		set := newRecord("mhsd", 16)
		set.put(12, kind)
		list := newRecord("mhlt", 12)
		list.put(8, 1)
		if kind == 5 {
			copy(list, "mhlp")
			smart := newRecord("mhyp", 48)
			smart.put(16, 1)
			list = append(list, smart.complete()...)
		}
		if db.sections[kind] == nil {
			db.order = append(db.order, kind)
			db.header.put(20, len(db.order))
		}
		db.sections[kind] = &section{raw: append(set, list...).complete()}
		raw, err := db.render()
		must(t, err)
		before := bytes.Clone(raw)
		if _, err := parse(t, raw).Clear(); err == nil || !bytes.Equal(before, raw) {
			t.Errorf("unsafe cleanup of section %d", kind)
		}
	}
	db := parse(t, fixture(t, "playlist"))
	db.sections[1].items[0].put(208, 2)
	if _, err := db.Clear(); err == nil {
		t.Fatal("accepted a library containing video")
	}
}
