package service

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"syncpod/internal/music"
)

type testRepository struct {
	calls      []string
	free       uint64
	installErr error
}

func (*testRepository) PrepareSettings(context.Context, SettingsChange) (SettingsPlan, error) {
	panic("unexpected settings read")
}

func (r *testRepository) Name() string          { return "iPod" }
func (r *testRepository) Tracks() []music.Track { return nil }
func (r *testRepository) ReadTrack(music.Track) (*Song, error) {
	panic("empty library")
}

func (r *testRepository) SourcePaths(context.Context) ([]string, error) {
	return []string{"one.mp3", "bad.mp3"}, nil
}

func (r *testRepository) ReadSource(path string) (Song, error) {
	if path == "bad.mp3" {
		return Song{Source: path}, errors.New("bad file")
	}
	return Song{Source: path}, nil
}

func (r *testRepository) Prepare(_ context.Context, songs []Song, _ map[string]Song, _ CountProgress) (Batch, error) {
	r.calls = append(r.calls, "prepare")
	return Batch{
		Transfers: []Transfer{{Source: songs[0].Source}},
		Required:  100,
		Free:      r.free,
		Install: func(_ context.Context, verify bool, _ Progress) (string, error) {
			r.calls = append(r.calls, "install")
			if verify {
				r.calls = append(r.calls, "verify")
			}
			return "backup", r.installErr
		},
	}, nil
}

func (r *testRepository) Recover(context.Context, bool) (string, error) { return "", nil }
func (r *testRepository) PendingArtwork() ArtworkRecovery               { return nil }

func (r *testRepository) CleanTemps() error {
	r.calls = append(r.calls, "clean")
	return nil
}

func (*testRepository) CacheChanged() bool { return true }

func (r *testRepository) SaveCache() error {
	r.calls = append(r.calls, "save")
	return nil
}

func (r *testRepository) Close() error {
	r.calls = append(r.calls, "close")
	return nil
}

type testReport struct {
	preview       string
	added, failed int
	progress      []TransferProgress
	finalized     [][2]int
	stages        []Action
}

func (*testReport) Artwork(int, int) error         { return nil }
func (*testReport) CheckingDatabase() error        { return nil }
func (*testReport) Library(string, int) error      { return nil }
func (*testReport) PreparingCovers(int, int) error { return nil }
func (*testReport) ScanProgress(int, int) error    { return nil }
func (*testReport) Skipped(string)                 {}
func (*testReport) Failed(string, error)           {}
func (*testReport) Space(uint64, uint64)           {}
func (*testReport) Restored(string)                {}
func (*testReport) RecoveredArtwork()              {}
func (*testReport) Backup(string)                  {}
func (*testReport) SavingCache()                   {}
func (*testReport) Warning(error)                  {}
func (r *testReport) Preview(t Transfer)           { r.preview = t.Source }
func (r *testReport) Summary(added, _, failed int) { r.added, r.failed = added, failed }

func (r *testReport) Progress(p TransferProgress) error {
	r.progress = append(r.progress, p)
	return nil
}

func (r *testReport) FinalizeProgress(done, total int) error {
	r.finalized = append(r.finalized, [2]int{done, total})
	return nil
}

func (r *testReport) SyncingDirectories() error {
	r.stages = append(r.stages, SyncingDirectories)
	return nil
}

func (r *testReport) UpdatingDatabase() error {
	r.stages = append(r.stages, UpdatingDatabase)
	return nil
}

