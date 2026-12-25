package service

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
)

type testRepository struct {
	calls      []string
	free       uint64
	installErr error
}

func (r *testRepository) Name() string             { return "iPod" }
func (r *testRepository) Tracks() []itunesdb.Track { return nil }
func (r *testRepository) ReadTrack(itunesdb.Track) (*Song, error) {
	panic("empty library")
}

func (r *testRepository) WalkSource(_ context.Context, visit func(Song, error)) error {
	visit(Song{Source: "one.mp3"}, nil)
	visit(Song{Source: "bad.mp3"}, errors.New("bad file"))
	return nil
}

func (r *testRepository) Prepare(songs []Song) (Batch, error) {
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

func (r *testRepository) CleanTemps() error {
	r.calls = append(r.calls, "clean")
	return nil
}

func (r *testRepository) SaveCache() error {
	r.calls = append(r.calls, "save")
	return nil
}

func (r *testRepository) PruneBackups(bool) error {
	r.calls = append(r.calls, "prune")
	return nil
}

func (r *testRepository) Close() error {
	r.calls = append(r.calls, "close")
	return nil
}

type testReport struct {
	preview       string
	added, failed int
}

func (*testReport) Library(string, int)                       {}
func (*testReport) Skipped(string)                            {}
func (*testReport) Failed(string, error)                      {}
func (*testReport) Space(uint64, uint64)                      {}
func (*testReport) Progress(Action, int, int, Transfer) error { return nil }
func (*testReport) Backup(string)                             {}
func (*testReport) Warning(error)                             {}
func (r *testReport) Preview(t Transfer)                      { r.preview = t.Source }
func (r *testReport) Summary(added, _, failed int)            { r.added, r.failed = added, failed }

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
		{"partial sync", false, enough, nil, []string{"clean", "prepare", "install", "verify", "save", "prune", "close"}, 1},
		{"low space", false, enough - 1, nil, []string{"clean", "prepare", "close"}, 0},
		{"write failed", false, enough, io.ErrShortWrite, []string{"clean", "prepare", "install", "verify", "close"}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &testRepository{free: tc.free, installErr: tc.installErr}
			svc := New(func(source, mount string) (Repository, error) {
				if source != "music" || mount != "iPod" {
					t.Fatalf("unexpected paths %q, %q", source, mount)
				}
				return repo, nil
			})
			var report testReport
			req := Request{Source: "music", Mount: "iPod", DryRun: tc.dryRun, Verify: true}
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
