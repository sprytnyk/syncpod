package service

import (
	"testing"

	"syncpod/internal/itunesdb"
)

func TestMatchText(t *testing.T) {
	for input, want := range map[string]string{
		"  Björk\t  Guðmundsdóttir ": "BJORK GUÐMUNDSDOTTIR",
		"CaFe\u0301\u00a0Noir":       "CAFE NOIR",
		"Ắ a\u0306\u0301":            "A A",
		"Київ":                       "КИЇВ",
		"і\u0308":                    "І\u0308",
		"夜の歌":                        "夜の歌",
	} {
		if got := matchText(input); got != want {
			t.Errorf("matchText(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestArtistArticle(t *testing.T) {
	key := func(artist, title string) duplicateKey {
		return matchKey(itunesdb.Tags{Artist: artist, Title: title})
	}
	want := key("The Beatles", "The End")
	if key("beatles,  THE", "The End") != want {
		t.Fatal("artist names with a moved article did not match")
	}
	if key("Beatles", "The End") == want {
		t.Fatal("matched an artist without the article")
	}
	if key("The Beatles", "End, The") == want {
		t.Fatal("moved the article in a song title")
	}
}
