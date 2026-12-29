package repository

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

	"syncpod/internal/music"
	"syncpod/internal/service"
)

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

func readID3(m *music.Tags, b []byte, version, flags byte) (cover []byte) {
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
		format := b[9]
		data := b[10 : 10+size]
		b = b[10+size:]
		if id == "APIC" && format == 0 {
			if pic, front := attachedPicture(data); len(pic) > 0 && (front || cover == nil) {
				cover = pic
			}
			continue
		}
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
	return cover
}

func readTags(tags *music.Tags, reader *bufio.Reader) ([]byte, error) {
	header, err := reader.Peek(10)
	if err != nil {
		return nil, errors.New("missing MP3 header")
	}
	if string(header[:3]) != "ID3" {
		return nil, nil
	}
	size := syncsafe(header[6:10])
	if size > tags.Size-10 {
		return nil, errors.New("truncated ID3")
	}
	version, flags := header[3], header[5]
	reader.Discard(10)
	if version != 3 && version != 4 {
		_, err := reader.Discard(size)
		return nil, err
	}
	tag := make([]byte, size)
	if _, err := io.ReadFull(reader, tag); err != nil {
		return nil, err
	}
	return readID3(tags, tag, version, flags), nil
}

func readAudio(s *service.Song, reader *bufio.Reader) error {
	audio := sha256.New()
	var tag lameTag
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
		if kbps == 0 || rate == 0 || (frames > 0 && rate != s.Rate) {
			break
		}
		size := perFrame*125*kbps/rate + int((data[2]>>1)&1)
		frame, err := reader.Peek(size)
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("truncated MP3 frame at end of file: got %d of %d bytes", len(frame), size)
		}
		if err != nil {
			return fmt.Errorf("read MP3 frame: %w", err)
		}
		if frames == 0 {
			tag = readLAME(frame, perFrame)
		} else if kbps != lastBitrate {
			s.VBR = true
		}
		audio.Write(frame)
		reader.Discard(size)
		s.Rate = rate
		lastBitrate = kbps
		samples += perFrame
		frames++
		total += kbps
	}
	if frames < 2 {
		return errors.New("invalid or unsupported MP3")
	}
	s.Gapless = tag.gapless(frames, samples)
	s.Duration = (samples*1000 + s.Rate/2) / s.Rate
	s.Bitrate = (total + frames/2) / frames
	copy(s.Audio[:], audio.Sum(nil))
	return nil
}

func metadata(dir *os.Root, name string) (service.Song, error) {
	s := service.Song{Source: name}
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
	cover, err := readTags(&s.Tags, reader)
	if err != nil {
		return s, err
	}
	if len(cover) > 0 {
		s.CoverDigest = sha256.Sum256(cover)
		s.CoverSize = len(cover)
	}
	if !utf8.ValidString(s.Title + s.Artist) {
		return s, errors.New("invalid text encoding")
	}
	if err := readAudio(&s, reader); err != nil {
		return s, err
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		return s, err
	}
	copy(s.Digest[:], hash.Sum(nil))
	return s, nil
}

func (l *repository) SourcePaths(ctx context.Context) ([]string, error) {
	mount, err := l.dir.Stat(".")
	if err != nil {
		return nil, err
	}
	var paths []string
	err = fs.WalkDir(l.source.FS(), ".", func(path string, entry fs.DirEntry, walkErr error) error {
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
		if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".mp3") {
			paths = append(paths, path)
		}
		return nil
	})
	return paths, err
}

func (l *repository) ReadSource(path string) (service.Song, error) {
	return metadata(l.source, path)
}

func validTrackPath(path string) bool {
	return fs.ValidPath(path) && !strings.Contains(path, "\\") && strings.HasPrefix(strings.ToLower(path), "ipod_control/music/")
}

func (l *musicStore) ReadTrack(track music.Track) (*service.Song, error) {
	path := track.Path
	if !validTrackPath(path) {
		return nil, fmt.Errorf("invalid iPod track path %q", path)
	}
	info, err := statRegularFile(l.dir, path, track.Size)
	if err != nil {
		l.cache.forget(path)
		return nil, err
	}
	if cached := l.cache.lookup(path, info); cached != nil {
		return cached, nil
	}
	file, err := metadata(l.dir, path)
	if err != nil {
		l.cache.forget(path)
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	l.cache.remember(path, info, &file)
	return &file, nil
}

func fileDigest(dir *os.Root, path string, size int) ([sha256.Size]byte, error) {
	var digest [sha256.Size]byte
	if _, err := statRegularFile(dir, path, size); err != nil {
		return digest, err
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
