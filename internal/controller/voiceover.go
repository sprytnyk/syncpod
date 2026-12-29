package controller

import (
	"context"
	"fmt"
	"strings"

	"syncpod/internal/service"
)

func (r *reporter) PreviewRebuild(mount string, s service.VoiceOverSummary) error {
	var b strings.Builder
	fmt.Fprintln(&b, "Rebuild VoiceOver recordings on", r.color.paint("1;36", clean(mount)))
	fmt.Fprintf(&b, "%s, %s, %s\n", quantity(s.Tracks, "track"), quantity(s.Playlists, "playlist"), quantity(s.Messages, "system message"))
	fmt.Fprintln(&b, r.color.paint("1;31", "This permanently replaces recordings, including Apple's originals."))
	r.recordingPaths(&b, s.Paths)
	return r.writePreview(b.String())
}

func (r *reporter) recordingPaths(b *strings.Builder, paths []string) {
	if r.verbose {
		for _, name := range paths {
			fmt.Fprintln(b, clean(name))
		}
	}
}

func (r *reporter) ConfirmRebuild(ctx context.Context, mount string) error {
	return r.confirmMount(ctx, mount, "rebuild VoiceOver recordings")
}
