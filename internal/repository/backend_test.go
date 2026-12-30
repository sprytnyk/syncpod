package repository

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"syncpod/internal/controller"
	"syncpod/internal/music"
	"syncpod/internal/service"
)

func TestShuffleDoesNotUseITunesDB(t *testing.T) {
	source, dir := testMusic(t), newDevice(t)
	original, err := load(dir)
	must(t, err)
	sd := []byte("playback database")
	must(t, dir.WriteFile(itunesDir+"/iTunesSD", sd, 0600))

	var stderr bytes.Buffer
	code := runSync(t, source, dir, io.Discard, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "shuffle") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
	must(t, verifyFile(dir, databasePath, original))
	must(t, verifyFile(dir, itunesDir+"/iTunesSD", sd))
	files, err := fs.ReadDir(dir.FS(), itunesDir)
	must(t, err)
	songs, err := fs.ReadDir(dir.FS(), musicDir+"/F00")
	must(t, err)
	if len(files) != 2 || len(songs) != 0 {
		t.Fatalf("unexpected files on unsupported device: %v %v", files, songs)
	}
}

type testBackend struct {
	*musicStore
}

func (*testBackend) PrepareSettings(context.Context, service.SettingsChange) (service.SettingsPlan, error) {
	panic("unexpected settings read")
}

func (b *testBackend) Recover(context.Context, bool) (string, error) { return "", nil }
func (b *testBackend) PendingArtwork() service.ArtworkRecovery       { return nil }
func (b *testBackend) PrepareVoiceOver(context.Context, string) (service.VoiceOverPlan, error) {
	return service.VoiceOverPlan{}, nil
}
func (b *testBackend) PrepareClear(context.Context) (service.ClearPlan, error) {
	panic("unexpected clear")
}

func (b *testBackend) Prepare(_ context.Context, songs []service.Song, _ map[string]service.Song, _ service.CountProgress) (service.Batch, error) {
	p, err := b.planTransfer(songs)
	if err != nil {
		return service.Batch{}, err
	}
	batch, err := p.batch()
	if err != nil {
		return service.Batch{}, err
	}
	batch.Install = func(ctx context.Context, verify bool, progress service.Progress) (string, error) {
		_, err := p.transfer(ctx, verify, progress)
		return "", err
	}
	return batch, nil
}

func TestSyncWithInjectedBackend(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	source, dir := testMusic(t), newDevice(t)
	must(t, dir.Remove(databasePath))
	must(t, dir.WriteFile(itunesDir+"/iTunesSD", []byte("test"), 0600))
	existing := musicDir + "/F00/EXISTING.MP3"
	data := testMP3Frames(100)
	must(t, dir.WriteFile(existing, data, 0600))

	open := func(src, device *os.Root) (service.Backend, error) {
		store := &musicStore{
			source: src,
			dir:    device,
			cache:  loadCache(device, nil),
			tracks: []music.Track{{Path: existing, Tags: music.Tags{Size: len(data)}}},
		}
		return &testBackend{store}, nil
	}
	backends := Backends{ITunesDB: OpenITunesDB, Shuffle: open}
	app := controller.New(service.New(backends.openTest), nil, "test")
	var out bytes.Buffer
	code := app.Run(t.Context(), []string{"--verify", source.Name(), dir.Name()}, nil, &out, &out)
	if code != 0 || !strings.Contains(out.String(), "Verified 1/1") || !strings.Contains(out.String(), "Added 1 track, skipped 1 duplicate.") {
		t.Fatalf("exit %d, output %q", code, out.String())
	}
	files, err := fs.Glob(dir.FS(), musicDir+"/F00/*.MP3")
	must(t, err)
	if len(files) != 2 {
		t.Fatalf("got %v", files)
	}
	for _, path := range files {
		if path != existing {
			must(t, verifyFile(dir, path, testMP3Frames(110)))
		}
	}
}
