package repository

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

type observedContext struct {
	context.Context
	observe func()
}

func (w observedContext) Err() error {
	w.observe()
	return w.Context.Err()
}

func installEmptyArtwork(t *testing.T, dir *os.Root) []byte {
	t.Helper()
	index, err := itunesdb.ClearArtwork(testArtwork())
	must(t, err)
	must(t, dir.Mkdir(artworkDir, 0700))
	must(t, dir.WriteFile(artworkPath, index.Empty, 0600))
	return index.Empty
}

func TestInterruptedCoverRepair(t *testing.T) {
	src, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
	must(t, src.WriteFile("One.mp3", pictureMP3(t, 3, 111), 0600))
	mustSync(t, src, dir, io.Discard, io.Discard)
	empty := installEmptyArtwork(t, dir)
	lib := loadLibrary(t, src, dir)
	song, err := metadata(src, "One.mp3")
	must(t, err)
	must(t, src.WriteFile("Two.mp3", pictureMP3(t, 4, 112), 0600))
	added, err := metadata(src, "Two.mp3")
	must(t, err)
	batch, err := lib.Prepare(t.Context(), []service.Song{added}, map[string]service.Song{lib.tracks[2].Path: song}, ignoreCount)
	must(t, err)
	if batch.Covers != 1 {
		t.Fatal("repair and new track did not share a cover")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	formats := itunesdb.VideoFormats()
	stop := observedContext{ctx, func() {
		if _, err := dir.Stat(artworkDir + "/" + formats[0].Filename()); err == nil {
			cancel()
		}
	}}
	_, err = batch.Install(stop, false, ignoreProgress)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, service.ErrArtworkPending) {
		t.Fatalf("expected interruption between thumbnail files, got %v", err)
	}
	must(t, verifyFile(dir, artworkPath, empty))
	must(t, src.Remove("One.mp3"))
	must(t, src.Remove("Two.mp3"))
	mustSync(t, src, dir, io.Discard, io.Discard)
	recovered := loadLibrary(t, src, dir)
	if len(recovered.tracks) != len(lib.tracks)+1 || recovered.db.MissingArtwork(2) || recovered.db.MissingArtwork(3) {
		t.Fatal("repair lost a track or cover")
	}
	must(t, verifyFile(dir, lib.tracks[2].Path, pictureMP3(t, 3, 111)))
	for _, format := range formats {
		must(t, verifyFile(dir, artworkDir+"/"+format.Filename(), bytes.Repeat([]byte{0, 248}, format.Size()/2)))
	}
	assertNoStaging(t, dir)
}

