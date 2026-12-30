package repository

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func newShuffle(t *testing.T) *os.Root {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	dir := newDevice(t)
	data, err := os.ReadFile("../itunesdb/testdata/empty.itdb")
	must(t, err)
	put := binary.LittleEndian.PutUint32
	put(data[16:], 115)
	must(t, dir.WriteFile(databasePath, data, 0600))
	sd := make([]byte, 200)
	copy(sd, "bdhs")
	put(sd[4:], 0x02010001)
	put(sd[8:], 64)
	put(sd[16:], 1)
	sd[29] = 1
	put(sd[36:], 64)
	put(sd[40:], 84)
	copy(sd[64:], "hths")
	put(sd[68:], 20)
	copy(sd[84:], "hphs")
	put(sd[88:], 72)
	put(sd[92:], 1)
	put(sd[152:], 156)
	copy(sd[156:], "lphs")
	put(sd[160:], 44)
	put(sd[180:], 1)
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	return dir
}

func readPair(t *testing.T, dir *os.Root) ([]byte, []byte) {
	t.Helper()
	db, err := load(dir)
	must(t, err)
	sd, err := dir.ReadFile(playbackPath)
	must(t, err)
	_, err = itunesdb.ParseShuffle(db, sd)
	must(t, err)
	return db, sd
}

func checkPair(t *testing.T, dir *os.Root, db, sd []byte) {
	t.Helper()
	must(t, verifyFile(dir, databasePath, db))
	must(t, verifyFile(dir, playbackPath, sd))
}

func TestShuffleSync(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newShuffle(t)
	original, playback := readPair(t, dir)
	mustSync(t, source, dir, io.Discard, io.Discard, "-n", "--verify")
	checkPair(t, dir, original, playback)
	files, err := fs.ReadDir(dir.FS(), itunesDir)
	must(t, err)
	if len(files) != 2 {
		t.Fatal("preview created files")
	}
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard, "--verify")
	if !bytes.HasPrefix(out.Bytes(), []byte("Checking iPod database...\nScanning MP3s... 0/2 (0%)\nScanning MP3s... 2/2 (100%)\nCopied 0/2\n")) {
		t.Fatal(out.String())
	}
	assertNoStaging(t, dir)
	db, sd := readPair(t, dir)
	before, beforeSD := backupPaths(original, playback)
	must(t, verifyFile(dir, before, original))
	must(t, verifyFile(dir, beforeSD, playback))
	num := binary.LittleEndian.Uint32
	if len(sd) != 960 || num(sd[12:]) != 2 || num(sd[40:]) != 836 || num(sd[84:]) != 92 ||
		num(sd[88:]) != 464 || num(sd[904:]) != 908 || num(sd[916:]) != 2 || num(sd[956:]) != 1 {
		t.Fatal("incorrect playback counts, offsets or order")
	}
	for i, name := range []string{"Artist - Пісня.mp3", "Band - Two.MP3"} {
		data, err := source.ReadFile(name)
		must(t, err)
		r := sd[92+i*372:]
		path, _, _ := bytes.Cut(r[24:280], []byte{0})
		if !bytes.HasPrefix(path, []byte("/"+musicDir+"/")) || num(r[12:]) == 0 || num(r[20:]) != 1 || r[284] != 1 {
			t.Fatal("incorrect MP3 playback record")
		}
		must(t, verifyFile(dir, string(path[1:]), data))
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	checkPair(t, dir, db, sd)
	sd[952], sd[956] = 1, 0
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	must(t, source.WriteFile("Another.mp3", testMP3Frames(120), 0600))
	mustSync(t, source, dir, io.Discard, io.Discard, "--verify")
	_, next := readPair(t, dir)
	if !bytes.Equal(sd[92:836], next[96:840]) || !bytes.Equal(next[len(next)-12:], []byte{1, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0}) {
		t.Fatal("changed existing playback records or order")
	}
	latest, latestSD := backupPaths(db, sd)
	must(t, verifyFile(dir, latest, db))
	must(t, verifyFile(dir, latestSD, sd))
	backups, err := fs.Glob(dir.FS(), syncpodDir+"/*.bak")
	must(t, err)
	if len(backups) != 2 {
		t.Fatalf("unexpected backups %v", backups)
	}
}

