package service

import (
	"context"
	"fmt"
)

type EjectReporter interface {
	PreviewEject(string) error
}

func (s *Service) Eject(ctx context.Context, target string, dryRun bool, report EjectReporter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repo, err := s.open("", target, nil)
	if err != nil {
		return err
	}
	defer repo.Close()
	if err := report.PreviewEject(repo.Name()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dryRun {
		return nil
	}
	if err := repo.Eject(ctx); err != nil {
		return fmt.Errorf("eject iPod: %w", err)
	}
	return nil
}
