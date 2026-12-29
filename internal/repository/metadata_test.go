package repository

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"

	"syncpod/internal/music"
)

func TestUnreadableTagsKeepAudioAndFilename(t *testing.T) {
	dir := testMusic(t)
	audio := testMP3Frames(2)
	for _, tc := range []struct {
		name           string
		version, flags byte
		body           string
	}{
		{"unsupported version", 2, 0, "title"},
		{"oversized extended header", 4, 0x40, "\x00\x00\x00\x10"},
		{"truncated frame", 3, 0, "TIT2\x00\x00\x00\x09\x00\x00short"},
		{"non-text frame", 3, 0, "APIC\x00\x00\x00\x01\x00\x00x"},
		{"empty title", 4, 0, "TIT2\x00\x00\x00\x01\x00\x00\x03"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tag := []byte{'I', 'D', '3', tc.version, 0, tc.flags, 0, 0, 0, byte(len(tc.body))}
			data := append(append(tag, tc.body...), audio...)
			const name = "Artist - Song.mp3"
			must(t, dir.WriteFile(name, data, 0600))
			s, err := metadata(dir, name)
			must(t, err)
			if s.Title != "Song" || s.Artist != "Artist" || s.Audio != sha256.Sum256(audio) || s.Digest != sha256.Sum256(data) {
				t.Fatalf("incorrect fallback or audio boundaries: %+v", s)
			}
		})
	}
}

func TestReadTrackDropsStaleCacheEntry(t *testing.T) {
	dir := newDevice(t)
	lib := loadLibrary(t, nil, dir)
	track := music.Track{Path: musicDir + "/F00/BAD.MP3", Tags: music.Tags{Size: 64}}
	must(t, dir.WriteFile(track.Path, bytes.Repeat([]byte{0}, track.Size), 0600))
	lib.cache.files[track.Path] = cachedTrack{Size: 63}
	if _, err := lib.ReadTrack(track); err == nil || !strings.Contains(err.Error(), track.Path) {
		t.Fatalf("expected a file-specific error: %v", err)
	}
	if _, ok := lib.cache.files[track.Path]; ok || !lib.CacheChanged() {
		t.Fatal("kept a stale cache entry after an invalid MP3")
	}
	for _, name := range []string{"../song.mp3", itunesDir + "/song.mp3", musicDir + "/F00\\song.mp3"} {
		if _, err := lib.ReadTrack(music.Track{Path: name}); err == nil || !strings.Contains(err.Error(), "invalid iPod track path") {
			t.Errorf("unsafe path %q: %v", name, err)
		}
	}
}
