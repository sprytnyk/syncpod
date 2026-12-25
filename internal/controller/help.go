package controller

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"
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
	if _, off := os.LookupEnv("NO_COLOR"); off {
		return false
	}
	return painter(os.Getenv("FORCE_COLOR") != "" || terminal(w) && os.Getenv("TERM") != "dumb")
}

func usage(p painter) string {
	return "Sync MP3s to an iPod.\n\n" + p.paint("1;34", "Usage:") + "\n  " +
		p.paint("1;35", "syncpod") + " " + p.paint("1;36", "[options]") + " " + p.paint("1;33", "<source> <ipod-mountpoint>")
}

func help(out io.Writer) {
	p := colorFor(out)
	fmt.Fprintln(out, usage(p))
	fmt.Fprintln(out, "\n"+p.paint("1;34", "Options:"))
	fmt.Fprintln(out, "  "+p.paint("1;36", "-n, --dry-run")+"   Preview changes without writing")
	fmt.Fprintln(out, "      "+p.paint("1;36", "--verify")+"    Read back copied and reused MP3s before updating iTunesDB")
	fmt.Fprintln(out, "                  Skipped duplicates are not rechecked")
	fmt.Fprintln(out, "      "+p.paint("1;36", "--verbose")+"   Show detailed output")
	fmt.Fprintln(out, "  "+p.paint("1;36", "-h, --help")+"      Show help")
	fmt.Fprintln(out, "  "+p.paint("1;36", "-v, --version")+"   Show version")
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, s)
}
