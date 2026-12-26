package service

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"testing"

	"syncpod/internal/itunesdb"
)

type scanRepository struct {
	testRepository
	tracks []itunesdb.Track
	songs  []Song
	reads  []string
}

func (r *scanRepository) Tracks() []itunesdb.Track { return r.tracks }

func (r *scanRepository) ReadTrack(track itunesdb.Track) (*Song, error) {
	r.reads = append(r.reads, track.Path)
	if track.Path == "missing.mp3" {
		return nil, fs.ErrNotExist
	}
	return &Song{Audio: [32]byte{1}, Digest: [32]byte{2}}, nil
}

func (r *scanRepository) WalkSource(_ context.Context, visit func(Song, error)) error {
	for _, s := range r.songs {
		visit(s, nil)
	}
	return nil
}

type scanReport struct {
	testReport
	skipped []string
	warning error
	failure error
}

func (r *scanReport) Skipped(path string)        { r.skipped = append(r.skipped, path) }
func (r *scanReport) Warning(err error)          { r.warning = err }
func (r *scanReport) Failed(_ string, err error) { r.failure = err }

func TestScanMatchesAudioAndWholeFiles(t *testing.T) {
	tags := itunesdb.Tags{Artist: "Björk", Title: "Song", Size: 100}
	renamed := itunesdb.Tags{Title: "Renamed", Size: 100}
	retagged := itunesdb.Tags{Artist: "Bjork", Title: "Song", Size: 120}
	live := Song{Source: "live.mp3", Tags: tags, Audio: [32]byte{3}, Digest: [32]byte{4}}
	repo := &scanRepository{
		tracks: []itunesdb.Track{{Path: "other.m4a", Tags: tags}, {Path: "original.MP3", Tags: tags}},
		songs: []Song{
			{Source: "retagged.mp3", Tags: retagged, Audio: [32]byte{1}},
			{Source: "renamed.mp3", Tags: renamed, Digest: [32]byte{2}},
			live,
			{Source: "copy.mp3", Tags: tags, Audio: live.Audio},
		},
	}
	var report scanReport
	result, err := scan(t.Context(), repo, &report)
	if err != nil || result.failed != 0 || result.skipped != 3 || !slices.Equal(result.songs, []Song{live}) {
		t.Fatalf("scan %+v, error %v", result, err)
	}
	if !slices.Equal(report.skipped, []string{"retagged.mp3", "renamed.mp3", "copy.mp3"}) {
		t.Fatalf("skipped %v", report.skipped)
	}
	if !slices.Equal(repo.reads, []string{"original.MP3"}) {
		t.Fatalf("device reads %v", repo.reads)
	}
}

func TestScanWithMissingRecording(t *testing.T) {
	tags := itunesdb.Tags{Artist: "Band", Title: "Song", Size: 100}
	repo := &scanRepository{
		tracks: []itunesdb.Track{{Path: "missing.mp3", Tags: tags}, {Path: "other.mp3", Tags: tags}},
		songs: []Song{
			{Source: "same.mp3", Tags: tags, Audio: [32]byte{1}},
			{Source: "different.mp3", Tags: tags, Audio: [32]byte{3}},
		},
	}
	var report scanReport
	result, err := scan(t.Context(), repo, &report)
	if err != nil || !result.deviceError || result.failed != 1 || result.skipped != 1 || len(result.songs) != 0 {
		t.Fatalf("scan %+v, error %v", result, err)
	}
	if !slices.Equal(report.skipped, []string{"same.mp3"}) || !errors.Is(report.warning, fs.ErrNotExist) || !errors.Is(report.failure, fs.ErrNotExist) {
		t.Fatalf("report %+v", report)
	}
}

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
