package controller

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"syncpod/internal/service"
)

func (r *reporter) previewChanges(mount string, s service.SettingsPreview) error {
	var b strings.Builder
	if r.verbose {
		fmt.Fprintln(&b, "Mountpoint", clean(mount))
		if s.PreferenceSource != "" {
			fmt.Fprintln(&b, "Preferences", s.PreferenceSource)
		}
	}
	changes := s.Changes
	renamed := changes.Name != "" && changes.Name != s.Name
	label := s.Label
	var oldName, oldLabel string
	width := len("automatic")
	if renamed {
		oldName = strconv.Quote(clean(s.Name))
		width = max(width, utf8.RuneCountInString(oldName))
	}
	if label.New != "" {
		oldLabel = strconv.Quote(clean(label.Old))
		width = max(width, utf8.RuneCountInString(oldLabel))
	}
	r.changes = 0
	row := func(key, before, after string) {
		if r.changes == 0 {
			fmt.Fprintln(&b, r.color.paint("1;34", fmt.Sprintf("%-13s  %-*s  New", "Setting", width, "Current")))
		}
		fmt.Fprintf(&b, "%s  %-*s  %s\n", r.color.paint("36", fmt.Sprintf("%-13s", key)), width, before, r.color.paint("1;32", after))
		r.changes++
	}
	if renamed {
		row("name", oldName, strconv.Quote(changes.Name))
	}
	if label.New != "" {
		row("volume label", oldLabel, strconv.Quote(label.New))
		if renamed {
			r.changes--
		}
	}
	if changes.VoiceOver != service.Unknown && changes.VoiceOver != s.VoiceOver {
		row("voiceover", setting(s.VoiceOver, "off", "on"), setting(changes.VoiceOver, "off", "on"))
	}
	fields := settingFields(&s.Preferences)
	for i, f := range settingFields(&changes.Preferences) {
		before, after := *fields[i].value, *f.value
		if after != service.Unknown && before != after {
			row(f.key, setting(before, f.off, f.on), setting(after, f.off, f.on))
		}
	}
	if changes.VoiceOver != service.Unknown && changes.VoiceOver == s.VoiceOver && s.VoiceOverMismatch() {
		fmt.Fprintf(&b, "VoiceOver is already %s. Only the saved preference needs updating.\n", setting(s.VoiceOver, "off", "on"))
		r.changes++
	}
	if r.changes == 0 {
		fmt.Fprintln(&b, "Settings already match.")
	}
	if label.Unmounts {
		fmt.Fprintln(&b, r.color.paint("1;33", "Changing the volume label will unmount the iPod."), "Reconnect it afterwards.")
	}
	if changes.AutomaticMusic == service.On && s.AutomaticMusic != service.On ||
		changes.AutomaticPodcasts == service.On && s.AutomaticPodcasts != service.On {
		fmt.Fprintln(&b, r.color.paint("1;33", "Automatic sync can remove tracks when you connect to iTunes."))
	}
	if changes.VoiceOver == service.On && (r.verbose || r.dryRun) {
		v := s.Recordings
		if v.Tracks+v.Playlists == 0 {
			fmt.Fprintln(&b, "No missing announcements.")
		} else {
			fmt.Fprintf(&b, "Missing announcements for %s and %s.\n", quantity(v.Tracks, "track"), quantity(v.Playlists, "playlist"))
		}
		r.recordingPaths(&b, v.Paths)
	}
	return r.writePreview(b.String())
}
