package repository

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"reflect"
	"strings"
	"testing"

	"syncpod/internal/controller"
	"syncpod/internal/service"
)

type renameRepo struct {
	service.Repository
	volume service.Volume
}

func (r renameRepo) Volume(context.Context) (service.Volume, error) { return r.volume, nil }

func renameCLI(t *testing.T, dir *os.Root, vol service.Volume, code int, flags ...string) string {
	t.Helper()
	b := Backends{ITunesDB: OpenITunesDB, Shuffle: OpenShuffle}
	app := controller.New(service.New(func(source, mount string, check func() error) (service.Repository, error) {
		repo, err := b.openTest(source, mount, check)
		if err != nil {
			return nil, err
		}
		return renameRepo{repo, vol}, nil
	}), nil, "test")
	var out bytes.Buffer
	if got := app.Run(t.Context(), append(flags, dir.Name()), nil, &out, &out); got != code {
		t.Fatalf("exit %d, want %d: %s", got, code, out.String())
	}
	return out.String()
}

func TestRenameDevice(t *testing.T) {
	for _, kind := range []string{"video", "shuffle"} {
		t.Run(kind, func(t *testing.T) {
			_, dir := clearTestDevice(t, kind == "shuffle")
			db, err := load(dir)
			must(t, err)
			cache := loadCache(dir, db)
			if len(cache.files) != 2 {
				t.Fatal("expected two cached tracks before rename")
			}
			var sd []byte
			var sdInfo fs.FileInfo
			if kind == "shuffle" {
				_, sd = readPair(t, dir)
				sdInfo, err = dir.Stat(playbackPath)
				must(t, err)
			}
			backup, pair := backupPaths(db, sd)
			var writes int
			v := service.Volume{Label: "OLD", Unmounts: true, SetLabel: func(ctx context.Context, label string) error {
				writes++
				if label != "MIDNIGHT RU" {
					t.Fatalf("label %q", label)
				}
				return errors.New("busy")
			}}
			const name = "Midnight Runner"
			out := renameCLI(t, dir, v, 0, "settings", "-n", "name="+name)
			if !strings.Contains(strings.Join(strings.Fields(out), " "), `volume label "OLD" "MIDNIGHT RU"`) || !strings.Contains(out, "Dry run") || !strings.Contains(out, "unmount") || writes != 0 {
				t.Fatal(out)
			}
			must(t, verifyFile(dir, databasePath, db))
			if !reflect.DeepEqual(loadCache(dir, db).files, cache.files) {
				t.Fatal("preview changed the track cache")
			}
			if _, err := dir.Stat(backup); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("preview created backup: %v", err)
			}
			out = renameCLI(t, dir, v, 1, "settings", "--verbose", "name="+name)
			if !strings.Contains(out, "busy") || !strings.Contains(out, "Remount this iPod and retry 'syncpod settings name=NAME'") || !strings.Contains(out, backup) || writes != 1 {
				t.Fatal(out)
			}
			must(t, verifyFile(dir, backup, db))
			renamed, err := load(dir)
			must(t, err)
			if !reflect.DeepEqual(loadCache(dir, renamed).files, cache.files) {
				t.Fatal("rename lost cached tracks before the volume label retry")
			}
			if sd != nil {
				must(t, verifyFile(dir, pair, sd))
				readPair(t, dir)
				must(t, verifyFile(dir, playbackPath, sd))
				after, err := dir.Stat(playbackPath)
				must(t, err)
				if !os.SameFile(sdInfo, after) {
					t.Fatal("replaced playback database")
				}
			}
			after, err := dir.Stat(databasePath)
			must(t, err)
			v.SetLabel = func(context.Context, string) error { writes++; return nil }
			out = renameCLI(t, dir, v, 0, "settings", "name="+name)
			if !strings.Contains(out, "Updated 1 setting.") || writes != 2 {
				t.Fatal(out)
			}
			v.Label = "MIDNIGHT RU"
			out = renameCLI(t, dir, v, 0, "settings", "name="+name)
			if !strings.Contains(out, "already match") || writes != 2 {
				t.Fatal(out)
			}
			again, err := dir.Stat(databasePath)
			must(t, err)
			if !os.SameFile(after, again) {
				t.Fatal("retry replaced database")
			}
			assertNoStaging(t, dir)
		})
	}
}

func TestRenameInterruptedClear(t *testing.T) {
	dir := newDevice(t)
	must(t, dir.MkdirAll(syncpodDir, 0700))
	must(t, dir.WriteFile(clearPending, nil, 0600))
	out := renameCLI(t, dir, service.Volume{}, 1, "settings", "name=Blue")
	if !strings.Contains(out, "'syncpod clear' on this iPod first") {
		t.Fatal(out)
	}
}

func TestRenameNameOnly(t *testing.T) {
	dir := newDevice(t)
	original, err := load(dir)
	must(t, err)
	v := service.Volume{Label: "IPOD BLUE", Unmounts: true}
	out := renameCLI(t, dir, v, 0, "settings", "name=iPod Blue")
	if strings.Contains(out, "unmount") || !strings.Contains(out, "Updated 1 setting.") {
		t.Fatal(out)
	}
	backup, _ := backupPaths(original, nil)
	must(t, verifyFile(dir, backup, original))
	name, err := loadLibrary(t, nil, dir).DeviceName()
	must(t, err)
	if name != "iPod Blue" {
		t.Fatal(name)
	}
	if _, err := dir.Stat(cachePath); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected cache after rename: %v", err)
	}
}

func TestRenameLeavesInvalidCacheAlone(t *testing.T) {
	_, dir := clearTestDevice(t, false)
	data, err := dir.ReadFile(cachePath)
	must(t, err)
	data[len(cacheHeader)] ^= 1
	must(t, dir.WriteFile(cachePath, data, 0600))
	renameCLI(t, dir, service.Volume{Label: "BLUE"}, 0, "settings", "name=Blue")
	must(t, verifyFile(dir, cachePath, data))
}