func TestShuffleClearPreservesPlaybackHeaders(t *testing.T) {
	db, sd := readPair(t, newShuffle(t))
	sd[76], sd[96], sd[172] = 11, 22, 33
	empty, err := itunesdb.ParseShuffle(db, sd)
	must(t, err)
	db, playback, err := empty.Update([]itunesdb.Track{{Path: ":iPod_Control:Music:F00:A.MP3"}})
	must(t, err)
	full, err := itunesdb.ParseShuffle(db, playback)
	must(t, err)
	_, cleared, err := full.Clear()
	must(t, err)
	if !bytes.Equal(cleared, sd) {
		t.Fatal("adding then clearing a track changed the empty playback database")
	}
}

func TestShuffleTempCleanup(t *testing.T) {
	source, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer source.Close()
	dir := newShuffle(t)
	db, sd := readPair(t, dir)
	_, backup := backupPaths(db, sd)
	staged := playbackTempBase([]byte("older playback"), db, sd) + "." + rand.Text() + ".tmp"
	partial := backup + "." + rand.Text() + ".tmp"
	manual := playbackBase + ".manual.tmp"
	must(t, dir.Mkdir(syncpodDir, 0700))
	song := stagedSongBase + "." + rand.Text() + ".tmp"
	for _, path := range []string{staged, partial, manual, song} {
		must(t, dir.WriteFile(path, sd[:64], 0600))
	}
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	for _, path := range []string{staged, partial, manual, song} {
		must(t, verifyFile(dir, path, sd[:64]))
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	for _, path := range []string{staged, partial, song} {
		if _, err := dir.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("temporary file left at %s", path)
		}
	}
	must(t, verifyFile(dir, manual, sd[:64]))
	checkPair(t, dir, db, sd)
}

func TestShuffleInterruptedUpdate(t *testing.T) {
	source, dir := testMusic(t), newShuffle(t)
	original, playback := readPair(t, dir)
	backend, err := OpenShuffle(source, dir)
	must(t, err)
	song, err := metadata(source, "Artist - Пісня.mp3")
	must(t, err)
	batch, err := backend.Prepare(t.Context(), []service.Song{song}, nil, ignoreCount)
	must(t, err)
	_, err = batch.Install(t.Context(), true, func(action service.Action, done int) error {
		if action == service.Verified {
			return io.ErrClosedPipe
		}
		return nil
	})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected interrupted verification, got %v", err)
	}
	assertNoStaging(t, dir)
	checkPair(t, dir, original, playback)
	mustSync(t, source, dir, io.Discard, io.Discard, "--verify")
	updated, next := readPair(t, dir)
	pending := playbackTempBase(playback, updated, next) + "." + rand.Text() + ".tmp"
	stale := databaseBase + "." + rand.Text() + ".tmp"
	must(t, dir.WriteFile(stale, nil, 0600))
	must(t, dir.Rename(playbackPath, pending))
	must(t, dir.WriteFile(playbackPath, playback, 0600))
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	checkPair(t, dir, updated, playback)
	must(t, verifyFile(dir, pending, next))
	must(t, verifyFile(dir, stale, nil))
	mustSync(t, source, dir, io.Discard, io.Discard)
	checkPair(t, dir, updated, next)
	assertNoStaging(t, dir)
}

func TestShuffleRejectsDamagedPlayback(t *testing.T) {
	source, dir := testMusic(t), newShuffle(t)
	mustSync(t, source, dir, io.Discard, io.Discard)
	db, sd := readPair(t, dir)
	must(t, source.WriteFile("New.mp3", testMP3Frames(130), 0600))
	for _, off := range []int{0, 12, 40, 72, 84, 92 + 24, 92 + 328, 904, 956} {
		broken := bytes.Clone(sd)
		broken[off] ^= 0xff
		must(t, dir.WriteFile(playbackPath, broken, 0600))
		assertRejectedBeforeScan(t, source, dir, "iTunesSD")
		checkPair(t, dir, db, broken)
	}
}