func TestFinalizationProgress(t *testing.T) {
	batch := Batch{Transfers: []Transfer{{}, {Reused: true}}}
	var report testReport
	progress := batch.progress(&report)
	for done := 0; done <= 2; done++ {
		if err := progress(Finalizing, done); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []Action{SyncingDirectories, UpdatingDatabase} {
		if err := progress(action, 0); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(report.finalized, [][2]int{{0, 2}, {1, 2}, {2, 2}}) ||
		!slices.Equal(report.stages, []Action{SyncingDirectories, UpdatingDatabase}) || len(report.progress) != 0 {
		t.Fatalf("unexpected finalization progress %+v", report)
	}
}

func TestTransferProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		first := Transfer{Size: 6_000_000}
		second := Transfer{Size: 8_000_000, Reused: true}
		third := Transfer{Size: 4_000_000}
		batch := Batch{Transfers: []Transfer{first, second, third}}
		var report testReport
		progress := batch.progress(&report)
		step := func(action Action, done int, wait time.Duration) {
			t.Helper()
			time.Sleep(wait)
			if err := progress(action, done); err != nil {
				t.Fatal(err)
			}
		}
		step(Copied, 0, 0)
		step(Copied, 1, 3*time.Second)
		step(Reused, 2, 0)
		step(Copied, 3, time.Second)
		step(Verified, 0, 0)
		step(Verified, 1, time.Second)
		step(Verified, 2, time.Second)
		want := []TransferProgress{
			{Action: Copied, Total: 3},
			{Action: Copied, Done: 1, Total: 3, Track: first, Elapsed: 3 * time.Second, BytesPerSecond: 2e6},
			{Action: Reused, Done: 2, Total: 3, Track: second, Elapsed: 3 * time.Second, BytesPerSecond: 2e6},
			{Action: Copied, Done: 3, Total: 3, Track: third, Elapsed: 4 * time.Second, BytesPerSecond: 2.5e6},
			{Action: Verified, Total: 3},
			{Action: Verified, Done: 1, Total: 3, Track: first, Elapsed: time.Second, BytesPerSecond: 6e6},
			{Action: Verified, Done: 2, Total: 3, Track: second, Elapsed: 2 * time.Second, BytesPerSecond: 7e6},
		}
		if !slices.Equal(report.progress, want) {
			t.Fatalf("progress %+v, want %+v", report.progress, want)
		}
	})
}

func TestCheckSpace(t *testing.T) {
	const reserve = 256 << 20
	if err := CheckSpace(100, reserve+100); err != nil {
		t.Fatal(err)
	}
	for _, required := range []uint64{101, reserve + 101, ^uint64(0)} {
		if err := CheckSpace(required, reserve+100); err == nil || err.Error() != "insufficient space with a 256 MiB reserve" {
			t.Errorf("required %d, got %v", required, err)
		}
	}
}

func TestSyncWithInjectedRepository(t *testing.T) {
	const enough = 100 + (256 << 20)
	for _, tc := range []struct {
		name       string
		dryRun     bool
		free       uint64
		installErr error
		wantCalls  []string
		wantAdded  int
	}{
		{"preview", true, enough, nil, []string{"prepare", "close"}, 1},
		{"partial sync", false, enough, nil, []string{"clean", "prepare", "install", "verify", "save", "close"}, 1},
		{"low space", false, enough - 1, nil, []string{"clean", "prepare", "close"}, 0},
		{"write failed", false, enough, io.ErrShortWrite, []string{"clean", "prepare", "install", "verify", "close"}, 0},
		{"music saved before artwork error", false, enough, ErrArtworkPending, []string{"clean", "prepare", "install", "verify", "close"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &testRepository{free: tc.free, installErr: tc.installErr}
			svc := New(func(source, mount string, checking func() error) (Repository, error) {
				if source != "music" || mount != "iPod" {
					t.Fatalf("unexpected paths %q, %q", source, mount)
				}
				return repo, nil
			})
			var report testReport
			req := Request{Source: "music", Target: "iPod", DryRun: tc.dryRun, Verify: true}
			err := svc.Sync(t.Context(), req, &report)
			if !slices.Equal(repo.calls, tc.wantCalls) {
				t.Fatalf("calls %v, want %v", repo.calls, tc.wantCalls)
			}
			if report.added != tc.wantAdded || report.failed != 2-tc.wantAdded || tc.dryRun && report.preview != "one.mp3" {
				t.Fatalf("unexpected report %+v", report)
			}
			switch {
			case tc.installErr != nil:
				if !errors.Is(err, tc.installErr) {
					t.Fatalf("lost write error: %v", err)
				}
			case tc.free < enough:
				if err == nil || !strings.Contains(err.Error(), "insufficient space") {
					t.Fatalf("expected space error, got %v", err)
				}
			default:
				if !errors.Is(err, ErrTracksFailed) {
					t.Fatalf("expected partial failure, got %v", err)
				}
			}
		})
	}
}
