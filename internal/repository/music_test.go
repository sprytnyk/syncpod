package repository

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"testing"

	"syncpod/internal/music"
)

func TestGaplessMP3(t *testing.T) {
	dir := testMusic(t)
	info := testMP3Frames(5154)
	copy(info[36:], "Info")
	info[43] = 15
	binary.BigEndian.PutUint32(info[44:], 5153)
	copy(info[156:], "LAME3.99r")
	copy(info[177:], []byte{0x24, 0x02, 0x40})

	mono := make([]byte, 208)
	copy(mono, []byte{0xff, 0xf3, 0x80, 0xc0})
	low := bytes.Repeat(mono, 5)
	copy(low[13:], "Xing")
	low[20], low[24] = 1, 4
	copy(low[25:], "LAME3.100")
	copy(low[46:], []byte{0x12, 0x34, 0x56})
	invalid := bytes.Clone(low)
	copy(invalid[46:], []byte{0xff, 0xff, 0xff})
	unknown := bytes.Clone(low)
	copy(unknown[25:], "other")
	short := make([]byte, 104)
	copy(short, []byte{0xff, 0xfb, 0x10, 0})
	copy(short[36:], "Info")
	short[43], short[47] = 15, 1

	for _, tc := range []struct {
		name string
		data []byte
		want music.Gapless
	}{
		{"Info", info, music.Gapless{Delay: 576, Padding: 1728, Samples: 5935104}},
		{"Xing mono MPEG-2", low, music.Gapless{Delay: 291, Padding: 1686, Samples: 903}},
		{"missing tag", testMP3Frames(4), music.Gapless{}},
		{"unknown encoder", unknown, music.Gapless{}},
		{"impossible padding", invalid, music.Gapless{}},
		{"short Xing data", append(short, testMP3Frames(1)...), music.Gapless{}},
		{"wrong frame count", info[:417*4], music.Gapless{}},
		{"not first frame", append(testMP3Frames(1), info...), music.Gapless{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must(t, dir.WriteFile("song.mp3", tc.data, 0600))
			s, err := metadata(dir, "song.mp3")
			must(t, err)
			if s.Gapless != tc.want || s.Audio != sha256.Sum256(tc.data) {
				t.Fatalf("got %+v, want %+v with unchanged audio", s.Gapless, tc.want)
			}
		})
	}
}

func TestMetadataWithExtendedID3Header(t *testing.T) {
	dir := testMusic(t)
	audio := testMP3Frames(2)
	for _, tc := range []struct {
		name      string
		version   byte
		extended  []byte
		titleSize [4]byte
	}{
		{"ID3v2.3", 3, []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}, [4]byte{0, 0, 0, 129}},
		{"ID3v2.4", 4, []byte{0, 0, 0, 6, 1, 0}, [4]byte{0, 0, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			title := strings.Repeat("A", 128)
			body := append(tc.extended, "TIT2"...)
			body = append(body, tc.titleSize[:]...)
			body = append(body, 0, 0, 0)
			body = append(body, title...)
			addText := func(id string, encoding byte, value string) {
				body = append(body, id...)
				body = append(body, 0, 0, 0, byte(len(value)+1), 0, 0, encoding)
				body = append(body, value...)
			}
			addText("TPE1", 0, "Bj\xf6rk\x00")
			addText("TCON", 1, "\xfe\xff\x00P\x00o\x00p")
			addText("TPOS", 0, "2/3")
			tag := []byte{'I', 'D', '3', tc.version, 0, 0x40, 0, 0, byte(len(body) >> 7), byte(len(body) & 127)}
			data := append(append(tag, body...), audio...)
			must(t, dir.WriteFile("tagged.mp3", data, 0600))
			s, err := metadata(dir, "tagged.mp3")
			must(t, err)
			if s.Title != title || s.Artist != "Björk" || s.Genre != "Pop" || s.Disc != 2 {
				t.Fatalf("tags %+v", s.Tags)
			}
			if s.Audio != sha256.Sum256(audio) || s.Digest != sha256.Sum256(data) {
				t.Fatal("incorrect audio or file digest")
			}
		})
	}
}

func TestLowSampleRateMP3(t *testing.T) {
	dir := testMusic(t)
	for _, tc := range []struct {
		name                 string
		header               byte
		size, rate, duration int
	}{
		{"MPEG-2", 0xf3, 208, 22050, 52},
		{"MPEG-2.5", 0xe3, 417, 11025, 104},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := make([]byte, tc.size)
			copy(frame, []byte{0xff, tc.header, 0x80, 0})
			audio := bytes.Repeat(frame, 2)
			must(t, dir.WriteFile("song.mp3", audio, 0600))
			s, err := metadata(dir, "song.mp3")
			must(t, err)
			if s.Rate != tc.rate || s.Duration != tc.duration || s.Bitrate != 64 || s.Audio != sha256.Sum256(audio) {
				t.Fatalf("unexpected audio %+v", s.Tags)
			}
		})
	}
}

func TestInvalidMP3(t *testing.T) {
	dir := testMusic(t)
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"short ID3", []byte("ID3\x04\x00\x00\x00\x00\x00\x10"), "truncated ID3"},
		{"short frame", testMP3Frames(2)[:600], "truncated MP3 frame at end of file: got 183 of 417 bytes"},
		{"short last frame", testMP3Frames(3)[:3*417-44], "truncated MP3 frame at end of file: got 373 of 417 bytes"},
		{"reserved version", append(testMP3Frames(1), 0xff, 0xeb, 0x90, 0), "invalid or unsupported MP3"},
		{"sample rate change", append(testMP3Frames(1), 0xff, 0xfb, 0x94, 0), "invalid or unsupported MP3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			must(t, dir.WriteFile("song.mp3", tc.data, 0600))
			if _, err := metadata(dir, "song.mp3"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}
