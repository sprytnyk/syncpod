package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"syncpod/internal/itunesdb"
)

var errTracksFailed = errors.New("some tracks failed")

func syncMusic(ctx context.Context, o options, out, stderr io.Writer) error {
	source, err := os.OpenRoot(o.source)
	if err != nil {
		return err
	}
	defer source.Close()
	dir, err := openDevice(o.ipod)
	if err != nil {
		return err
	}
	defer dir.Close()
	return syncLibrary(ctx, o, source, dir, out, stderr)
}

func syncLibrary(ctx context.Context, o options, source, dir *os.Root, out, stderr io.Writer) error {
	original, err := load(dir)
	if err != nil {
		return err
	}
	db, err := itunesdb.Parse(original)
	if err != nil {
		return err
	}
	p := colorFor(out)
	if o.verbose {
		fmt.Fprintf(out, "%d tracks on %s\n", len(db.Tracks), clean(dir.Name()))
	}
	result, err := scan(ctx, source, dir, db.Tracks, func(path string, err error) {
		if err != nil {
			fmt.Fprintf(stderr, "%s %s: %s\n", colorFor(stderr).paint("31", "Failed"), clean(path), clean(err.Error()))
		} else if o.verbose {
			fmt.Fprintln(out, p.paint("33", "Skipped"), clean(path), "(duplicate)")
		}
	})
	if err != nil {
		return err
	}
	n := len(result.songs)
	label := p.paint("1;32", "Added")
	if o.dryRun {
		label = p.paint("1;33", "Dry run: would add")
	}
	if n > 0 {
		err = addSongs(ctx, o, source, dir, original, db, result.songs, out)
		if err != nil {
			result.failed += n
			n = 0
		}
	}
	fmt.Fprintf(out, "%s %d, skipped %d, failed %d\n", label, n, result.skipped, result.failed)
	if err != nil {
		return err
	}
	if result.failed != 0 {
		return errTracksFailed
	}
	return nil
}

func addSongs(ctx context.Context, o options, source, dir *os.Root, original []byte, db *itunesdb.Database, songs []song, out io.Writer) error {
	targets, err := destinations(dir, songs)
	if err != nil {
		return err
	}
	updated, err := db.Update(targets)
	if err != nil {
		return err
	}
	required := uint64(len(original) + len(updated))
	for _, s := range songs {
		required += uint64(s.Size)
	}
	free, err := freeSpace(dir.Name())
	if err != nil {
		return err
	}
	if o.verbose {
		fmt.Fprintf(out, "%.3f GiB needed, %.2f GiB free\n", float64(required)/(1<<30), float64(free)/(1<<30))
	}
	if required+(256<<20) > free {
		return errors.New("insufficient space with a 256 MiB reserve")
	}
	if o.dryRun {
		label := colorFor(out).paint("36", "Would add")
		for _, s := range songs {
			fmt.Fprintln(out, label, clean(s.source))
		}
		return nil
	}
	inline := !o.verbose && terminal(out)
	progress := copyProgress(out, songs, targets, o.verbose, inline)
	progress(0)
	backup, err := install(ctx, source, dir, original, updated, songs, targets, progress)
	if inline {
		fmt.Fprintln(out)
	}
	if err != nil {
		return err
	}
	if o.verbose {
		fmt.Fprintln(out, "Backup", clean(filepath.Join(dir.Name(), backup)))
	}
	return nil
}

func copyProgress(out io.Writer, songs []song, targets []itunesdb.Track, verbose, inline bool) func(int) {
	label := colorFor(out).paint("36", "Copied")
	if inline {
		return func(i int) {
			fmt.Fprintf(out, "\r%s %d/%d", label, i, len(songs))
		}
	}
	return func(i int) {
		fmt.Fprintf(out, "%s %d/%d", label, i, len(songs))
		if verbose && i > 0 {
			fmt.Fprintf(out, " %s -> %s", clean(songs[i-1].source), trackPath(targets[i-1]))
		}
		fmt.Fprintln(out)
	}
}
