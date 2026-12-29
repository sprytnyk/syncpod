package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"syncpod/internal/service"
)

func TestRebuildPreviewAndConfirmation(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, in: strings.NewReader("wrong\n"), verbose: true, dryRun: true}
	s := service.VoiceOverSummary{Tracks: 2, Playlists: 1, Messages: 3, Paths: []string{"Tracks/A\n.wav"}}
	if err := r.PreviewRebuild("RED", s); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Dry run", "recordings on RED", "2 tracks, 1 playlist, 3 system messages", "permanently replaces", "Tracks/A�.wav"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
	r.dryRun = false
	if err := r.ConfirmRebuild(t.Context(), "RED"); err == nil || !strings.Contains(out.String(), "to rebuild VoiceOver recordings") {
		t.Fatalf("wrong confirmation: %v, %q", err, out.String())
	}
	r.in = strings.NewReader("RED\r\n")
	if err := r.ConfirmRebuild(t.Context(), "RED"); err != nil {
		t.Fatal(err)
	}
}

func TestClearConfirmationRequiresCompleteInput(t *testing.T) {
	r := reporter{out: io.Discard, in: strings.NewReader("RED")}
	if err := r.ConfirmClear(t.Context(), "RED"); err == nil {
		t.Fatal("accepted unterminated confirmation")
	}
	r.in = strings.NewReader("RED\n")
	if err := r.ConfirmClear(t.Context(), "R\nED"); err == nil {
		t.Fatal("accepted unsafe mount name")
	}
	reader, writer := io.Pipe()
	defer writer.Close()
	r.in = reader
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.ConfirmClear(ctx, "RED"); !errors.Is(err, context.Canceled) {
		t.Fatalf("confirmation after cancellation: %v", err)
	}
}

func TestRecoveryReport(t *testing.T) {
	var out bytes.Buffer
	r := reporter{out: &out, dryRun: true}
	r.Restored("db.bak")
	r.Summary(1, 2, 0)
	r.dryRun = false
	r.Restored("db.bak")
	r.VoiceOver(1)
	r.Summary(1, 2, 0)
	r.Summary(0, 1, 0)
	want := "Would restore iPod database from db.bak\nDry run. Would add 1 track, skip 2 duplicates.\n" +
		"Restored iPod database from db.bak\nGenerating VoiceOver announcements (1)...\n" +
		"Added 1 track, skipped 2 duplicates.\nNo new tracks. Skipped 1 duplicate.\n"
	if got := out.String(); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
