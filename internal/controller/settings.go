package controller

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"syncpod/internal/service"
)

type settingField struct {
	key, label, off, on string
	value               *service.Toggle
}

func settingFields(p *service.Preferences) []settingField {
	return []settingField{
		{"music-sync", "Music sync", "manual", "automatic", &p.AutomaticMusic},
		{"podcast-sync", "Podcast sync", "manual", "automatic", &p.AutomaticPodcasts},
		{"disk-use", "Enable disk use", "off", "on", &p.DiskUse},
		{"open-itunes", "Open iTunes on connect", "off", "on", &p.OpenOnAttach},
		{"checked-only", "Sync checked only", "off", "on", &p.CheckedOnly},
	}
}

func (o *options) parseSettings(args []string) error {
	fields := append(settingFields(&o.changes.Preferences), settingField{"voiceover", "Track VoiceOver", "off", "on", &o.changes.VoiceOver})
	seen := make(map[string]bool)
	for len(args) > 0 {
		key, value, ok := strings.Cut(args[0], "=")
		if !ok || strings.Contains(filepath.ToSlash(key), "/") {
			break
		}
		if key == "" || value == "" {
			return fmt.Errorf("expected KEY=VALUE, got %q", args[0])
		}
		args = args[1:]
		if seen[key] {
			return fmt.Errorf("duplicate setting %q", key)
		}
		seen[key] = true
		if key == "name" {
			o.changes.Name = value
			continue
		}
		if err := setToggle(fields, key, value); err != nil {
			return err
		}
	}
	if o.dryRun && len(seen) == 0 {
		return errors.New("specify a setting to preview with --dry-run")
	}
	return o.parseTarget(args)
}

func setToggle(fields []settingField, key, value string) error {
	for _, f := range fields {
		if key != f.key {
			continue
		}
		switch value {
		case f.off:
			*f.value = service.Off
		case f.on:
			*f.value = service.On
		default:
			return fmt.Errorf("expected %s=%s or %s=%s", key, f.off, key, f.on)
		}
		return nil
	}
	return fmt.Errorf("unknown setting %q", key)
}

func setting(value service.Toggle, off, on string) string {
	switch value {
	case service.Off:
		return off
	case service.On:
		return on
	default:
		return "unknown"
	}
}

func (r *reporter) PreviewSettings(mount string, preview service.SettingsPreview) error {
	if preview.Changes != (service.SettingsChange{}) {
		return r.previewChanges(mount, preview)
	}
	s := preview.Settings
	var b strings.Builder
	indent := ""
	if r.verbose {
		indent = "  "
	}
	row := func(key string, value any) {
		fmt.Fprintf(&b, "%s%s  %v\n", indent, r.color.paint("36", fmt.Sprintf("%-13s", key)), value)
	}
	if r.verbose {
		fmt.Fprintln(&b, r.color.paint("1;34", "Device"))
		row("Mountpoint", clean(mount))
		row("Tracks", s.Tracks)
		row("Playlists", s.Playlists)
		row("Free space", fmt.Sprintf("%.2f GiB", float64(s.Free)/(1<<30)))
		fmt.Fprintln(&b, "\n"+r.color.paint("1;34", "Settings"))
	}
	row("name", clean(s.Name))
	if s.PlaybackBytes != 0 {
		row("voiceover", setting(s.VoiceOver, "off", "on"))
	}
	if !r.verbose {
		fmt.Fprintln(&b)
	}
	for _, f := range settingFields(&s.Preferences) {
		row(f.key, setting(*f.value, f.off, f.on))
	}
	if s.VoiceOverMismatch() {
		value := setting(s.VoiceOver, "off", "on")
		fmt.Fprintln(&b, "\nThe saved VoiceOver preference differs. Syncing may change this setting.")
		fmt.Fprintf(&b, "To keep it %s, run 'syncpod settings voiceover=%s' for this Shuffle.\n", value, value)
	}
	if r.verbose {
		fmt.Fprintln(&b, "\n"+r.color.paint("1;34", "Database"))
		row("iTunesDB", fmt.Sprintf("v%d (%s)", s.Version, byteCount(s.DatabaseBytes)))
		if s.PlaybackBytes != 0 {
			row("iTunesSD", byteCount(s.PlaybackBytes))
		}
		if s.PreferenceSource != "" {
			row("Preferences", s.PreferenceSource)
		}
	}
	if s.PreferenceError != nil {
		r.Warning(s.PreferenceError)
	}
	return r.writePreview(b.String())
}

func byteCount(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s + " bytes"
}

func (r *reporter) SettingsUpdated() {
	if r.changes > 0 {
		fmt.Fprintln(r.out, r.color.paint("1;32", "Updated "+quantity(r.changes, "setting")+"."))
	}
}
