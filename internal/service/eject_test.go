package service

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func (r *testRepository) Eject(context.Context) error {
	r.calls = append(r.calls, "eject")
	return nil
}

type ejectReport struct {
	repo *testRepository
	err  error
}

func (r ejectReport) PreviewEject(mount string) error {
	r.repo.calls = append(r.repo.calls, "preview "+mount)
	return r.err
}

func TestEject(t *testing.T) {
	for _, tc := range []struct {
		dry  bool
		err  error
		want []string
	}{
		{true, nil, []string{"preview iPod", "close"}},
		{false, context.Canceled, []string{"preview iPod", "close"}},
		{false, nil, []string{"preview iPod", "eject", "close"}},
	} {
		repo := new(testRepository)
		svc := New(func(source, mount string, check func() error) (Repository, error) {
			if source != "" || mount != "iPod" {
				t.Fatal("unexpected source or mount")
			}
			return repo, nil
		})
		err := svc.Eject(t.Context(), "iPod", tc.dry, ejectReport{repo, tc.err})
		if !errors.Is(err, tc.err) || !slices.Equal(repo.calls, tc.want) {
			t.Fatalf("%v: %v", repo.calls, err)
		}
	}
}
