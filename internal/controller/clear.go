package controller

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"syncpod/internal/service"
)

func (r *reporter) PreviewClear(mount string, s service.ClearSummary) error {
	var b strings.Builder
	device := r.color.paint("1;36", clean(mount))
	switch {
	case s.Resume:
		fmt.Fprintln(&b, "Resume interrupted cleanup on", device)
	case len(s.Remove) == 0 && len(s.Rewrite) == 0:
		return r.writePreview("Music library already empty on " + device + ".\n")
	default:
		fmt.Fprintf(&b, "Remove %s and %s from %s\n", quantity(s.Tracks, "track"), quantity(s.Playlists, "playlist"), device)
	}
	fmt.Fprintf(&b, "%s to delete (%.2f MB)\n", quantity(len(s.Remove), "file"), float64(s.Bytes)/1e6)
	if r.verbose {
		for _, path := range s.Rewrite {
			fmt.Fprintln(&b, r.color.paint("36", "Rebuild"), clean(path))
		}
		for _, path := range s.Remove {
			fmt.Fprintln(&b, r.color.paint("31", "Delete"), clean(path))
		}
	}
	if !r.dryRun {
		fmt.Fprintln(&b, r.color.paint("1;31", "Deletion is permanent."), "A database backup cannot restore media files.")
	}
	return r.writePreview(b.String())
}

func (r *reporter) ConfirmClear(ctx context.Context, mount string) error {
	return r.confirmMount(ctx, mount, "clear music")
}

func (r *reporter) confirmMount(ctx context.Context, mount, action string) error {
	name := filepath.Base(mount)
	if name == string(filepath.Separator) {
		name = filepath.VolumeName(mount)
	}
	if r.in == nil || name == "" || name != clean(name) {
		return errors.New("cannot confirm mountpoint")
	}
	prompt := r.color.paint("1;33", strconv.Quote(name))
	if _, err := fmt.Fprintf(r.out, "Type %s to %s: ", prompt, action); err != nil {
		return err
	}
	start := time.Now()
	defer func() { r.confirmationTime += time.Since(start) }()
	answer := make(chan string, 1)
	go func() {
		line, err := bufio.NewReader(r.in).ReadSlice('\n')
		if err != nil {
			answer <- ""
			return
		}
		answer <- strings.TrimSuffix(string(line[:len(line)-1]), "\r")
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case text := <-answer:
		if text != name {
			return errors.New("confirmation did not match, nothing changed")
		}
		return nil
	}
}

func (r *reporter) CheckProgress(done, total int) error {
	return r.countProgress("Checking files", done, total)
}

func (r *reporter) DeleteProgress(done, total int, path string) error {
	line := fmt.Sprintf("%s %d/%d", r.color.paint("31", "Deleted"), done, total)
	if r.verbose && done > 0 {
		line += " " + clean(path)
	}
	return r.progressLine(line, done == total)
}

func (r *reporter) Cleared(backup string) {
	r.Backup(backup)
	fmt.Fprintln(r.out, r.color.paint("1;32", "Music cleared."))
}