func TestInterruptedArtworkSync(t *testing.T) {
	for _, step := range []string{"before databases", "between databases", "partial append", "changed thumbnail", "damaged temporary file"} {
		t.Run(step, func(t *testing.T) {
			src, dir := testMusic(t), deviceWithDatabase(t, "empty.itdb")
			installEmptyArtwork(t, dir)
			must(t, src.WriteFile("One.mp3", pictureMP3(t, 3, 111), 0600))
			mustSync(t, src, dir, io.Discard, io.Discard)
			lib := loadLibrary(t, src, dir)
			first, err := dir.ReadFile(artworkPath)
			must(t, err)
			batch, err := lib.Prepare(t.Context(), twoSongsWithSameCover(t, src), nil, ignoreCount)
			must(t, err)
			if batch.Covers != 1 {
				t.Fatalf("planned %d covers for two tracks with identical artwork", batch.Covers)
			}
			beforeDatabases := step == "before databases"
			retry := snapshotArtworkSync(t, lib, batch, first, beforeDatabases)
			defer retry.Close()
			must(t, src.Remove("One.mp3"))
			if step == "damaged temporary file" {
				files, err := fs.Glob(retry.FS(), syncpodDir+"/F1029_1.ithmb.*.tmp")
				must(t, err)
				if len(files) != 1 {
					t.Fatal(files)
				}
				name := files[0]
				data, err := retry.ReadFile(name)
				must(t, err)
				data[0] ^= 1
				must(t, retry.WriteFile(name, data, 0600))
				if runSync(t, src, retry, io.Discard, io.Discard) == 0 {
					t.Fatal("accepted damaged temporary file")
				}
				must(t, verifyFile(retry, name, data))
				must(t, verifyFile(retry, artworkPath, first))
				for _, format := range itunesdb.VideoFormats() {
					must(t, verifyFile(retry, artworkDir+"/"+format.Filename(), bytes.Repeat([]byte{0, 248}, format.Size()/2)))
				}
				return
			}
			if step == "partial append" || step == "changed thumbnail" {
				name := artworkDir + "/" + itunesdb.VideoFormats()[0].Filename()
				data, err := retry.ReadFile(name)
				must(t, err)
				data = append(data, data[:913]...)
				if step == "changed thumbnail" {
					data[len(data)-1] ^= 1
				}
				must(t, retry.WriteFile(name, data, 0600))
				if step == "changed thumbnail" {
					var stderr bytes.Buffer
					if runSync(t, src, retry, io.Discard, &stderr) == 0 || !bytes.Contains(stderr.Bytes(), []byte("thumbnail changed")) {
						t.Fatalf("expected changed thumbnail error, got %s", stderr.String())
					}
					must(t, verifyFile(retry, name, data))
					must(t, verifyFile(retry, artworkPath, first))
					return
				}
			}
			var out bytes.Buffer
			mustSync(t, src, retry, &out, io.Discard, "-n")
			must(t, verifyFile(retry, artworkPath, first))
			if !beforeDatabases {
				if !bytes.Contains(out.Bytes(), []byte("Would finish writing album covers.")) {
					t.Fatal(out.String())
				}
				clearCLI(t, retry, confirm(retry), 1)
				must(t, verifyFile(retry, artworkPath, first))
			}
			for i := range 2 {
				out.Reset()
				mustSync(t, src, retry, &out, io.Discard)
				reported := bytes.Contains(out.Bytes(), []byte("Finished writing album covers."))
				wantReport := i == 0 && !beforeDatabases
				if reported != wantReport {
					t.Fatal(out.String())
				}
				checkRecoveredCovers(t, src, retry, lib)
			}
			clearCLI(t, retry, confirm(retry), 0)
			for _, format := range itunesdb.VideoFormats() {
				if _, err := retry.Stat(artworkDir + "/" + format.Filename()); !os.IsNotExist(err) {
					t.Fatal("clear left thumbnails behind")
				}
			}
		})
	}
}

func snapshotArtworkSync(t *testing.T, lib *itunesLibrary, batch service.Batch, first []byte, beforeDatabases bool) *os.Root {
	t.Helper()
	dir := lib.dir
	snapshot := t.TempDir()
	saved := false
	save := func() {
		must(t, os.CopyFS(snapshot, dir.FS()))
		saved = true
	}
	ctx := observedContext{t.Context(), func() {
		if saved || beforeDatabases {
			return
		}
		db, err := dir.ReadFile(databasePath)
		must(t, err)
		art, err := dir.ReadFile(artworkPath)
		must(t, err)
		musicChanged := !bytes.Equal(db, lib.original)
		coversChanged := !bytes.Equal(art, first)
		if musicChanged != coversChanged {
			save()
		}
	}}
	_, err := batch.Install(ctx, true, func(action service.Action, _ int) error {
		if action == service.UpdatingDatabase && beforeDatabases {
			save()
		}
		return nil
	})
	must(t, err)
	if !saved {
		t.Fatal("missed interruption point")
	}
	retry, err := os.OpenRoot(snapshot)
	must(t, err)
	return retry
}

func checkRecoveredCovers(t *testing.T, src, retry *os.Root, lib *itunesLibrary) {
	t.Helper()
	current := loadLibrary(t, src, retry)
	if len(current.tracks) != 5 || current.db.Tracks[2] != lib.db.Tracks[2] ||
		current.db.MissingArtwork(2) || current.db.MissingArtwork(3) || current.db.MissingArtwork(4) {
		t.Fatal("lost original track or missing cover")
	}
	data, err := retry.ReadFile(artworkPath)
	must(t, err)
	art, err := itunesdb.ClearArtwork(data)
	must(t, err)
	for _, format := range itunesdb.VideoFormats() {
		if count := art.Thumbnails[format.ID] / format.Size(); count != 2 {
			t.Fatalf("got %d stored thumbnails, want two", count)
		}
		must(t, verifyFile(retry, artworkDir+"/"+format.Filename(), bytes.Repeat([]byte{0, 248}, format.Size())))
	}
	assertNoStaging(t, retry)
}
