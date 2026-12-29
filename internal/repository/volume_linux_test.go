package repository

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReleaseChangedMount(t *testing.T) {
	path := filepath.Join(t.TempDir(), "iPod")
	must(t, os.Mkdir(path, 0700))
	dir, err := os.OpenRoot(path)
	must(t, err)
	defer dir.Close()
	r := repository{dir: dir}
	must(t, os.Rename(path, path+".old"))
	must(t, os.Mkdir(path, 0700))
	if err := r.releaseDevice(t.Context()); err == nil || !strings.Contains(err.Error(), "mount changed") {
		t.Fatalf("replaced mount: %v", err)
	}
}

func TestLinuxEject(t *testing.T) {
	for _, scenario := range []string{"ok", "missing", "busy", "swapped", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			dir := newDevice(t)
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			t.Setenv("NO_COLOR", "1")
			t.Setenv("SCENARIO", scenario)
			t.Setenv("MOUNT", dir.Name())
			const findmnt = `#!/bin/sh
[ "$4" = --mountpoint ] && [ "$5" = "$MOUNT" ] || exit 1
echo /dev/sdb2
`
			const busctl = `#!/bin/sh
block=/org/freedesktop/UDisks2/block_devices/sdb2
drive=/org/freedesktop/UDisks2/drives/iPod
case "$2 $4 $5 $6" in
"get-property $block org.freedesktop.UDisks2.Block Drive")
	[ "$SCENARIO" != missing ] || drive=/
	if [ "$SCENARIO" = swapped ] && [ -f "$PATH/unmounted" ]; then drive=${drive}_other; fi
	echo "o \"$drive\"" ;;
"call $block org.freedesktop.UDisks2.Filesystem Unmount")
	[ "$SCENARIO" != busy ] || { echo busy >&2; exit 2; }
	: > "$PATH/unmounted" ;;
"call $drive org.freedesktop.UDisks2.Drive Eject")
	[ -f "$PATH/unmounted" ] && [ "$7" = 'a{sv}' ] && [ "$8" = 0 ] || exit 3
	: > "$PATH/ejected"
	[ "$SCENARIO" != failed ] || { echo failed >&2; exit 4; } ;;
*) exit 5 ;;
esac
`
			must(t, os.WriteFile(filepath.Join(bin, "findmnt"), []byte(findmnt), 0700))
			must(t, os.WriteFile(filepath.Join(bin, "busctl"), []byte(busctl), 0700))
			var out, stderr bytes.Buffer
			code := testCLI().Run(t.Context(), []string{"eject", dir.Name()}, nil, &out, &stderr)
			want := map[string]string{
				"missing": "missing iPod drive",
				"busy":    "busy",
				"swapped": "drive changed",
				"failed":  "iPod unmounted but ejection failed",
			}[scenario]
			if scenario == "ok" {
				if code != 0 || out.String() != "iPod ejected.\n" || stderr.Len() != 0 {
					t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
				}
			} else if code != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), want) {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, &out, &stderr)
			}
			for file, expected := range map[string]bool{
				"unmounted": scenario != "busy" && scenario != "missing",
				"ejected":   scenario == "ok" || scenario == "failed",
			} {
				_, err := os.Stat(filepath.Join(bin, file))
				if expected != (err == nil) {
					t.Fatalf("%s: %v", file, err)
				}
			}
		})
	}
}

func TestLinuxVolume(t *testing.T) {
	for _, scenario := range []string{"ok", "busy", "swapped", "stale"} {
		t.Run(scenario, func(t *testing.T) {
			bin := t.TempDir()
			t.Setenv("PATH", bin)
			t.Setenv("SCENARIO", scenario)
			must(t, os.WriteFile(filepath.Join(bin, "findmnt"), []byte("#!/bin/sh\necho /dev/sdb2\n"), 0700))
			const busctl = `#!/bin/sh
[ "$4" = /org/freedesktop/UDisks2/block_devices/sdb2 ] || exit 2
case "$6" in
IdType) echo 's "vfat"' ;;
IdUUID)
	if [ "$SCENARIO" = swapped ] && [ -f "$PATH/unmounted" ]; then
		echo 's "other"'
	else
		echo 's "original"'
	fi ;;
IdLabel)
	if [ -f "$PATH/label" ] && [ "$SCENARIO" != stale ]; then
		echo 's "IPOD BLUE"'
	else
		echo 's "IPOD RED"'
	fi ;;
Unmount)
	[ "$SCENARIO" != busy ] || exit 3
	[ "$7" = 'a{sv}' ] && [ "$8" = 0 ] || exit 4
	: > "$PATH/unmounted" ;;
SetLabel)
	[ -f "$PATH/unmounted" ] && [ "$7" = 'sa{sv}' ] && [ "$8" = 'IPOD BLUE' ] && [ "$9" = 0 ] || exit 5
	echo "$8" > "$PATH/label" ;;
*) exit 6 ;;
esac
`
			must(t, os.WriteFile(filepath.Join(bin, "busctl"), []byte(busctl), 0700))
			dir := newDevice(t)
			r := repository{dir: dir}
			v, err := r.Volume(t.Context())
			must(t, err)
			if v.Label != "IPOD RED" || !v.Unmounts {
				t.Fatal("unexpected volume preview")
			}
			err = v.SetLabel(t.Context(), "IPOD BLUE")
			want := map[string]string{"busy": "unmount iPod", "swapped": "volume changed", "stale": "read back volume label"}[scenario]
			if scenario == "ok" {
				must(t, err)
			} else if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("expected %q, got %v", want, err)
			}
			_, err = os.Stat(filepath.Join(bin, "label"))
			if scenario == "busy" || scenario == "swapped" {
				if !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("unexpected label write")
				}
			} else {
				must(t, err)
			}
		})
	}
}
