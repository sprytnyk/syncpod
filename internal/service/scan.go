package service

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"syncpod/internal/itunesdb"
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

func matchKey(m itunesdb.Tags) duplicateKey {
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
	track itunesdb.Track
	file  *Song
}

type trackIndex struct {
	bySize map[int][]*candidate
	byName map[duplicateKey][]*candidate
	repo   Repository
}

func (seen trackIndex) add(t itunesdb.Track, file *Song) {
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

func (seen trackIndex) duplicate(s Song) (bool, error) {
	var missing error
	for _, c := range seen.byName[matchKey(s.Tags)] {
		if err := c.load(seen.repo); err != nil {
			missing = fmt.Errorf("check iPod track: %w", err)
			continue
		}
		if c.file.Audio == s.Audio {
			return true, missing
		}
	}
	for _, c := range seen.bySize[s.Size] {
		if c.load(seen.repo) == nil && c.file.Digest == s.Digest {
			return true, missing
		}
	}
	return false, missing
}

type scanResult struct {
	songs           []Song
	skipped, failed int
	deviceError     bool
}

func scan(ctx context.Context, repo Repository, report Reporter) (scanResult, error) {
	var result scanResult
	seen := trackIndex{
		bySize: make(map[int][]*candidate),
		byName: make(map[duplicateKey][]*candidate),
		repo:   repo,
	}
	tracks := repo.Tracks()
	report.Library(repo.Name(), len(tracks))
	for _, t := range tracks {
		if strings.EqualFold(filepath.Ext(t.Path), ".mp3") {
			seen.add(t, nil)
		}
	}
	err := repo.WalkSource(ctx, func(s Song, err error) {
		var duplicate bool
		if err == nil {
			duplicate, err = seen.duplicate(s)
			if err != nil {
				result.deviceError = true
			}
		}
		switch {
		case duplicate:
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
			seen.add(itunesdb.Track{Tags: s.Tags}, &s)
		}
	})
	return result, err
}
