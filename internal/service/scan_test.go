package service

import (
	"context"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/synctest"

	"syncpod/internal/music"
)

type scanRepository struct {
	testRepository
	tracks []music.Track
	songs  []Song
	reads  []string
}

func (r *scanRepository) Tracks() []music.Track { return r.tracks }

func (r *scanRepository) ReadTrack(track music.Track) (*Song, error) {
	r.reads = append(r.reads, track.Path)
	if track.Path == "missing.mp3" {
		return nil, fs.ErrNotExist
	}
	return &Song{Audio: [32]byte{1}, Digest: [32]byte{2}}, nil
}

func (r *scanRepository) SourcePaths(context.Context) ([]string, error) {
	var paths []string
	for _, s := range r.songs {
		paths = append(paths, s.Source)
	}
	return paths, nil
}

func (r *scanRepository) ReadSource(path string) (Song, error) {
	for _, s := range r.songs {
		if s.Source == path {
			return s, nil
		}
	}
	panic("unexpected source path")
}

type scanReport struct {
	testReport
	skipped []string
	warning error
	failure error
	scans   [][2]int
}

func (r *scanReport) Skipped(path string)        { r.skipped = append(r.skipped, path) }
func (r *scanReport) Warning(err error)          { r.warning = err }
func (r *scanReport) Failed(_ string, err error) { r.failure = err }

func (r *scanReport) ScanProgress(done, total int) error {
	r.scans = append(r.scans, [2]int{done, total})
	return nil
}

func TestScanMatchesAudioAndWholeFiles(t *testing.T) {
	tags := music.Tags{Artist: "Björk", Title: "Song", Size: 100}
	renamed := music.Tags{Title: "Renamed", Size: 100}
	retagged := music.Tags{Artist: "Bjork", Title: "Song", Size: 120}
	live := Song{Source: "live.mp3", Tags: tags, Audio: [32]byte{3}, Digest: [32]byte{4}}
	repo := &scanRepository{
		tracks: []music.Track{{Path: "other.m4a", Tags: tags}, {Path: "original.MP3", Tags: tags}},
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
	tags := music.Tags{Artist: "Band", Title: "Song", Size: 100}
	repo := &scanRepository{
		tracks: []music.Track{{Path: "missing.mp3", Tags: tags}, {Path: "other.mp3", Tags: tags}},
		songs: []Song{
			{Source: "same.mp3", Tags: tags, Audio: [32]byte{1}},
			{Source: "different.mp3", Tags: tags, Audio: [32]byte{3}},
		},
	}
	var report scanReport
	result, err := scan(t.Context(), repo, &report)
	if err != nil || result.failed != 1 || result.skipped != 1 || len(result.songs) != 0 {
		t.Fatalf("scan %+v, error %v", result, err)
	}
	if !slices.Equal(report.skipped, []string{"same.mp3"}) || !errors.Is(report.warning, fs.ErrNotExist) || !errors.Is(report.failure, fs.ErrNotExist) {
		t.Fatalf("report %+v", report)
	}
	if !slices.Equal(report.scans, [][2]int{{0, 2}, {1, 2}, {2, 2}}) {
		t.Fatalf("scan progress %v", report.scans)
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
		return matchKey(music.Tags{Artist: artist, Title: title})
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

func TestReadSourcesStopsEarly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		paths := strings.Fields("a b c d e f g h i j k l m n o p")
		var got []string
		for song, err := range readSources(t.Context(), &testRepository{}, paths) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, song.Source)
			if len(got) == 5 {
				break
			}
		}
		if !slices.Equal(got, paths[:5]) {
			t.Fatalf("read %v, want %v", got, paths[:5])
		}
	})
}
