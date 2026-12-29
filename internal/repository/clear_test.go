package repository

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func ignoreProgress(service.Action, int) error { return nil }

func clearTestDevice(t *testing.T, shuffle bool) (*os.Root, *os.Root) {
	t.Helper()
	source := testMusic(t)
	var dir *os.Root
	if shuffle {
		dir = newShuffle(t)
	} else {
		dir = deviceWithDatabase(t, "empty.itdb")
	}
	mustSync(t, source, dir, io.Discard, io.Discard)
	return source, dir
}

func clearCLI(t *testing.T, dir *os.Root, answer string, code int, flags ...string) string {
	t.Helper()
	var out bytes.Buffer
	args := append([]string{"clear"}, flags...)
	got := testCLI().Run(t.Context(), append(args, dir.Name()), strings.NewReader(answer), &out, &out)
	if got != code {
		t.Fatalf("exit %d, want %d: %s", got, code, out.String())
	}
	return out.String()
}

func confirm(dir *os.Root) string { return filepath.Base(dir.Name()) + "\n" }

func TestClearProgress(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	_, dir := clearTestDevice(t, false)
	plain := clearCLI(t, dir, confirm(dir), 0)
	const stages = "Checking files... 0/3 (0%)\nChecking files... 3/3 (100%)\n" +
		"Updating iPod database...\nDeleted 0/3\n"
	if !strings.HasPrefix(plain, "Checking iPod database...\n") ||
		!strings.Contains(plain, stages+"Deleted 1/3\nDeleted 2/3\nDeleted 3/3\nSyncing music directories...\nMusic cleared.\nTotal time: ") {
		t.Fatal(plain)
	}

	_, dir = clearTestDevice(t, false)
	verbose := clearCLI(t, dir, confirm(dir), 0, "--verbose")
	for _, want := range []string{stages, "Deleted 1/3 " + musicDir, "Deleted 2/3 " + musicDir,
		"Deleted 3/3 " + cachePath + "\nSyncing music directories...\nBackup ", "Music cleared.\n"} {
		if !strings.Contains(verbose, want) {
			t.Fatalf("missing %q in %q", want, verbose)
		}
	}
}

func TestClearProgressFailure(t *testing.T) {
	_, dir := clearTestDevice(t, false)
	lib := loadLibrary(t, nil, dir)
	plan, err := lib.PrepareClear(t.Context())
	must(t, err)
	_, err = plan.Apply(t.Context(), func(action service.Action, done int) error {
		if action == service.Deleted && done == 1 {
			return io.ErrClosedPipe
		}
		return nil
	})
	if !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if _, err := dir.Stat(plan.Remove[0]); !os.IsNotExist(err) {
		t.Fatal("reported deletion before removing the file")
	}
	_, err = dir.Stat(plan.Remove[1])
	must(t, err)
	out := clearCLI(t, dir, confirm(dir), 0, "--verbose")
	if !strings.Contains(out, "Resume") || strings.Contains(out, plan.Remove[0]) ||
		!strings.Contains(out, fmt.Sprintf("Deleted 1/%d %s", len(plan.Remove)-1, plan.Remove[1])) {
		t.Fatal(out)
	}
}

