package service

import (
	"context"
	"testing"
)

func (*testRepository) Volume(context.Context) (Volume, error) { panic("unexpected volume read") }

func TestFATLabel(t *testing.T) {
	for name, want := range map[string]string{
		"iPod Red": "IPOD RED", "ipod 128gb": "IPOD 128GB", "Midnight Runner": "MIDNIGHT RU",
		" Music/2026 🎵 ": "MUSIC_2026", "Пісня": "_____", "a+b:c": "A_B_C",
	} {
		if got, err := fatLabel(name); err != nil || got != want {
			t.Errorf("label(%q)=%q, %v, want %q", name, got, err, want)
		}
	}
	for _, name := range []string{"", "  ", "a\nb", " \t", "bad\xff", " -x"} {
		if _, err := fatLabel(name); err == nil {
			t.Errorf("accepted %q", name)
		}
	}
}
