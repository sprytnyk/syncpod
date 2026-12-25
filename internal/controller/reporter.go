package controller

import (
	"fmt"
	"io"

	"syncpod/internal/service"
)

type reporter struct {
	out, stderr             io.Writer
	verbose, dryRun         bool
	inline, progressStarted bool
	color                   painter
}

func (r *reporter) Library(name string, tracks int) {
	if r.verbose {
		fmt.Fprintf(r.out, "%d tracks on %s\n", tracks, clean(name))
	}
}

func (r *reporter) Skipped(path string) {
	if r.verbose {
		fmt.Fprintln(r.out, r.color.paint("33", "Skipped"), clean(path), "(duplicate)")
	}
}

func (r *reporter) Failed(path string, err error) {
	fmt.Fprintf(r.stderr, "%s %s: %s\n", colorFor(r.stderr).paint("31", "Failed"), clean(path), clean(err.Error()))
}

func (r *reporter) Space(required, free uint64) {
	if r.verbose {
		fmt.Fprintf(r.out, "%.3f GiB needed, %.2f GiB free\n", float64(required)/(1<<30), float64(free)/(1<<30))
	}
}

func (r *reporter) Preview(t service.Transfer) {
	label := "Would add"
	if t.Reused {
		label = "Would reuse"
	}
	fmt.Fprintln(r.out, r.color.paint("36", label), clean(t.Source))
}

func (r *reporter) Progress(action service.Action, done, total int, t service.Transfer) error {
	labels := [...]string{service.Copied: "Copied", service.Reused: "Reused", service.Verified: "Verified"}
	label := r.color.paint("36", labels[action])
	var err error
	switch {
	case r.inline:
		_, err = fmt.Fprintf(r.out, "\r%s %d/%d", label, done, total)
		if err == nil {
			r.progressStarted = true
		}
	case r.verbose && done > 0:
		_, err = fmt.Fprintf(r.out, "%s %d/%d %s -> %s\n", label, done, total, clean(t.Source), t.Destination)
	default:
		_, err = fmt.Fprintf(r.out, "%s %d/%d\n", label, done, total)
	}
	return err
}

func (r *reporter) Backup(path string) {
	if r.verbose {
		fmt.Fprintln(r.out, "Backup", clean(path))
	}
}

func (r *reporter) Warning(err error) {
	fmt.Fprintln(r.stderr, "Could not", clean(err.Error()))
}

func (r *reporter) Summary(added, skipped, failed int) {
	if r.progressStarted {
		fmt.Fprintln(r.out)
	}
	label := r.color.paint("1;32", "Added")
	if r.dryRun {
		label = r.color.paint("1;33", "Dry run: would add")
	}
	fmt.Fprintf(r.out, "%s %d, skipped %d, failed %d\n", label, added, skipped, failed)
}