func TestClearMusic(t *testing.T) {
	for _, shuffle := range []bool{false, true} {
		t.Run(fmt.Sprint(shuffle), func(t *testing.T) {
			source, dir := clearTestDevice(t, shuffle)
			raw, err := load(dir)
			must(t, err)
			var sd []byte
			var db *itunesdb.Database
			var stats string
			put := binary.LittleEndian.PutUint32
			var history []byte
			preserved := []string{musicDir + "/F00/UNLISTED.MP3", itunesDir + "/iTunesPrefs", itunesDir + "/iTunesControl", "iPod_Control/Device/Preferences", "Notes/note"}
			var removed []string
			if shuffle {
				_, sd = readPair(t, dir)
				pair, err := itunesdb.ParseShuffle(raw, sd)
				must(t, err)
				db = pair.Database
				stats = statsPath
				history = make([]byte, 72)
				put(history, 2)
				put(history[8:], 32)
				put(history[40:], 32)
				preserved = append(preserved, itunesDir+"/iTunesPState", "iPod_Control/Speakable/Messages/0000.wav", "iPod_Control/Speakable/System/0000.wav", "iPod_Control/Speakable/Tracks/UNRELATED.wav", "iPod_Control/Speakable/en-US.plist")
				voice := make([]byte, 63)
				put(voice, 3)
				put(voice[4:], 46)
				put(voice[16:], 3)
				put(voice[46:], 17)
				for _, kind := range []string{"SSRT", "SSRT", "SSYS"} {
					entry := make([]byte, 25)
					put(entry, 25)
					copy(entry[4:], kind)
					id := uint64(len(voice))
					binary.LittleEndian.PutUint64(entry[8:], id)
					voice = append(voice, entry...)
					if kind == "SSRT" {
						name := fmt.Sprintf("iPod_Control/Speakable/Tracks/%016X.wav", id)
						must(t, dir.MkdirAll(path.Dir(name), 0700))
						must(t, dir.WriteFile(name, []byte("audio"), 0600))
						removed = append(removed, name)
					}
				}
				must(t, dir.WriteFile(voicePath, voice, 0600))
			} else {
				db, err = itunesdb.Parse(raw)
				must(t, err)
				stats = countsPath
				history = make([]byte, 124)
				copy(history, "mhdp")
				put(history[4:], 96)
				put(history[8:], 28)
				put(history[12:], 1)
				must(t, dir.MkdirAll(path.Dir(artworkPath), 0700))
				must(t, dir.WriteFile(artworkPath, testArtwork(), 0600))
				for id, n := range map[int]int{1028: 20000, 1029: 80000} {
					file := fmt.Sprintf("iPod_Control/Artwork/F%d_1.ithmb", id)
					must(t, dir.WriteFile(file, make([]byte, n), 0600))
					removed = append(removed, file)
				}
				preserved = append(preserved, "iPod_Control/Artwork/unknown.ithmb")
			}
			must(t, dir.WriteFile(stats, history, 0600))
			for _, name := range preserved {
				must(t, dir.MkdirAll(path.Dir(name), 0700))
				must(t, dir.WriteFile(name, []byte("keep"), 0600))
			}
			for _, track := range db.Tracks {
				removed = append(removed, trackPath(track))
			}
			removed = append(removed, cachePath, stats)
			compact := clearCLI(t, dir, "", 0, "--dry-run")
			if !strings.Contains(compact, "Remove 2 tracks") || !strings.Contains(compact, "files to delete") || strings.Contains(compact, "Delete ") {
				t.Fatal(compact)
			}
			before, err := fs.ReadDir(dir.FS(), syncpodDir)
			must(t, err)
			preview := clearCLI(t, dir, "", 0, "-n", "--verbose")
			if !strings.Contains(preview, "Dry run") || !strings.Contains(preview, "Remove 2 tracks") ||
				strings.Contains(preview, "UNLISTED") || strings.Contains(preview, "Deleted ") {
				t.Fatal(preview)
			}
			for _, answer := range []string{"", "wrong\n", strings.TrimSpace(confirm(dir))} {
				clearCLI(t, dir, answer, 1)
			}
			after, err := fs.ReadDir(dir.FS(), syncpodDir)
			must(t, err)
			if len(before) != len(after) {
				t.Fatal("preview or rejected confirmation created backups")
			}
			must(t, verifyFile(dir, databasePath, raw))
			if shuffle {
				checkPair(t, dir, raw, sd)
			}
			for _, name := range removed {
				if !strings.Contains(preview, name) {
					t.Fatalf("missing %s from preview %s", name, preview)
				}
				_, err := dir.Lstat(name)
				must(t, err)
			}
			clearCLI(t, dir, confirm(dir), 0)
			for _, name := range append(removed, clearPending) {
				if _, err := dir.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("left %s: %v", name, err)
				}
			}
			for _, name := range preserved {
				must(t, verifyFile(dir, name, []byte("keep")))
			}
			bak, play := backupPaths(raw, sd)
			must(t, verifyFile(dir, bak, raw))
			if shuffle {
				must(t, verifyFile(dir, play, sd))
				_, empty := readPair(t, dir)
				if len(empty) != 200 {
					t.Fatal("non-empty playback")
				}
				voice, err := readRegular(dir, voicePath)
				must(t, err)
				if len(voice) != 88 || string(voice[67:71]) != "SSYS" || binary.LittleEndian.Uint32(voice[16:]) != 1 {
					t.Fatal("lost system voice")
				}
			} else {
				data, err := readRegular(dir, artworkPath)
				must(t, err)
				art, err := itunesdb.ClearArtwork(data)
				must(t, err)
				if !bytes.Equal(data, art.Empty) || len(art.Thumbnails) != 0 {
					t.Fatal("artwork not empty")
				}
			}
			if out := clearCLI(t, dir, "", 0); !strings.Contains(out, "already empty") {
				t.Fatal(out)
			}
			mustSync(t, source, dir, io.Discard, io.Discard)
			if shuffle {
				readPair(t, dir)
			} else if len(loadLibrary(t, source, dir).tracks) != 2 {
				t.Fatal("failed to refill")
			}
		})
	}
}

