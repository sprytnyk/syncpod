package controller

import (
	"fmt"
	"io"
	"strings"
	"time"

	"syncpod/internal/service"
)

type reporter struct {
	confirmationTime        time.Duration
	in                      io.Reader
	out, stderr             io.Writer
	verbose, dryRun, inline bool
	showCheck               bool
	color                   painter
	inlineWidth, changes    int
}

func (r *reporter) CheckingDatabase() error {
	if !r.verbose && !r.showCheck {
		return nil
	}
	_, err := fmt.Fprintln(r.out, "Checking iPod database...")
	return err
}

func (r *reporter) writePreview(text string) error {
	if r.dryRun {
		text = r.color.paint("1;33", "Dry run. No changes made.") + "\n" + text
	}
	_, err := io.WriteString(r.out, text)
	return err
}

func (r *reporter) PreviewEject(mount string) error {
	if !r.dryRun && !r.verbose {
		return nil
	}
	return r.writePreview("Eject the iPod at " + r.color.paint("1;36", clean(mount)) + ".\n")
}

func (r *reporter) Library(name string, tracks int) error {
	if r.verbose {
		_, err := fmt.Fprintln(r.out, quantity(tracks, "track"), "on", clean(name))
		return err
	}
	if r.inline {
		return r.progressLine("Scanning MP3s...", false)
	}
	return nil
}

func (r *reporter) ScanProgress(done, total int) error {
	if total == 0 {
		return r.progressLine("No MP3s found.", true)
	}
	return r.countProgress("Scanning MP3s", done, total)
}

func (r *reporter) PreparingCovers(done, total int) error {
	return r.countProgress("Preparing album covers", done, total)
}

func (r *reporter) FinalizeProgress(done, total int) error {
	return r.countProgress("Finalizing tracks", done, total)
}

func (r *reporter) countProgress(label string, done, total int) error {
	if total == 0 {
		return nil
	}
	if !r.inline && done > 0 && done < total {
		reachedMilestone := done*10/total > (done-1)*10/total
		if total < 10 || !reachedMilestone {
			return nil
		}
	}
	line := fmt.Sprintf("%s... %d/%d (%d%%)", label, done, total, done*100/total)
	return r.progressLine(line, done == total)
}

func (r *reporter) Skipped(path string) {
	if r.verbose {
		fmt.Fprintln(r.out, r.color.paint("33", "Skipped"), clean(path))
	}
}

func (r *reporter) Failed(path string, err error) {
	r.finishInline()
	fmt.Fprintf(r.stderr, "%s %s: %s\n", colorFor(r.stderr).paint("31", "Failed"), clean(path), clean(err.Error()))
}

func (r *reporter) Space(required, free uint64) {
	if r.verbose {
		fmt.Fprintf(r.out, "%.3f GiB needed, %.2f GiB free\n", float64(required)/(1<<30), float64(free)/(1<<30))
	}
}

func (r *reporter) Preview(t service.Transfer) {
	if !r.verbose {
		return
	}
	label := "Would add"
	if t.Reused {
		label = "Would reuse"
	}
	fmt.Fprintln(r.out, r.color.paint("36", label), clean(t.Source))
}

func (r *reporter) Progress(p service.TransferProgress) error {
	labels := [...]string{service.Copied: "Copied", service.Reused: "Reused", service.Verified: "Verified"}
	line := fmt.Sprintf("%s %d/%d", r.color.paint("36", labels[p.Action]), p.Done, p.Total)
	if p.Done > 0 {
		line += transferStats(p.BytesPerSecond, p.Elapsed)
		if r.verbose {
			line += " " + clean(p.Track.Source) + " to " + clean(p.Track.Destination)
		}
	}
	return r.progressLine(line, p.Done == p.Total)
}

func (r *reporter) progressLine(line string, complete bool) error {
	if !r.inline {
		if r.dryRun && !r.verbose {
			return nil
		}
		_, err := fmt.Fprintln(r.out, line)
		return err
	}
	width := len(line)
	line += strings.Repeat(" ", max(0, r.inlineWidth-width))
	if complete {
		line += "\n"
		width = 0
	}
	if _, err := fmt.Fprint(r.out, "\r", line); err != nil {
		return err
	}
	r.inlineWidth = width
	return nil
}

func (r *reporter) finishInline() {
	if r.inlineWidth > 0 {
		fmt.Fprintln(r.out)
		r.inlineWidth = 0
	}
}

func transferStats(bytesPerSecond float64, elapsed time.Duration) string {
	rate := bytesPerSecond / 1e6
	speed := strings.TrimSuffix(fmt.Sprintf("%.1f", rate), ".0")
	if rate > 0 && rate < 0.1 {
		speed = "<0.1"
	}
	precision := time.Second
	if elapsed < time.Second {
		precision = time.Millisecond
	}
	return fmt.Sprintf(" %s MB/s %s", speed, elapsed.Round(precision))
}

func (r *reporter) Restored(path string) {
	action := "Restored"
	if r.dryRun {
		action = "Would restore"
	}
	fmt.Fprintln(r.out, action, "iPod database from", clean(path))
}

func (r *reporter) RecoveredArtwork() {
	if r.dryRun {
		fmt.Fprintln(r.out, "Would finish writing album covers.")
	} else {
		fmt.Fprintln(r.out, "Finished writing album covers.")
	}
}

func (r *reporter) Backup(path string) {
	if r.verbose {
		fmt.Fprintln(r.out, "Backup", clean(path))
	}
}

func (r *reporter) SyncingDirectories() error {
	_, err := fmt.Fprintln(r.out, "Syncing music directories...")
	return err
}

func (r *reporter) UpdatingDatabase() error {
	_, err := fmt.Fprintln(r.out, "Updating iPod database...")
	return err
}

func (r *reporter) SavingCache() {
	fmt.Fprintln(r.out, "Saving track cache...")
}

func (r *reporter) Artwork(done, total int) error {
	if r.dryRun {
		_, err := fmt.Fprintln(r.out, "Would write", quantity(total, "album cover")+".")
		return err
	}
	return r.countProgress("Writing album covers", done, total)
}

func (r *reporter) VoiceOver(count int) {
	fmt.Fprintf(r.out, "Generating VoiceOver announcements (%d)...\n", count)
}

func (r *reporter) Warning(err error) {
	r.finishInline()
	fmt.Fprintln(r.stderr, colorFor(r.stderr).paint("33", "Could not"), clean(err.Error()))
}

func quantity(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return fmt.Sprintf("%d %s", n, noun)
}

func (r *reporter) Summary(added, skipped, failed int) {
	r.finishInline()
	tracks := quantity(added, "track")
	duplicates := quantity(skipped, "duplicate")
	var line string
	switch {
	case r.dryRun:
		line = r.color.paint("1;33", "Dry run.") + " Would add " + tracks
		if skipped > 0 {
			line += ", skip " + duplicates
		}
	case added == 0 && failed == 0:
		line = "No new tracks"
		if skipped > 0 {
			line += ". Skipped " + duplicates
		}
	default:
		line = r.color.paint("1;32", "Added "+tracks)
		if skipped > 0 {
			line += ", skipped " + duplicates
		}
	}
	if failed > 0 {
		line += ". " + r.color.paint("31", quantity(failed, "track")+" failed")
	}
	fmt.Fprintln(r.out, line+".")
}
