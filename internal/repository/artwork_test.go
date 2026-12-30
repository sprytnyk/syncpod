package repository

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func ignoreCount(int, int) error { return nil }

func pictureMP3(t *testing.T, version byte, frames int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	return mp3WithImage(t, version, frames, img)
}

func mp3WithImage(t *testing.T, version byte, frames int, img image.Image) []byte {
	t.Helper()
	var pic bytes.Buffer
	must(t, png.Encode(&pic, img))
	data := append([]byte("\x01image/png\x00\x03\xff\xfeA\x00\x00\x00"), pic.Bytes()...)
	return mp3WithPicture(version, frames, data)
}

func mp3WithPicture(version byte, frames int, data []byte) []byte {
	safe := func(n int) []byte {
		return []byte{byte(n >> 21), byte(n >> 14 & 127), byte(n >> 7 & 127), byte(n & 127)}
	}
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

func TestThumbnailPixels(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 313, 177))
	for i := range img.Pix {
		img.Pix[i] = byte(i*37 + i/97)
	}
	var pic bytes.Buffer
	must(t, jpeg.Encode(&pic, img, nil))
	photo, err := jpeg.Decode(&pic)
	must(t, err)
	for _, src := range []image.Image{photo, img, img.SubImage(image.Rect(7, 12, 96, 170))} {
		for _, format := range itunesdb.VideoFormats() {
			got := thumbnail(src, format.Side)
			want := thumbnail(struct{ image.Image }{src}, format.Side)
			if !bytes.Equal(got, want) {
				t.Fatalf("%T %dx%d thumbnail changed", src, format.Side, format.Side)
			}
		}
	}
}

func TestArtworkOrder(t *testing.T) {
	src, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer src.Close()
	dir := deviceWithDatabase(t, "empty.itdb")
	installEmptyArtwork(t, dir)
	slots := []int{0, 1, 0, 2, 3, 4, 2, 5, 6, 7, 3, 8}
	var art artworkUpdate
	for i, slot := range slots {
		side := 1
		if slot == 0 {
			side = 800
		}
		img := image.NewGray(image.Rect(0, 0, side, side))
		for j := range img.Pix {
			img.Pix[j] = byte(slot * 24)
		}
		name := string(rune('A'+i)) + ".mp3"
		must(t, src.WriteFile(name, mp3WithImage(t, 3, 100+i, img), 0600))
		song, err := metadata(src, name)
		must(t, err)
		art.songs = append(art.songs, song)
	}
	covers := make([]itunesdb.Cover, len(slots))
	must(t, art.assignSlots(t.Context(), src, covers, ignoreCount))
	for i, slot := range slots {
		if covers[i].Slot != slot {
			t.Fatalf("track %d has slot %d, want %d", i, covers[i].Slot, slot)
		}
	}
	mustSync(t, src, dir, io.Discard, io.Discard, "--verify")
	for _, format := range itunesdb.VideoFormats() {
		var want []byte
		for slot := range 9 {
			v := uint16(slot * 24)
			pixel := binary.LittleEndian.AppendUint16(nil, (v>>3)<<11|(v>>2)<<5|v>>3)
			want = append(want, bytes.Repeat(pixel, format.Size()/2)...)
		}
		must(t, verifyFile(dir, artworkDir+"/"+format.Filename(), want))
	}
}