func testArtwork() []byte {
	put := binary.LittleEndian.PutUint32
	record := func(tag string, n int) []byte {
		b := make([]byte, n)
		copy(b, tag)
		put(b[4:], uint32(n))
		put(b[8:], uint32(n))
		return b
	}
	root := record("mhfd", 132)
	put(root[16:], 6)
	put(root[20:], 3)
	image := record("mhii", 152)
	put(image[12:], 2)
	var formats []byte
	for _, id := range []int{1028, 1029} {
		size := 20000
		if id == 1029 {
			size = 80000
		}
		f := record("mhif", 124)
		put(f[16:], uint32(id))
		put(f[20:], uint32(size))
		formats = append(formats, f...)
		prop := record("mhod", 24)
		put(prop[12:], 2)
		thumb := record("mhni", 76)
		put(thumb[16:], uint32(id))
		put(thumb[24:], uint32(size))
		prop = append(prop, thumb...)
		put(prop[8:], uint32(len(prop)))
		image = append(image, prop...)
	}
	put(image[8:], uint32(len(image)))
	for i, tag := range []string{"mhli", "mhla", "mhlf"} {
		set := record("mhsd", 96)
		put(set[12:], uint32(i+1))
		list := record(tag, 92)
		put(list[8:], []uint32{1, 0, 2}[i])
		set = append(set, list...)
		set = append(set, [][]byte{image, nil, formats}[i]...)
		put(set[8:], uint32(len(set)))
		root = append(root, set...)
	}
	put(root[8:], uint32(len(root)))
	return root
}

func TestClearInterrupted(t *testing.T) {
	source, dir := clearTestDevice(t, true)
	raw, sd := readPair(t, dir)
	lib, err := OpenShuffle(nil, dir)
	must(t, err)
	c := newCleanup(lib.(*itunesLibrary))
	must(t, c.prepare(t.Context()))
	must(t, c.save())
	must(t, c.change.publish(t.Context(), c.journal.Backup, nil))
	must(t, dir.Remove(c.summary.Remove[0]))
	if runSync(t, source, dir, io.Discard, io.Discard) == 0 {
		t.Fatal("sync ran during cleanup")
	}
	if out := clearCLI(t, dir, "", 0, "-n"); !strings.Contains(out, "Resume") {
		t.Fatal(out)
	}
	clearCLI(t, dir, confirm(dir), 0)
	for name := range c.files {
		if _, err := dir.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(name)
		}
	}
	bak, play := backupPaths(raw, sd)
	must(t, verifyFile(dir, bak, raw))
	must(t, verifyFile(dir, play, sd))
}

