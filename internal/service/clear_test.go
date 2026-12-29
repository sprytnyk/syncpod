package service

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func (r *testRepository) PrepareClear(context.Context) (ClearPlan, error) {
	r.calls = append(r.calls, "plan")
	return ClearPlan{Apply: func(context.Context, Progress) (string, error) {
		r.calls = append(r.calls, "apply")
		return "backup", nil
	}}, nil
}

type clearReport struct {
	*testReport
	repo   *testRepository
	cancel bool
}

func (clearReport) CheckProgress(int, int) error          { return nil }
func (clearReport) DeleteProgress(int, int, string) error { return nil }

func (r clearReport) PreviewClear(string, ClearSummary) error {
	r.repo.calls = append(r.repo.calls, "preview")
	return nil
}
func (r clearReport) ConfirmClear(context.Context, string) error {
	r.repo.calls = append(r.repo.calls, "confirm")
	if r.cancel {
		return context.Canceled
	}
	return nil
}
func (r clearReport) Cleared(string) { r.repo.calls = append(r.repo.calls, "done") }

func TestClearMusic(t *testing.T) {
	for _, tc := range []struct {
		dry, cancel bool
		want        []string
	}{
		{true, false, []string{"plan", "preview", "close"}},
		{false, true, []string{"plan", "preview", "confirm", "close"}},
		{false, false, []string{"plan", "preview", "confirm", "apply", "done", "close"}},
	} {
		repo := new(testRepository)
		svc := New(func(src, mount string, check func() error) (Repository, error) {
			if src != "" || mount != "iPod" {
				t.Fatal("unexpected source or mount")
			}
			return repo, check()
		})
		err := svc.ClearMusic(t.Context(), "iPod", tc.dry, clearReport{new(testReport), repo, tc.cancel})
		if !slices.Equal(repo.calls, tc.want) || tc.cancel != errors.Is(err, context.Canceled) || !tc.cancel && err != nil {
			t.Fatalf("%v: %v", repo.calls, err)
		}
	}
}
