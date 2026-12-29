package controller

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"syncpod/internal/service"
)

type painter bool

func (p painter) paint(code, text string) string {
	if !p {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	s, err := f.Stat()
	return err == nil && s.Mode()&os.ModeCharDevice != 0
}

func colorFor(w io.Writer) painter {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return painter(os.Getenv("FORCE_COLOR") != "" || terminal(w) && os.Getenv("TERM") != "dumb")
}

type command struct {
	name, arguments           string
	summary, details, verbose string
}

var commands = []command{
	{
		name:    "list",
		summary: "List mounted iPods by name and mountpoint.",
	},
	{
		name:      "settings",
		arguments: "[KEY=VALUE ...] [IPOD]",
		summary:   "Show or change iPod settings.",
		verbose:   "show device details, database sizes and backup paths",
	},
	{
		name:      "voiceover",
		arguments: "--rebuild [IPOD]",
		summary:   "Rebuild VoiceOver recordings on a Shuffle.",
		details:   "To turn track announcements on or off, use 'syncpod settings voiceover=on'\nor 'syncpod settings voiceover=off'.\n\nUse --rebuild only to replace recordings with Piper. This permanently\nreplaces track, playlist and system recordings, including Apple's originals.\nPreview the files with 'syncpod voiceover -n --verbose --rebuild'.",
		verbose:   "list recording paths",
	},
	{
		name:      "clear",
		arguments: "[IPOD]",
		summary:   "Delete music and regular playlists from the iPod.",
		details:   "Syncpod also deletes play counts, indexed album covers and VoiceOver\nannouncements for tracks and playlists. It keeps your iPod settings.\n\nDeletion is permanent. A database backup cannot restore media files.",
		verbose:   "show file paths before and during deletion",
	},
	{
		name:      "eject",
		arguments: "[IPOD]",
		summary:   "Eject the iPod.",
		details:   "Close files on the iPod. Run this command from outside its mountpoint.\nWait for confirmation before unplugging it.",
		verbose:   "show the iPod mountpoint",
	},
}

func usage(p painter, cmd command) string {
	program := p.paint("1;35", "syncpod")
	line := func(name, args string) string {
		if name != "" {
			name = p.paint("1;32", name) + " "
		}
		return program + " " + name + p.paint("1;36", "[options]") + " " + p.paint("1;33", args)
	}
	prefix := p.paint("1;34", "usage:") + " "
	if cmd.name == "list" {
		return prefix + program + " " + p.paint("1;32", cmd.name)
	}
	if cmd.name != "" {
		return prefix + line(cmd.name, cmd.arguments)
	}
	return prefix + line("", "SOURCE [IPOD]") + "\n       " + line("COMMAND", "...")
}

func help(out io.Writer, cmd command) {
	p := colorFor(out)
	var b strings.Builder
	heading := func(title string) {
		fmt.Fprintln(&b, "\n"+p.paint("1;34", title))
	}
	row := func(code, label, description string, width int) {
		parts := strings.Split(label, ", ")
		for i, part := range parts {
			parts[i] = p.paint(code, part)
		}
		padding := strings.Repeat(" ", max(0, width-len(label)))
		fmt.Fprintf(&b, "  %s%s  %s\n", strings.Join(parts, ", "), padding, description)
	}
	option := func(label, description string) {
		row("1;36", label, description, len("-n, --dry-run"))
	}

	fmt.Fprintln(&b, usage(p, cmd))
	fmt.Fprintln(&b)
	if cmd.name == "" {
		cmd.summary = "Sync MP3s to an iPod. Syncpod skips duplicates and keeps existing tracks."
		cmd.verbose = "show file paths and disk space"
	}
	fmt.Fprintln(&b, cmd.summary)
	if cmd.name != "list" {
		fmt.Fprintln(&b, "If only one iPod is mounted, omit IPOD. Otherwise, use the exact name")
		fmt.Fprintln(&b, "or mountpoint from 'syncpod list'.")
	}
	if cmd.details != "" {
		fmt.Fprintln(&b, "\n"+cmd.details)
	}

	switch cmd.name {
	case "":
		fmt.Fprintln(&b, "Run 'syncpod COMMAND -h' for command options.")
		heading("commands:")
		for _, c := range commands {
			row("1;32", c.name, c.summary, len("-n, --dry-run"))
		}
	case "settings":
		heading("examples:")
		fmt.Fprintln(&b, "  syncpod settings")
		fmt.Fprintln(&b, "  syncpod settings -n name=\"My iPod\"")
		fmt.Fprintln(&b, "  syncpod settings music-sync=manual disk-use=on")
		fmt.Fprintln(&b, "  syncpod settings voiceover=on")
		fmt.Fprintln(&b, "  syncpod settings voiceover=off")
		heading("settings:")
		field := func(key, values, description string) {
			fmt.Fprintf(&b, "  %s  %s  %s\n", p.paint("1;32", fmt.Sprintf("%-12s", key)),
				p.paint("1;33", fmt.Sprintf("%-16s", values)), description)
		}
		field("name", "TEXT", "iPod name and volume label")
		field("voiceover", "on|off", "Speak the artist and title (Shuffle only)")
		for _, f := range settingFields(&service.Preferences{}) {
			values := f.off + "|" + f.on
			if f.on == "on" {
				values = "on|off"
			}
			field(f.key, values, f.label)
		}
		fmt.Fprintln(&b, "\nThe volume label uses up to 11 characters. Changing it unmounts the iPod on Linux.")
		heading("VoiceOver on iPod Shuffle:")
		fmt.Fprintln(&b, "  Press the VoiceOver button during playback to hear the track name.")
		fmt.Fprintln(&b, "  Turning VoiceOver on uses existing recordings. Piper can add missing ones.")
		fmt.Fprintln(&b, "  Turning it off silences track names and keeps the recordings.")
		fmt.Fprintln(&b, "  You can still hear battery alerts.")
	}

	heading("options:")
	if cmd.name != "list" {
		option("-n, --dry-run", "preview changes without writing")
		if cmd.name == "" {
			option("--verify", "read back copied and reused MP3s before updating the library")
		}
		option("--verbose", cmd.verbose)
	}
	option("-h, --help", "show this help and exit")
	if cmd.name == "" {
		option("-v, --version", "print the version and exit")
	}
	io.WriteString(out, b.String())
}

func printError(out io.Writer, err error) {
	p := colorFor(out)
	fmt.Fprintln(out, "syncpod:", p.paint("1;35", "error:"), p.paint("35", clean(err.Error())))
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, s)
}
