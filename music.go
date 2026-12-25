package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"syncpod/internal/itunesdb"
)

type song struct {
	source string
	digest [32]byte
	itunesdb.Tags
}

func textTag(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	enc, b := b[0], b[1:]
	var value string
	switch enc {
	case 0:
		var s strings.Builder
		for _, v := range b {
			if v == 0 {
				break
			}
			s.WriteRune(rune(v))
		}
		value = s.String()
	case 1, 2:
		var order binary.ByteOrder = binary.BigEndian
		if bytes.HasPrefix(b, []byte{255, 254}) {
			order = binary.LittleEndian
		}
		var units []uint16
		for len(b) >= 2 {
			v := order.Uint16(b)
			if v == 0 {
				break
			}
			if v != 0xfeff {
				units = append(units, v)
			}
			b = b[2:]
		}
		value = string(utf16.Decode(units))
	case 3:
		value, _, _ = strings.Cut(string(b), "\x00")
	}
	return strings.TrimSpace(strings.ToValidUTF8(value, "�"))
}

func number(s string) int {
	s, _, _ = strings.Cut(s, "/")
	s, _, _ = strings.Cut(s, "-")
	v, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil {
		return 0
	}
	return int(v)
}

func syncsafe(b []byte) int {
	return int(b[0])<<21 | int(b[1])<<14 | int(b[2])<<7 | int(b[3])
}

func readID3(m *itunesdb.Tags, b []byte, version, flags byte) {
	if flags&0x40 != 0 && len(b) >= 4 {
		n := syncsafe(b)
		if version == 3 {
			n = int(binary.BigEndian.Uint32(b)) + 4
		}
		if n > len(b) {
			return
		}
		b = b[n:]
	}
	for len(b) >= 10 && b[0] != 0 {
		id := string(b[:4])
		size := int(binary.BigEndian.Uint32(b[4:]))
		if version == 4 {
			size = syncsafe(b[4:])
		}
		if size > len(b)-10 {
			return
		}
		data := b[10 : 10+size]
		b = b[10+size:]
		if id[0] != 'T' || size > 65536 {
			continue
		}
		value := textTag(data)
		if value == "" {
			continue
		}
		switch id {
		case "TIT2":
			m.Title = value
		case "TPE1":
			m.Artist = value
		case "TALB":
			m.Album = value
		case "TCON":
			m.Genre = value
		case "TRCK":
			m.Number = number(value)
		case "TPOS":
			m.Disc = number(value)
		case "TYER", "TDRC":
			m.Year = number(value)
		}
	}
}

func readAudio(m *itunesdb.Tags, reader *bufio.Reader) error {
	frames, total, samples, lastBitrate := 0, 0, 0, 0
	for {
		data, err := reader.Peek(4)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		if data[0] != 255 || data[1]&0xe6 != 0xe2 {
			break
		}
		version := (data[1] >> 3) & 3
		if version == 1 {
			break
		}
		rate := [4]int{44100, 48000, 32000, 0}[(data[2]>>2)&3]
		code := data[2] >> 4
		kbps := [16]int{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 0}[code]
		perFrame := 1152
		if version != 3 {
			kbps = [16]int{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160, 0}[code]
			rate /= 2
			if version == 0 {
				rate /= 2
			}
			perFrame = 576
		}
		if kbps == 0 || rate == 0 || (frames > 0 && rate != m.Rate) {
			break
		}
		size := perFrame*125*kbps/rate + int((data[2]>>1)&1)
		if _, err := reader.Discard(size); err != nil {
			return fmt.Errorf("truncated MP3 frame: %w", err)
		}
		m.Rate = rate
		if frames > 0 && kbps != lastBitrate {
			m.VBR = true
		}
		lastBitrate = kbps
		samples += perFrame
		frames++
		total += kbps
	}
	if frames < 2 {
		return errors.New("invalid or unsupported MP3")
	}
	m.Duration = (samples*1000 + m.Rate/2) / m.Rate
	m.Bitrate = (total + frames/2) / frames
	return nil
}

