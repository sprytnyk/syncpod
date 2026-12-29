package service

import (
	"context"
	"errors"
	"fmt"
)

type ClearSummary struct {
	Tracks, Playlists int
	Bytes             int64
	Remove, Rewrite   []string
	Resume            bool
}

type ClearPlan struct {
	ClearSummary
	Apply func(context.Context, Progress) (string, error)
}

type ClearReporter interface {
	CheckingDatabase() error
	PreviewClear(string, ClearSummary) error
	ConfirmClear(context.Context, string) error
	CheckProgress(done, total int) error
	UpdatingDatabase() error
	DeleteProgress(done, total int, path string) error
	SyncingDirectories() error
	Cleared(string)
}

func (s *Service) ClearMusic(ctx context.Context, target string, dryRun bool, report ClearReporter) error {
	repo, err := s.open("", target, report.CheckingDatabase)
	if err != nil {
		return err
	}
	defer repo.Close()
	if repo.PendingArtwork() != nil {
		return errors.New("sync again to finish writing album covers before clearing music")
	}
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
	backup, err := plan.Apply(ctx, plan.progress(report))
	if err != nil {
		return err
	}
	report.Cleared(backup)
	return nil
}

func (p ClearPlan) progress(report ClearReporter) Progress {
	return func(action Action, done int) error {
		switch action {
		case CheckingFiles:
			return report.CheckProgress(done, len(p.Remove))
		case UpdatingDatabase:
			return report.UpdatingDatabase()
		case Deleted:
			var path string
			if done > 0 {
				path = p.Remove[done-1]
			}
			return report.DeleteProgress(done, len(p.Remove), path)
		case SyncingDirectories:
			return report.SyncingDirectories()
		default:
			return fmt.Errorf("unexpected cleanup action %d", action)
		}
	}
}
