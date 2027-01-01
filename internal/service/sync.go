package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"time"

	"syncpod/internal/music"
)

var ErrTracksFailed = errors.New("some tracks failed")
var ErrArtworkPending = errors.New("music saved. Sync again to finish writing album covers")

type UnverifiedUpdate struct {
	Err error
}

func (e *UnverifiedUpdate) Error() string { return e.Err.Error() }
func (e *UnverifiedUpdate) Unwrap() error { return e.Err }

type Device struct {
	Name, Mount string
}

type AmbiguousDevice struct {
	Target  string
	Matches []Device
}

func (e *AmbiguousDevice) Error() string {
	if e.Target == "" {
		return "multiple iPods are mounted. Specify a name or mountpoint"
	}
	return fmt.Sprintf("multiple iPods are named %q. Specify a mountpoint", e.Target)
}

type Request struct {
	Source, Target string
	DryRun, Verify bool
}

type Song struct {
	Source        string
	CoverSize     int
	CoverDigest   [sha256.Size]byte
	Digest, Audio [sha256.Size]byte
	music.Tags
}

type Transfer struct {
	Source, Destination string
	Size                int
	Reused              bool
}

type Action int

const (
	Copied Action = iota
	Reused
	Verified
	Finalizing
	SyncingDirectories
	UpdatingDatabase
	CheckingFiles
	Deleted
	WritingArtwork
)

type CountProgress func(done, total int) error
type Progress func(Action, int) error

type TransferProgress struct {
	Action         Action
	Done, Total    int
	Track          Transfer
	Elapsed        time.Duration
	BytesPerSecond float64
}

type Batch struct {
	Transfers      []Transfer
	Covers         int
	Required, Free uint64
	Install        func(ctx context.Context, verify bool, progress Progress) (string, error)
}

type Repository interface {
	Eject(context.Context) error
	Volume(context.Context) (Volume, error)
	io.Closer
	Name() string
	SourcePaths(context.Context) ([]string, error)
	ReadSource(string) (Song, error)
	Backend
}

type ArtworkRecovery func(context.Context, bool) error

type Backend interface {
	PrepareSettings(context.Context, SettingsChange) (SettingsPlan, error)
	Tracks() []music.Track
	ReadTrack(music.Track) (*Song, error)
	Recover(context.Context, bool) (string, error)
	PendingArtwork() ArtworkRecovery
	CleanTemps() error
	Prepare(context.Context, []Song, map[string]Song, CountProgress) (Batch, error)
	PrepareVoiceOver(context.Context, string) (VoiceOverPlan, error)
	PrepareClear(context.Context) (ClearPlan, error)
	CacheChanged() bool
	SaveCache() error
}

type Reporter interface {
	CheckingDatabase() error
	Library(name string, tracks int) error
	ScanProgress(done, total int) error
	PreparingCovers(done, total int) error
	Skipped(path string)
	Failed(path string, err error)
	Space(required, free uint64)
	Preview(Transfer)
	Progress(TransferProgress) error
	FinalizeProgress(done, total int) error
	SyncingDirectories() error
	UpdatingDatabase() error
	Backup(path string)
	Restored(path string)
	RecoveredArtwork()
	SavingCache()
	Artwork(done, total int) error
	VoiceOver(count int)
	Warning(error)
	Summary(added, skipped, failed int)
}

type OpenRepository func(source, target string, checking func() error) (Repository, error)

type Service struct {
	open OpenRepository
}

func New(open OpenRepository) *Service {
	return &Service{open: open}
}

func recoverBeforeWrite(ctx context.Context, repo Repository) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if repo.PendingArtwork() != nil {
		return errors.New("sync again to finish writing album covers")
	}
	_, err := repo.Recover(ctx, false)
	return err
}

func (s *Service) Sync(ctx context.Context, req Request, report Reporter) error {
	if req.Source == "" {
		return errors.New("missing source directory")
	}
	repo, err := s.open(req.Source, req.Target, report.CheckingDatabase)
	if err != nil {
		return err
	}
	defer repo.Close()
	result, err := scan(ctx, repo, report)
	if err != nil {
		return err
	}
	backup, err := repo.Recover(ctx, req.DryRun)
	if err != nil {
		return err
	}
	if backup != "" {
		report.Restored(backup)
	}
	if resume := repo.PendingArtwork(); resume != nil {
		if err := resume(ctx, req.DryRun); err != nil {
			return fmt.Errorf("finish writing album covers: %w", err)
		}
		report.RecoveredArtwork()
	}
	if !req.DryRun && ctx.Err() == nil {
		if err := repo.CleanTemps(); err != nil {
			report.Warning(fmt.Errorf("clean up temporary files: %w", err))
		}
	}
	added := len(result.songs)
	if added > 0 || len(result.repairs) > 0 {
		if err := addSongs(ctx, repo, req, result, report); err != nil {
			var unverified *UnverifiedUpdate
			if errors.As(err, &unverified) {
				return err
			}
			if errors.Is(err, ErrArtworkPending) {
				report.Summary(added, result.skipped, result.failed)
			} else {
				report.Summary(0, result.skipped, result.failed+added)
			}
			return err
		}
	}
	if !req.DryRun && ctx.Err() == nil {
		generateVoiceOver(ctx, repo, report)
	}
	if !req.DryRun && ctx.Err() == nil && repo.CacheChanged() {
		report.SavingCache()
		if err := repo.SaveCache(); err != nil {
			report.Warning(fmt.Errorf("save track cache: %w", err))
		}
	}
	report.Summary(added, result.skipped, result.failed)
	if result.failed != 0 {
		return ErrTracksFailed
	}
	return ctx.Err()
}

func CheckSpace(required, free uint64) error {
	const reserveMiB = 256
	if free < required || free-required < reserveMiB<<20 {
		return fmt.Errorf("insufficient space with a %d MiB reserve", reserveMiB)
	}
	return nil
}

func addSongs(ctx context.Context, repo Repository, req Request, result scanResult, report Reporter) error {
	batch, err := repo.Prepare(ctx, result.songs, result.repairs, report.PreparingCovers)
	if err != nil {
		return err
	}
	report.Space(batch.Required, batch.Free)
	if err := CheckSpace(batch.Required, batch.Free); err != nil {
		return err
	}
	if req.DryRun {
		if batch.Covers > 0 {
			if err := report.Artwork(0, batch.Covers); err != nil {
				return err
			}
		}
		for _, t := range batch.Transfers {
			report.Preview(t)
		}
		return nil
	}
	backup, err := batch.Install(ctx, req.Verify, batch.progress(report))
	if err != nil {
		return err
	}
	report.Backup(backup)
	return nil
}

func (b Batch) progress(report Reporter) Progress {
	var start time.Time
	var bytes uint64
	return func(action Action, done int) error {
		switch action {
		case WritingArtwork:
			return report.Artwork(done, b.Covers)
		case Finalizing:
			return report.FinalizeProgress(done, len(b.Transfers))
		case SyncingDirectories:
			return report.SyncingDirectories()
		case UpdatingDatabase:
			return report.UpdatingDatabase()
		}
		p := TransferProgress{Action: action, Done: done, Total: len(b.Transfers)}
		if done == 0 {
			start = time.Now()
			bytes = 0
			return report.Progress(p)
		}
		p.Track = b.Transfers[done-1]
		if action != Reused {
			bytes += uint64(p.Track.Size)
		}
		p.Elapsed = time.Since(start)
		if p.Elapsed > 0 {
			p.BytesPerSecond = float64(bytes) / p.Elapsed.Seconds()
		}
		return report.Progress(p)
	}
}
