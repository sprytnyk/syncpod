package service

import "context"

type ClearSummary struct {
	Tracks, Playlists int
	Bytes             int64
	Remove, Rewrite   []string
	Resume            bool
}

type ClearPlan struct {
	ClearSummary
	Apply func(context.Context) (string, error)
}

type ClearReporter interface {
	CheckingDatabase() error
	PreviewClear(string, ClearSummary) error
	ConfirmClear(context.Context, string) error
	Cleared(string)
}

func (s *Service) ClearMusic(ctx context.Context, target string, dryRun bool, report ClearReporter) error {
	repo, err := s.open("", target, report.CheckingDatabase)
	if err != nil {
		return err
	}
	defer repo.Close()
	plan, err := repo.PrepareClear(ctx)
	if err != nil {
		return err
	}
	if err := report.PreviewClear(repo.Name(), plan.ClearSummary); err != nil {
		return err
	}
	if dryRun || plan.Apply == nil {
		return nil
	}
	if err := report.ConfirmClear(ctx, repo.Name()); err != nil {
		return err
	}
	if err := recoverBeforeWrite(ctx, repo); err != nil {
		return err
	}
	backup, err := plan.Apply(ctx)
	if err != nil {
		return err
	}
	report.Cleared(backup)
	return nil
}