func TestArtworkSourceChangedBeforeWrite(t *testing.T) {
	src, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	empty := installEmptyArtwork(t, dir)
	lib := loadLibrary(t, src, dir)
	songs := twoSongsWithSameCover(t, src)
	batch, err := lib.Prepare(t.Context(), songs, nil, ignoreCount)
	must(t, err)
	_, err = batch.Install(t.Context(), false, func(action service.Action, done int) error {
		if action == service.WritingArtwork && done == 0 {
			return src.WriteFile(songs[0].Source, testMP3Frames(112), 0600)
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "source artwork changed") {
		t.Fatalf("expected changed cover error, got %v", err)
	}
	must(t, verifyFile(dir, databasePath, lib.original))
	must(t, verifyFile(dir, artworkPath, empty))
}

func TestSharedThumbnails(t *testing.T) {
	src, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer src.Close()
	dir := deviceWithDatabase(t, "empty.itdb")
	empty := installEmptyArtwork(t, dir)
	red := color.RGBA{R: 255, A: 255}
	cover := image.NewRGBA(image.Rect(0, 0, 200, 200))
	for y := range 200 {
		for x := range 200 {
			cover.SetRGBA(x, y, red)
		}
	}
	must(t, src.WriteFile("A.mp3", pictureMP3(t, 3, 110), 0600))
	cover.SetRGBA(0, 0, color.RGBA{B: 255, A: 255})
	must(t, src.WriteFile("B.mp3", mp3WithImage(t, 4, 111, cover), 0600))
	cover.SetRGBA(0, 0, red)
	must(t, src.WriteFile("C.mp3", mp3WithImage(t, 4, 112, cover), 0600))
	must(t, src.WriteFile("D.mp3", pictureMP3(t, 4, 113), 0600))

	var out bytes.Buffer
	mustSync(t, src, dir, &out, io.Discard, "-n")
	if strings.Contains(out.String(), "Preparing") || !strings.Contains(out.String(), "Would write 2 album covers.") {
		t.Fatal(out.String())
	}
	must(t, verifyFile(dir, artworkPath, empty))
	const preparation = "Scanning MP3s... 4/4 (100%)\nPreparing album covers... 0/4 (0%)\nPreparing album covers... 4/4 (100%)\n"
	out.Reset()
	mustSync(t, src, dir, &out, io.Discard, "-n", "--verbose")
	if !strings.Contains(out.String(), preparation) {
		t.Fatal(out.String())
	}
	out.Reset()
	mustSync(t, src, dir, &out, io.Discard, "--verify")
	if !strings.Contains(out.String(), preparation) || !strings.Contains(out.String(), "Writing album covers... 2/2") {
		t.Fatal(out.String())
	}
	for _, f := range itunesdb.VideoFormats() {
		want := bytes.Repeat([]byte{0, 248}, f.Size())
		if f.Side == 200 {
			copy(want[f.Size():], []byte{31, 0})
		}
		must(t, verifyFile(dir, artworkDir+"/"+f.Filename(), want))
	}
	lib := loadLibrary(t, src, dir)
	for i := range 4 {
		if lib.db.MissingArtwork(i) {
			t.Fatalf("missing artwork on track %d", i)
		}
	}
	first, err := dir.ReadFile(artworkPath)
	must(t, err)
	mustSync(t, src, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, artworkPath, first))
	clearCLI(t, dir, confirm(dir), 0)
	assertNoStaging(t, dir)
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
	if strings.Contains(out.String(), "Copied") || !strings.Contains(out.String(), "Preparing album covers... 1/1") ||
		!strings.Contains(out.String(), "Writing album covers... 1/1") {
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
	batch, err := current.Prepare(t.Context(), []service.Song{song}, nil, ignoreCount)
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

func TestSharedCoverPlan(t *testing.T) {
	src, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	empty := installEmptyArtwork(t, dir)
	lib := loadLibrary(t, src, dir)
	songs := twoSongsWithSameCover(t, src)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := lib.Prepare(ctx, songs, nil, ignoreCount); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	stop := func(done, total int) error {
		if done == 1 {
			return io.ErrClosedPipe
		}
		return nil
	}
	if _, err := lib.Prepare(t.Context(), songs, nil, stop); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected progress error, got %v", err)
	}
	batch, err := lib.Prepare(t.Context(), songs, nil, ignoreCount)
	must(t, err)
	songs[0].CoverSize, songs[1].CoverSize = 0, 0
	plain, err := lib.Prepare(t.Context(), songs, nil, func(int, int) error {
		return errors.New("unexpected progress for tracks without covers")
	})
	must(t, err)
	want := uint64(2*len(empty) + 2*600 + 100000)
	if batch.Covers != 1 || batch.Required != plain.Required+want {
		t.Fatalf("planned %d covers and %d extra bytes, want one cover and %d bytes", batch.Covers, batch.Required-plain.Required, want)
	}
}

func twoSongsWithSameCover(t *testing.T, src *os.Root) []service.Song {
	t.Helper()
	var songs []service.Song
	for i, name := range []string{"Two.mp3", "Three.mp3"} {
		must(t, src.WriteFile(name, pictureMP3(t, 4, 112+i), 0600))
		song, err := metadata(src, name)
		must(t, err)
		songs = append(songs, song)
	}
	return songs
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
