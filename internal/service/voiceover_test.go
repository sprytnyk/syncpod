package service

import (
	"context"
	"errors"
	"testing"

	"syncpod/internal/music"
)

func TestAnnouncementText(t *testing.T) {
	for tags, want := range map[music.Tags]string{
		{Artist: "Daft Punk", Title: "Around the World"}: "Daft Punk. Around the World.",
		{Artist: "Unknown Artist", Title: "Song"}:        "Song.",
		{Artist: "  ", Title: "Two\nlines!"}:             "Two lines!",
		{Artist: "R.E.M.", Title: "Пісня"}:               "R.E.M. Пісня.",
		{Artist: "Artist"}:                               "Artist.",
		{}:                                               "",
	} {
		if got := AnnouncementText(tags); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func (*testRepository) PrepareVoiceOver(context.Context, string) (VoiceOverPlan, error) {
	return VoiceOverPlan{}, nil
}

func (*testReport) VoiceOver(int) {}

type voiceRepository struct {
	testRepository
	prepared, generated bool
}

func (r *voiceRepository) PrepareVoiceOver(context.Context, string) (VoiceOverPlan, error) {
	r.prepared = true
	return VoiceOverPlan{VoiceOverSummary: VoiceOverSummary{Paths: []string{"song.wav"}}, Generate: func(context.Context) error {
		r.generated = true
		return errors.New("voice unavailable")
	}}, nil
}

func (r *voiceRepository) SourcePaths(context.Context) ([]string, error) {
	return nil, nil
}

func TestVoiceOverWithoutNewMusic(t *testing.T) {
	repo := new(voiceRepository)
	svc := New(func(string, string, func() error) (Repository, error) { return repo, nil })
	var report scanReport
	req := Request{Source: "music", Target: "iPod", DryRun: true}
	if err := svc.Sync(t.Context(), req, &report); err != nil || repo.prepared {
		t.Fatalf("preview prepared VoiceOver, err=%v", err)
	}
	req.DryRun = false
	if err := svc.Sync(t.Context(), req, &report); err != nil || !repo.generated || report.warning == nil {
		t.Fatalf("generated=%v warning=%v err=%v", repo.generated, report.warning, err)
	}
}
