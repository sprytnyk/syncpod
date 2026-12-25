package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"

	"syncpod/internal/itunesdb"
)

var ErrTracksFailed = errors.New("some tracks failed")

type Request struct {
	Source, Mount  string
	DryRun, Verify bool
}

type Song struct {
	Source        string
	Digest, Audio [sha256.Size]byte
	itunesdb.Tags
}

type Transfer struct {
	Source, Destination string
	Reused              bool
}

type Action int

const (
	Copied Action = iota
	Reused
	Verified
)

type Progress func(Action, int) error

type Batch struct {
	Transfers      []Transfer
	Required, Free uint64
	Install        func(ctx context.Context, verify bool, progress Progress) (string, error)
}

type Repository interface {
	io.Closer
	Name() string
	Tracks() []itunesdb.Track
	WalkSource(context.Context, func(Song, error)) error
	ReadTrack(itunesdb.Track) (*Song, error)
	CleanTemps() error
	Prepare([]Song) (Batch, error)
	SaveCache() error
	PruneBackups(deviceError bool) error
}

type Reporter interface {
	Library(name string, tracks int)
	Skipped(path string)
	Failed(path string, err error)
	Space(required, free uint64)
	Preview(Transfer)
	Progress(action Action, done, total int, track Transfer) error
	Backup(path string)
	Warning(error)
	Summary(added, skipped, failed int)
}

type OpenRepository func(source, mount string) (Repository, error)

type Service struct {
	open OpenRepository
}

func New(open OpenRepository) *Service {
	return &Service{open: open}
}

func (s *Service) Sync(ctx context.Context, req Request, report Reporter) error {
	repo, err := s.open(req.Source, req.Mount)
	if err != nil {
		return err
	}
	defer repo.Close()
	result, err := scan(ctx, repo, report)
	if err != nil {
		return err
	}
	if !req.DryRun && ctx.Err() == nil {
		if err := repo.CleanTemps(); err != nil {
			report.Warning(fmt.Errorf("clean up temporary files: %w", err))
		}
	}
	added := len(result.songs)
	if added > 0 {
		if err := addSongs(ctx, repo, req, result.songs, report); err != nil {
			report.Summary(0, result.skipped, result.failed+added)
			return err
		}
	}
	report.Summary(added, result.skipped, result.failed)
	if !req.DryRun && ctx.Err() == nil {
		if err := repo.SaveCache(); err != nil {
			report.Warning(fmt.Errorf("save track cache: %w", err))
		}
	}
	if !req.DryRun && added > 0 {
		if err := repo.PruneBackups(result.deviceError); err != nil {
			report.Warning(fmt.Errorf("clean up old backups: %w", err))
		}
	}
	if result.failed != 0 {
		return ErrTracksFailed
	}
	return nil
}

func addSongs(ctx context.Context, repo Repository, req Request, songs []Song, report Reporter) error {
	batch, err := repo.Prepare(songs)
	if err != nil {
		return err
	}
	report.Space(batch.Required, batch.Free)
	if batch.Required+(256<<20) > batch.Free {
		return errors.New("insufficient space with a 256 MiB reserve")
	}
	if req.DryRun {
		for _, t := range batch.Transfers {
			report.Preview(t)
		}
		return nil
	}
	progress := func(action Action, done int) error {
		var t Transfer
		if done > 0 {
			t = batch.Transfers[done-1]
		}
		return report.Progress(action, done, len(batch.Transfers), t)
	}
	if err := progress(Copied, 0); err != nil {
		return err
	}
	backup, err := batch.Install(ctx, req.Verify, progress)
	if err != nil {
		return err
	}
	report.Backup(backup)
	return nil
}