func metadata(dir *os.Root, name string) (song, error) {
	s := song{source: name}
	f, err := dir.Open(name)
	if err != nil {
		return s, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<32-1 {
		return s, errors.New("expected a regular MP3 file smaller than 4 GiB")
	}
	s.Size = int(info.Size())
	hash := sha256.New()
	reader := bufio.NewReaderSize(io.TeeReader(f, hash), 64<<10)
	stem := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	artist, title, ok := strings.Cut(stem, " - ")
	if !ok || title == "" {
		title = stem
	}
	if !ok || artist == "" {
		artist = "Unknown Artist"
	}
	s.Artist, s.Title, s.Album = artist, title, "Unknown Album"
	data, err := reader.Peek(10)
	if err != nil {
		return s, errors.New("missing MP3 header")
	}
	if string(data[:3]) == "ID3" {
		size := syncsafe(data[6:10])
		if size > s.Size-10 {
			return s, errors.New("truncated ID3")
		}
		version, flags := data[3], data[5]
		reader.Discard(10)
		if version == 3 || version == 4 {
			tag := make([]byte, size)
			if _, err = io.ReadFull(reader, tag); err != nil {
				return s, err
			}
			readID3(&s.Tags, tag, version, flags)
		} else if _, err = reader.Discard(size); err != nil {
			return s, err
		}
	}
	if !utf8.ValidString(s.Title + s.Artist) {
		return s, errors.New("invalid text encoding")
	}
	if err = readAudio(&s.Tags, reader); err != nil {
		return s, err
	}
	if _, err = io.Copy(io.Discard, reader); err != nil {
		return s, err
	}
	copy(s.digest[:], hash.Sum(nil))
	return s, nil
}

type duplicateKey struct {
	artist, title string
	size          int
}

func matchKey(m itunesdb.Tags) duplicateKey {
	return duplicateKey{
		artist: strings.ToUpper(strings.TrimSpace(m.Artist)),
		title:  strings.ToUpper(strings.TrimSpace(m.Title)),
		size:   m.Size,
	}
}

type candidate struct {
	duration int
	path     string
	digest   [sha256.Size]byte
	checked  bool
}

type trackIndex map[duplicateKey][]candidate

func fileDigest(dir *os.Root, path string, size int) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	info, err := dir.Lstat(path)
	if err != nil {
		return digest, err
	}
	if !info.Mode().IsRegular() || info.Size() != int64(size) {
		return digest, fmt.Errorf("unexpected file or size at %s", path)
	}
	f, err := dir.Open(path)
	if err != nil {
		return digest, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return digest, err
	}
	copy(digest[:], h.Sum(nil))
	return digest, nil
}

func (seen trackIndex) duplicate(device *os.Root, key duplicateKey, s song) (bool, error) {
	matches := seen[key]
	for i := range matches {
		m := &matches[i]
		if delta := m.duration - s.Duration; delta < -1500 || delta > 1500 {
			continue
		}
		if !m.checked {
			if !fs.ValidPath(m.path) || !strings.HasPrefix(strings.ToLower(m.path), "ipod_control/music/") {
				return false, fmt.Errorf("invalid iPod track path %q", m.path)
			}
			digest, err := fileDigest(device, m.path, s.Size)
			if err != nil {
				return false, fmt.Errorf("check iPod track: %w", err)
			}
			m.digest = digest
			m.checked = true
		}
		if m.digest == s.digest {
			return true, nil
		}
	}
	return false, nil
}

type plan struct {
	songs           []song
	skipped, failed int
}

func scan(ctx context.Context, source, device *os.Root, existing []itunesdb.Track, report func(string, error)) (plan, error) {
	var result plan
	mount, err := device.Stat(".")
	if err != nil {
		return result, err
	}
	seen := make(trackIndex)
	for _, t := range existing {
		key := matchKey(t.Tags)
		seen[key] = append(seen[key], candidate{duration: t.Duration, path: trackPath(t)})
	}
	err = fs.WalkDir(source.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if os.SameFile(info, mount) {
				if path == "." {
					return errors.New("the source is the iPod mountpoint")
				}
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(path), ".mp3") {
			return nil
		}
		s, err := metadata(source, path)
		var duplicate bool
		key := matchKey(s.Tags)
		if err == nil {
			duplicate, err = seen.duplicate(device, key, s)
		}
		if err != nil {
			result.failed++
			report(path, err)
			return nil
		}
		if duplicate {
			result.skipped++
			report(path, nil)
			return nil
		}
		result.songs = append(result.songs, s)
		seen[key] = append(seen[key], candidate{duration: s.Duration, digest: s.digest, checked: true})
		return nil
	})
	return result, err
}
