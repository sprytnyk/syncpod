package repository

import (
	"bytes"
	"io/fs"
	"os"
	"strings"
	"sync"
	"testing"
)

func TestSyncUnverifiedDatabase(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct {
		name, base, wantError string
		remove                bool
	}{
		{"Video verification", databaseBase, "check iPod after replacing database", false},
		{"Shuffle replacement", playbackBase, "finish interrupted iTunesSD update", true},
		{"Shuffle verification", playbackBase, "check iPod after replacing database", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := testMusic(t)
			var dir *os.Root
			var playback []byte
			if tc.base == playbackBase {
				dir = newShuffle(t)
				_, playback = readPair(t, dir)
			} else {
				dir = deviceWithDatabase(t, "empty.itdb")
			}
			original, err := load(dir)
			must(t, err)
			backup, _ := backupPaths(original, playback)
			var once sync.Once
			ctx := observedContext{t.Context(), func() {
				paths, err := fs.Glob(dir.FS(), tc.base+".*.tmp")
				must(t, err)
				if len(paths) != 1 || strings.Contains(paths[0], ".bak.") {
					return
				}
				once.Do(func() {
					if tc.remove {
						must(t, dir.Remove(paths[0]))
						return
					}
					must(t, dir.WriteFile(paths[0], []byte("damaged"), 0600))
				})
			}}
			var out, stderr bytes.Buffer
			code := testCLI().Run(ctx, []string{source.Name(), dir.Name()}, nil, &out, &stderr)
			if code != 1 || !strings.Contains(stderr.String(), tc.wantError) || !strings.Contains(stderr.String(), backup) {
				t.Fatalf("exit %d, stderr %q", code, &stderr)
			}
			current, err := load(dir)
			must(t, err)
			if bytes.Equal(original, current) {
				t.Fatal("expected the database to have been replaced")
			}
			must(t, verifyFile(dir, backup, original))
			files, err := fs.Glob(dir.FS(), musicDir+"/F*/*.MP3")
			must(t, err)
			if len(files) != 2 {
				t.Fatalf("expected two copied tracks, got %v", files)
			}
			if strings.Contains(out.String(), "Added ") || strings.Contains(out.String(), "tracks failed") {
				t.Fatalf("reported a track count after an unverified update: %s", &out)
			}
		})
	}
}
