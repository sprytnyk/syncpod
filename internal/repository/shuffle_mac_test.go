package repository

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func emptyMacShuffle(t *testing.T) *os.Root {
	t.Helper()
	dir := newShuffle(t)
	db, err := load(dir)
	must(t, err)
	put := binary.LittleEndian.PutUint32
	put(db[16:], 117)
	sd := make([]byte, 132)
	copy(sd, "bdhs")
	put(sd[4:], 0x02010001)
	put(sd[8:], 64)
	sd[29], sd[30] = 1, 1
	put(sd[40:], 64)
	copy(sd[64:], "hphs")
	put(sd[68:], 68)
	for i := 76; i < 112; i += 8 {
		put(sd[i:], 0xffffffff)
	}
	must(t, dir.WriteFile(databasePath, db, 0600))
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	return dir
}

func TestEmptyMacShuffleSettings(t *testing.T) {
	dir := emptyMacShuffle(t)
	db, sd := readPair(t, dir)
	vol := service.Volume{Label: "BLUE"}
	renameCLI(t, dir, vol, 0, "settings", "-n", "name=Blue")
	voiceCLI(t, dir, "", 0, "off", "-n")
	voiceCLI(t, dir, "", 0, "rebuild", "-n")
	checkPair(t, dir, db, sd)

	renameCLI(t, dir, vol, 0, "settings", "name=Blue")
	renamed, err := load(dir)
	must(t, err)
	must(t, verifyFile(dir, playbackPath, sd))
	pair, err := itunesdb.ParseShuffle(renamed, sd)
	must(t, err)
	name, err := pair.DeviceName()
	must(t, err)
	if name != "Blue" || binary.LittleEndian.Uint32(renamed[16:]) != 117 {
		t.Fatal("rename failed to preserve the Shuffle format")
	}
	voiceCLI(t, dir, "", 0, "off")
	off := bytes.Clone(sd)
	off[29] = 0
	checkPair(t, dir, renamed, off)
	voiceCLI(t, dir, "", 0, "on")
	checkPair(t, dir, renamed, sd)
	_, cleared, err := pair.Clear()
	must(t, err)
	if !bytes.Equal(cleared, sd) {
		t.Fatal("clear changed empty playback")
	}
}

func TestMacShuffleFirstSync(t *testing.T) {
	dir, source := emptyMacShuffle(t), testMusic(t)
	db, sd := readPair(t, dir)
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	checkPair(t, dir, db, sd)
	mustSync(t, source, dir, io.Discard, io.Discard, "--verify")
	next, playback := readPair(t, dir)
	num := binary.LittleEndian.Uint32
	if num(next[16:]) != 117 || num(playback[12:]) != 2 || num(playback[16:]) != 1 ||
		!bytes.Equal(playback[28:32], sd[28:32]) || !bytes.Equal(playback[848:904], sd[76:]) {
		t.Fatal("incorrect playback tables or settings after first sync")
	}
	if _, err := itunesdb.ParseShuffle(next, sd); err == nil {
		t.Fatal("accepted empty playback for a populated library")
	}
	if _, err := itunesdb.Parse(next); !errors.Is(err, itunesdb.ErrUnsupported) {
		t.Fatal("accepted Shuffle tracks without iTunesSD")
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	checkPair(t, dir, next, playback)
}

func TestShufflePreservesUnknownVersion(t *testing.T) {
	db, sd := readPair(t, emptyMacShuffle(t))
	binary.LittleEndian.PutUint32(db[16:], 116)
	pair, err := itunesdb.ParseShuffle(db, sd)
	must(t, err)
	next, playback, err := pair.Update([]itunesdb.Track{{Path: ":iPod_Control:Music:F00:A.MP3"}})
	must(t, err)
	updated, err := itunesdb.ParseShuffle(next, playback)
	must(t, err)
	if updated.Version() != 116 {
		t.Fatal("changed Shuffle database version")
	}
}

func TestMacShuffleRejectsInvalidDatabases(t *testing.T) {
	db, sd := readPair(t, emptyMacShuffle(t))
	for _, offset := range []int{4, 8, 12, 16, 32, 36, 40, 64, 68, 72} {
		bad := bytes.Clone(sd)
		bad[offset] ^= 1
		if _, err := itunesdb.ParseShuffle(db, bad); err == nil {
			t.Fatalf("accepted invalid empty playback at %d", offset)
		}
	}
	for _, bad := range [][]byte{sd[:64], sd[:131], append(bytes.Clone(sd), 0)} {
		if _, err := itunesdb.ParseShuffle(db, bad); err == nil {
			t.Fatalf("accepted empty playback of length %d", len(bad))
		}
	}
	for _, offset := range []int{48, 88} {
		bad := bytes.Clone(db)
		bad[offset] ^= 1
		if _, err := itunesdb.ParseShuffle(bad, sd); !errors.Is(err, itunesdb.ErrUnsupported) {
			t.Fatalf("expected unsupported database at %d, got %v", offset, err)
		}
	}
}
