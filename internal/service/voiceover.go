package service

import (
	"context"
	"fmt"
	"strings"

	"syncpod/internal/music"
)

type VoiceOverSummary struct {
	Enabled                     bool
	Tracks, Playlists, Messages int
	Paths                       []string
}

type VoiceOverPlan struct {
	VoiceOverSummary
	Unavailable error
	Generate    func(context.Context) error
}

type VoiceOverReporter interface {
	CheckingDatabase() error
	PreviewRebuild(string, VoiceOverSummary) error
	ConfirmRebuild(context.Context, string) error
	VoiceOver(int)
	Warning(error)
}

func (s *Service) RebuildVoiceOver(ctx context.Context, target string, dryRun bool, report VoiceOverReporter) error {
	repo, err := s.open("", target, report.CheckingDatabase)
	if err != nil {
		return err
	}
	defer repo.Close()
	plan, err := repo.PrepareVoiceOver(ctx, "rebuild")
	if err != nil {
		return err
	}
	if err := report.PreviewRebuild(repo.Name(), plan.VoiceOverSummary); err != nil {
		return err
	}
	if plan.Unavailable != nil {
		if !dryRun {
			return plan.Unavailable
		}
		report.Warning(fmt.Errorf("generate VoiceOver announcements: %w", plan.Unavailable))
	}
	if dryRun || plan.Generate == nil {
		return nil
	}
	if err := report.ConfirmRebuild(ctx, repo.Name()); err != nil {
		return err
	}
	if err := recoverBeforeWrite(ctx, repo); err != nil {
		return err
	}
	report.VoiceOver(len(plan.Paths))
	return plan.Generate(ctx)
}

func AnnouncementText(tags music.Tags) string {
	artist := strings.TrimSpace(tags.Artist)
	if artist == "Unknown Artist" {
		artist = ""
	}
	var parts []string
	for _, part := range []string{artist, tags.Title} {
		part = strings.Join(strings.Fields(part), " ")
		if part == "" {
			continue
		}
		if !strings.ContainsRune(".!?", rune(part[len(part)-1])) {
			part += "."
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, " ")
}

func generateVoiceOver(ctx context.Context, repo Repository, report Reporter) {
	plan, err := repo.PrepareVoiceOver(ctx, "")
	if err == nil && plan.Generate != nil {
		report.VoiceOver(len(plan.Paths))
		err = plan.Generate(ctx)
	}
	if err != nil && ctx.Err() == nil {
		report.Warning(fmt.Errorf("generate VoiceOver announcements: %w", err))
	}
}
