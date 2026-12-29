package repository

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func pictureMP3(t *testing.T, version byte, frames int) []byte {
	t.Helper()
	var pic bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	must(t, png.Encode(&pic, img))
	data := append([]byte("\x01image/png\x00\x03\xff\xfeA\x00\x00\x00"), pic.Bytes()...)
	safe := func(n int) []byte { return []byte{0, 0, byte(n >> 7), byte(n & 127)} }
	tag := append([]byte{'I', 'D', '3', version, 0, 0}, safe(10+len(data))...)
	frame := append([]byte("APIC"), safe(len(data))...)
	if version == 3 {
		binary.BigEndian.PutUint32(frame[4:], uint32(len(data)))
	}
	tag = append(tag, frame...)
	tag = append(tag, 0, 0)
	tag = append(tag, data...)
	return append(tag, testMP3Frames(frames)...)
}

func TestArtworkRepairAndAppend(t *testing.T) {
	dir := deviceWithDatabase(t, "empty.itdb")
	src := testMusic(t)
	must(t, src.WriteFile("One.mp3", pictureMP3(t, 3, 111), 0600))
	mustSync(t, src, dir, io.Discard, io.Discard)
	original := loadLibrary(t, src, dir)
	art, err := itunesdb.ClearArtwork(testArtwork())
	must(t, err)
	must(t, dir.Mkdir(artworkDir, 0700))
	must(t, dir.WriteFile(artworkPath, art.Empty, 0600))
	var out bytes.Buffer
	mustSync(t, src, dir, &out, &out, "-n")
	if !strings.Contains(out.String(), "Would write 1 album cover.") {
		t.Fatal(out.String())
	}
	must(t, verifyFile(dir, artworkPath, art.Empty))
	must(t, verifyFile(dir, databasePath, original.original))
	out.Reset()
	mustSync(t, src, dir, &out, &out)
	if strings.Contains(out.String(), "Copied") || !strings.Contains(out.String(), "Writing album covers... 1/1") {
		t.Fatal(out.String())
	}
	current := loadLibrary(t, src, dir)
	if len(current.tracks) != 3 || current.db.MissingArtwork(2) || !current.db.MissingArtwork(0) {
		t.Fatal("unexpected repair")
	}
	for i, track := range current.db.Tracks {
		if track != original.db.Tracks[i] {
			t.Fatal("changed existing track")
		}
	}
	first, err := dir.ReadFile(artworkPath)
	must(t, err)
	mustSync(t, src, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, artworkPath, first))
	must(t, verifyFile(dir, databasePath, current.original))
	must(t, src.WriteFile("Two.mp3", pictureMP3(t, 4, 112), 0600))
	song, err := metadata(src, "Two.mp3")
	must(t, err)
	batch, err := current.Prepare([]service.Song{song}, nil)
	must(t, err)
	if batch.Covers != 1 || batch.Required < uint64(song.Size+100000) {
		t.Fatal("incorrect artwork space estimate")
	}
	for _, stage := range []service.Action{service.WritingArtwork, service.UpdatingDatabase} {
		_, err = batch.Install(t.Context(), false, func(a service.Action, n int) error {
			if a == stage && (n == 1 || a == service.UpdatingDatabase) {
				return io.ErrClosedPipe
			}
			return nil
		})
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
		must(t, verifyFile(dir, artworkPath, first))
		must(t, verifyFile(dir, databasePath, current.original))
	}
	check := func(count int) {
		t.Helper()
		for _, format := range itunesdb.VideoFormats() {
			must(t, verifyFile(dir, artworkDir+"/"+format.Filename(), bytes.Repeat([]byte{0, 248}, count*format.Size()/2)))
		}
	}
	check(1)
	mustSync(t, src, dir, io.Discard, io.Discard, "--verify")
	check(2)
	assertNoStaging(t, dir)
	clearCLI(t, dir, confirm(dir), 0)
	for _, format := range itunesdb.VideoFormats() {
		if _, err := dir.Stat(artworkDir + "/" + format.Filename()); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestShuffleIgnoresEmbeddedPictures(t *testing.T) {
	src, dir := testMusic(t), newShuffle(t)
	must(t, src.WriteFile("One.mp3", pictureMP3(t, 3, 111), 0600))
	for range 2 {
		mustSync(t, src, dir, io.Discard, io.Discard)
	}
	readPair(t, dir)
	if _, err := dir.Lstat(artworkDir); !os.IsNotExist(err) {
		t.Fatal("created artwork on Shuffle")
	}
}

func TestPreserveReplacedThumbnail(t *testing.T) {
	dir := newDevice(t)
	must(t, dir.Mkdir(artworkDir, 0700))
	f := thumbnailAppend{name: artworkDir + "/F1028_1.ithmb", temp: "cover.tmp", start: 1, end: 2}
	must(t, dir.WriteFile(f.name, []byte{1}, 0600))
	must(t, dir.WriteFile(f.temp, []byte{2}, 0600))
	must(t, f.check(dir))
	if err := dir.Rename(f.name, f.name+".old"); err != nil {
		t.Skip(err)
	}
	must(t, dir.WriteFile(f.name, []byte{3}, 0600))
	if err := f.finish(dir); err == nil {
		t.Fatal("did not detect replacement")
	}
	must(t, verifyFile(dir, f.name, []byte{3}))
}
