package service

import (
	"context"
	"fmt"
	"iter"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unicode"

	"syncpod/internal/music"
)

type duplicateKey struct {
	artist, title string
}

var latinBase = func() map[rune]rune {
	base := make(map[rune]rune)
	for _, group := range []string{
		"AÀÁÂÃÄÅĀĂĄǍǞǠǺȀȂȦḀẠẢẤẦẨẪẬẮẰẲẴẶ",
		"BḂḄḆ", "CÇĆĈĊČḈ", "DĎḊḌḎḐḒ",
		"EÈÉÊËĒĔĖĘĚȄȆȨḔḖḘḚḜẸẺẼẾỀỂỄỆ",
		"FḞ", "GĜĞĠĢǦǴḠ", "HĤȞḢḤḦḨḪẖ",
		"IÌÍÎÏĨĪĬĮİǏȈȊḬḮỈỊ", "JĴǰ", "KĶǨḰḲḴ",
		"LĹĻĽḶḸḺḼ", "MḾṀṂ", "NÑŃŅŇǸṄṆṈṊ",
		"OÒÓÔÕÖŌŎŐƠǑǪǬȌȎȪȬȮȰṌṎṐṒỌỎỐỒỔỖỘỚỜỞỠỢ",
		"PṔṖ", "RŔŖŘȐȒṘṚṜṞ", "SŚŜŞŠȘṠṢṤṦṨ", "TŢŤȚṪṬṮṰẗ",
		"UÙÚÛÜŨŪŬŮŰŲƯǓǕǗǙǛȔȖṲṴṶṸṺỤỦỨỪỬỮỰ",
		"VṼṾ", "WŴẀẂẄẆẈẘ", "XẊẌ", "YÝŶŸȲẎỲỴỶỸẙ", "ZŹŻŽẐẒẔ",
	} {
		for _, r := range group[1:] {
			base[r] = rune(group[0])
		}
	}
	return base
}()

func matchText(s string) string {
	latin := false
	return strings.Map(func(r rune) rune {
		if latin && r >= '\u0300' && r <= '\u036f' {
			return -1
		}
		r = unicode.ToUpper(r)
		if base, ok := latinBase[r]; ok {
			r = base
		}
		latin = r >= 'A' && r <= 'Z'
		return r
	}, strings.Join(strings.Fields(s), " "))
}

func matchKey(m music.Tags) duplicateKey {
	artist := matchText(m.Artist)
	if name, ok := strings.CutPrefix(artist, "THE "); ok {
		artist = name + ", THE"
	}
	return duplicateKey{
		artist: artist,
		title:  matchText(m.Title),
	}
}

type candidate struct {
	track music.Track
	file  *Song
}

type trackIndex struct {
	bySize map[int][]*candidate
	byName map[duplicateKey][]*candidate
	repo   Repository
}

func (seen trackIndex) add(t music.Track, file *Song) {
	c := &candidate{track: t, file: file}
	seen.bySize[t.Size] = append(seen.bySize[t.Size], c)
	key := matchKey(t.Tags)
	seen.byName[key] = append(seen.byName[key], c)
}

func (c *candidate) load(repo Repository) error {
	if c.file != nil {
		return nil
	}
	file, err := repo.ReadTrack(c.track)
	if err != nil {
		return err
	}
	c.file = file
	return nil
}

func (seen trackIndex) duplicate(s Song) (*candidate, error) {
	var missing error
	for _, c := range seen.byName[matchKey(s.Tags)] {
		if err := c.load(seen.repo); err != nil {
			missing = fmt.Errorf("check iPod track: %w", err)
			continue
		}
		if c.file.Audio == s.Audio {
			return c, missing
		}
	}
	for _, c := range seen.bySize[s.Size] {
		if c.load(seen.repo) == nil && c.file.Digest == s.Digest {
			return c, missing
		}
	}
	return nil, missing
}

type scanResult struct {
	songs           []Song
	repairs         map[string]Song
	skipped, failed int
}

func scan(ctx context.Context, repo Repository, report Reporter) (scanResult, error) {
	result := scanResult{repairs: make(map[string]Song)}
	seen := trackIndex{
		bySize: make(map[int][]*candidate),
		byName: make(map[duplicateKey][]*candidate),
		repo:   repo,
	}
	tracks := repo.Tracks()
	if err := report.Library(repo.Name(), len(tracks)); err != nil {
		return result, err
	}
	for _, t := range tracks {
		if strings.EqualFold(filepath.Ext(t.Path), ".mp3") {
			seen.add(t, nil)
		}
	}
	paths, err := repo.SourcePaths(ctx)
	if err != nil {
		return result, err
	}
	if err := report.ScanProgress(0, len(paths)); err != nil {
		return result, err
	}
	done := 0
	for s, err := range readSources(ctx, repo, paths) {
		var duplicate *candidate
		if err == nil {
			duplicate, err = seen.duplicate(s)
		}
		switch {
		case duplicate != nil:
			if duplicate.track.MissingArtwork && s.CoverSize > 0 && duplicate.file.Digest == s.Digest {
				result.repairs[duplicate.track.Path] = s
				duplicate.track.MissingArtwork = false
			}
			if err != nil {
				report.Warning(err)
			}
			result.skipped++
			report.Skipped(s.Source)
		case err != nil:
			result.failed++
			report.Failed(s.Source, err)
		default:
			result.songs = append(result.songs, s)
			seen.add(music.Track{Tags: s.Tags}, &s)
		}
		done++
		if err := report.ScanProgress(done, len(paths)); err != nil {
			return result, err
		}
	}
	return result, ctx.Err()
}

func readSources(ctx context.Context, repo Repository, paths []string) iter.Seq2[Song, error] {
	return func(yield func(Song, error) bool) {
		type result struct {
			song Song
			err  error
		}
		workers := min(4, runtime.GOMAXPROCS(0), len(paths))
		streams := make([]chan result, workers)
		var readers sync.WaitGroup
		ctx, cancel := context.WithCancel(ctx)
		defer func() {
			cancel()
			readers.Wait()
		}()
		for worker := range workers {
			streams[worker] = make(chan result, 1)
			readers.Go(func() {
				for i := worker; i < len(paths) && ctx.Err() == nil; i += workers {
					song, err := repo.ReadSource(paths[i])
					select {
					case streams[worker] <- result{song, err}:
					case <-ctx.Done():
						return
					}
				}
			})
		}
		for i := range paths {
			select {
			case next := <-streams[i%workers]:
				if ctx.Err() != nil || !yield(next.song, next.err) {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
}