func TestResumeClearWithMissingTrack(t *testing.T) {
	_, dir := clearTestDevice(t, true)
	lib, err := OpenShuffle(nil, dir)
	must(t, err)
	must(t, dir.Remove(lib.Tracks()[0].Path))
	c := newCleanup(lib.(*itunesLibrary))
	must(t, c.prepare(t.Context()))
	must(t, c.save())
	must(t, c.change.publish(t.Context(), c.journal.Backup, nil))
	clearCLI(t, dir, confirm(dir), 0)
	for _, track := range lib.Tracks() {
		if _, err := dir.Lstat(track.Path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("unexpected track after cleanup: %s: %v", track.Path, err)
		}
	}
}

func TestClearRefusesChanges(t *testing.T) {
	source, dir := clearTestDevice(t, false)
	l := loadLibrary(t, source, dir)
	plan, err := l.PrepareClear(t.Context())
	must(t, err)
	name := l.tracks[0].Path
	must(t, dir.WriteFile(name, []byte("different"), 0600))
	if _, err := plan.Apply(context.Background(), ignoreProgress); err == nil {
		t.Fatal("removed changed file")
	}
	must(t, verifyFile(dir, databasePath, l.original))
	must(t, verifyFile(dir, name, []byte("different")))
	clearCLI(t, dir, "", 1, "-n")
	if _, err := dir.Lstat(clearPending); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("started cleanup")
	}
}

func TestClearInvalidFiles(t *testing.T) {
	for _, name := range []string{artworkPath, voicePath, countsPath, statsPath, clearPending} {
		t.Run(path.Base(name), func(t *testing.T) {
			_, dir := clearTestDevice(t, name == voicePath || name == statsPath)
			original, err := load(dir)
			must(t, err)
			must(t, dir.MkdirAll(path.Dir(name), 0700))
			must(t, dir.WriteFile(name, []byte("invalid"), 0600))
			clearCLI(t, dir, confirm(dir), 1)
			must(t, verifyFile(dir, databasePath, original))
			must(t, verifyFile(dir, name, []byte("invalid")))
		})
	}
}

func TestClearRejectsSymlink(t *testing.T) {
	source, dir := clearTestDevice(t, false)
	lib := loadLibrary(t, source, dir)
	parent := path.Dir(lib.tracks[0].Path)
	must(t, dir.Rename(parent, "iPod_Control/Device"))
	if err := dir.Symlink("../Device", parent); err != nil {
		t.Skip(err)
	}
	clearCLI(t, dir, confirm(dir), 1)
	must(t, verifyFile(dir, databasePath, lib.original))
	for _, track := range lib.tracks {
		_, err := dir.Stat("iPod_Control/Device/" + path.Base(track.Path))
		must(t, err)
	}
}

func TestClearShuffleRecovery(t *testing.T) {
	_, dir := clearTestDevice(t, true)
	lib, err := OpenShuffle(nil, dir)
	must(t, err)
	c := newCleanup(lib.(*itunesLibrary))
	must(t, c.prepare(t.Context()))
	must(t, c.save())
	u := c.change
	name := playbackTempBase(u.playback, u.updated, u.newPlayback) + "." + strings.Repeat("A", 26) + ".tmp"
	must(t, dir.WriteFile(name, u.newPlayback, 0600))
	must(t, dir.WriteFile(databasePath, u.updated, 0600))
	clearCLI(t, dir, "", 0, "-n")
	must(t, verifyFile(dir, playbackPath, u.playback))
	must(t, verifyFile(dir, name, u.newPlayback))
	clearCLI(t, dir, confirm(dir), 0)
	checkPair(t, dir, u.updated, u.newPlayback)
	assertNoStaging(t, dir)
}
