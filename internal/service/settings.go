package service

import (
	"context"
	"fmt"
)

type Toggle uint8

const (
	Unknown Toggle = iota
	Off
	On
)

type Preferences struct {
	AutomaticMusic, AutomaticPodcasts  Toggle
	DiskUse, OpenOnAttach, CheckedOnly Toggle
}

type Settings struct {
	Name                         string
	Tracks, Playlists, Version   int
	DatabaseBytes, PlaybackBytes int
	VoiceOver                    Toggle
	VoiceOverPreference          Toggle
	Free                         uint64
	Preferences
	PreferenceSource string
	PreferenceError  error
}

func (s Settings) VoiceOverMismatch() bool {
	return s.VoiceOver != Unknown && s.VoiceOverPreference != Unknown && s.VoiceOverPreference != s.VoiceOver
}

type SettingsChange struct {
	Name      string
	VoiceOver Toggle
	Preferences
}

type SettingsPlan struct {
	Settings
	SaveDatabase    func(context.Context) (string, error)
	SavePreferences func(context.Context) ([]string, error)
	Recordings      VoiceOverPlan
}

type SettingsPreview struct {
	Settings
	Changes    SettingsChange
	Label      LabelChange
	Recordings VoiceOverSummary
}

type SettingsReporter interface {
	PreviewSettings(string, SettingsPreview) error
	Backup(string)
	VoiceOver(int)
	Warning(error)
	SettingsUpdated()
}

func (s *Service) Settings(ctx context.Context, target string, changes SettingsChange, dryRun bool, report SettingsReporter) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	repo, err := s.open("", target, nil)
	if err != nil {
		return err
	}
	defer repo.Close()
	plan, err := repo.PrepareSettings(ctx, changes)
	if err != nil {
		return err
	}
	label, setLabel, err := prepareLabel(ctx, repo, changes.Name)
	if err != nil {
		return err
	}
	voice := plan.Recordings
	preview := SettingsPreview{
		Settings: plan.Settings, Changes: changes, Label: label,
		Recordings: voice.VoiceOverSummary,
	}
	if err := report.PreviewSettings(repo.Name(), preview); err != nil {
		return err
	}
	if voice.Unavailable != nil {
		report.Warning(fmt.Errorf("generate VoiceOver announcements: %w", voice.Unavailable))
	}
	hasChanges := plan.SaveDatabase != nil || plan.SavePreferences != nil || voice.Generate != nil || setLabel != nil
	if dryRun || !hasChanges {
		return nil
	}
	if err := recoverBeforeWrite(ctx, repo); err != nil {
		return err
	}
	if plan.SaveDatabase != nil {
		path, err := plan.SaveDatabase(ctx)
		if err != nil {
			return err
		}
		report.Backup(path)
		if repo.CacheChanged() {
			if err := repo.SaveCache(); err != nil {
				report.Warning(fmt.Errorf("save track cache: %w", err))
			}
		}
	}
	if plan.SavePreferences != nil {
		backups, err := plan.SavePreferences(ctx)
		if err != nil {
			if plan.SaveDatabase != nil {
				return fmt.Errorf("saved the iPod database but could not finish updating iTunes preferences: %w", err)
			}
			return err
		}
		for _, path := range backups {
			report.Backup(path)
		}
	}
	if voice.Generate != nil {
		report.VoiceOver(len(voice.Paths))
		if err := voice.Generate(ctx); err != nil {
			if setLabel != nil {
				return fmt.Errorf("saved settings but left the volume label unchanged because recording failed: %w", err)
			}
			return fmt.Errorf("settings saved, could not record VoiceOver announcements: %w", err)
		}
	}
	if setLabel != nil {
		if err := setLabel(ctx); err != nil {
			return err
		}
	}
	report.SettingsUpdated()
	return nil
}
