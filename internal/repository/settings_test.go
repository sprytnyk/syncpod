package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"syncpod/internal/service"
)

func preferencePlist(data []byte) []byte {
	return []byte("<plist><dict><key>MusicTrackIDs</key><array/>" +
		"<key>iPodPrefs</key><data>\n\t" + base64.StdEncoding.EncodeToString(data) + "\n</data></dict></plist>")
}

func settingsCLI(t *testing.T, dir *os.Root, args ...string) (string, string) {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	var out, stderr bytes.Buffer
	if code := testCLI().Run(t.Context(), append(args, dir.Name()), nil, &out, &stderr); code != 0 {
		t.Fatalf("settings exited with %d: %s", code, &stderr)
	}
	return strings.Join(strings.Fields(out.String()), " "), stderr.String()
}

func TestSettingsReadOnly(t *testing.T) {
	dir := emptyMacShuffle(t)
	db, sd := readPair(t, dir)
	prefs := make([]byte, 1232)
	copy(prefs, "frpd")
	prefs[8], prefs[11], prefs[31], prefs[90] = 1, 1, 1, 1
	plist := preferencePlist(prefs)
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", prefs, 0600))
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", plist, 0600))
	out, warnings := settingsCLI(t, dir, "settings", "--verbose")
	if warnings != "" {
		t.Fatal(warnings)
	}
	for _, want := range []string{
		"Device Mountpoint", "Settings name iPod voiceover on", "music-sync manual",
		"podcast-sync automatic", "disk-use on", "open-itunes off", "checked-only off",
		"Tracks 0", "Playlists 0", "Database iTunesDB v117", "iTunesSD 132 bytes",
		"Preferences iTunesPrefs, iTunesPrefs.plist",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
	checkPair(t, dir, db, sd)
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", prefs))
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs.plist", plist))
	if _, err := dir.Lstat(syncpodDir); !os.IsNotExist(err) {
		t.Fatalf("unexpected syncpod directory: %v", err)
	}
}

func TestSettingsWithoutPreferences(t *testing.T) {
	dir := newDevice(t)
	out, warnings := settingsCLI(t, dir, "settings")
	if !strings.Contains(warnings, "iTunesPrefs") || !strings.Contains(out, "music-sync unknown") ||
		strings.Contains(out, "Tracks") || strings.Contains(out, "voiceover") {
		t.Fatalf("output %q, warnings %q", out, warnings)
	}
}

func TestShuffleVoiceOverPreferences(t *testing.T) {
	for _, tc := range []struct {
		name          string
		binary, plist bool
	}{
		{"both", true, true},
		{"binary", true, false},
		{"plist", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := emptyMacShuffle(t)
			db, sd := readPair(t, dir)
			prefs := bytes.Repeat([]byte{0xa5}, 1232)
			copy(prefs, "frpd")
			prefs[249] = 1
			if tc.binary {
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", prefs, 0600))
			}
			if tc.plist {
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", preferencePlist(prefs), 0600))
			}
			check := func(value byte) {
				t.Helper()
				sd[29], prefs[249] = value, value
				checkPair(t, dir, db, sd)
				if tc.binary {
					must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", prefs))
				}
				if tc.plist {
					must(t, verifyFile(dir, itunesDir+"/iTunesPrefs.plist", preferencePlist(prefs)))
				}
			}
			settingsCLI(t, dir, "settings", "-n", "voiceover=off")
			check(1)
			settingsCLI(t, dir, "settings", "voiceover=off")
			check(0)
			settingsCLI(t, dir, "settings", "voiceover=on")
			check(1)
			assertNoStaging(t, dir)
		})
	}
}

func TestShuffleVoiceOverPreferenceMismatch(t *testing.T) {
	dir := emptyMacShuffle(t)
	db, sd := readPair(t, dir)
	data := make([]byte, 1232)
	copy(data, "frpd")
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", data, 0600))
	out, _ := settingsCLI(t, dir, "settings")
	if !strings.Contains(out, "voiceover on music-sync") || !strings.Contains(out, "To keep it on") {
		t.Fatal(out)
	}
	out, _ = settingsCLI(t, dir, "settings", "-n", "voiceover=on")
	if !strings.Contains(out, "VoiceOver is already on.") || !strings.Contains(out, "No missing announcements.") {
		t.Fatal(out)
	}
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
	out, _ = settingsCLI(t, dir, "settings", "voiceover=on")
	if !strings.Contains(out, "Updated 1 setting.") {
		t.Fatal(out)
	}
	data[249] = 1
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
	checkPair(t, dir, db, sd)
	out, _ = settingsCLI(t, dir, "settings", "voiceover=on")
	if !strings.Contains(out, "already match") {
		t.Fatal(out)
	}
	sd[29] = 0
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	out, _ = settingsCLI(t, dir, "settings")
	if !strings.Contains(out, "voiceover off music-sync") || !strings.Contains(out, "To keep it off") {
		t.Fatal(out)
	}
	out, _ = settingsCLI(t, dir, "settings", "voiceover=off")
	if !strings.Contains(out, "VoiceOver is already off.") || !strings.Contains(out, "Updated 1 setting.") {
		t.Fatal(out)
	}
	data[249] = 0
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
	checkPair(t, dir, db, sd)
}

func TestShuffleVoiceOverInvalidPreferences(t *testing.T) {
	dir := emptyMacShuffle(t)
	db, sd := readPair(t, dir)
	data := make([]byte, 1232)
	copy(data, "frpd")
	data[249] = 2
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", data, 0600))
	var out bytes.Buffer
	code := testCLI().Run(t.Context(), []string{"settings", "voiceover=off", dir.Name()}, nil, &out, &out)
	if code != 1 || !strings.Contains(out.String(), "unknown current value") {
		t.Fatalf("exit %d: %s", code, &out)
	}
	checkPair(t, dir, db, sd)
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
}

func TestUpdateSettings(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		shuffle, binary, plist bool
	}{
		{"video", false, true, true},
		{"shuffle", true, true, true},
		{"binary", false, true, false},
		{"plist", true, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var dir *os.Root
			var db, sd []byte
			if tc.shuffle {
				dir = emptyMacShuffle(t)
				db, sd = readPair(t, dir)
			} else {
				dir = newDevice(t)
				var err error
				db, err = load(dir)
				must(t, err)
			}
			original := bytes.Repeat([]byte{0xa5}, 1232)
			copy(original, "frpd")
			original[9], original[10], original[31], original[34], original[90] = 1, 1, 0, 0, 1
			updated := bytes.Clone(original)
			updated[9], updated[10], updated[31], updated[34], updated[90] = 0, 0, 1, 1, 0
			plist := func(data []byte) []byte {
				other := base64.StdEncoding.EncodeToString(original)
				value := base64.StdEncoding.EncodeToString(data)
				return []byte("<?xml version=\"1.0\"?>\n<plist version=\"1.0\"><dict>\n" +
					"<key>Other</key><data>" + other + "</data>\n<key>iPodPrefs</key>" +
					"<data>\r\n\t" + value[:29] + " \n " + value[29:] + "\n</data>" +
					"<key>MusicTrackIDs</key><array><integer>23</integer></array></dict></plist>\n")
			}
			var raw, xml []byte
			if tc.binary {
				raw = original
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", raw, 0600))
			}
			if tc.plist {
				xml = plist(original)
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", xml, 0600))
			}
			check := func(data []byte) {
				t.Helper()
				for file, expected := range map[string][]byte{"iTunesPrefs": data, "iTunesPrefs.plist": plist(data)} {
					path := itunesDir + "/" + file
					if file == "iTunesPrefs" && !tc.binary || file == "iTunesPrefs.plist" && !tc.plist {
						if _, err := dir.Stat(path); !os.IsNotExist(err) {
							t.Fatalf("unexpected %s: %v", path, err)
						}
						continue
					}
					must(t, verifyFile(dir, path, expected))
				}
				must(t, verifyFile(dir, databasePath, db))
				if tc.shuffle {
					must(t, verifyFile(dir, playbackPath, sd))
				}
			}
			args := []string{"disk-use=on", "music-sync=manual", "checked-only=on", "open-itunes=off", "podcast-sync=manual"}
			out, _ := settingsCLI(t, dir, append([]string{"settings", "-n"}, args...)...)
			if !strings.Contains(out, "Dry run") || !strings.Contains(out, "music-sync automatic manual") ||
				!strings.Contains(out, "disk-use off on") || strings.Contains(out, "Updated") {
				t.Fatal(out)
			}
			check(original)
			if _, err := dir.Stat(syncpodDir); !os.IsNotExist(err) {
				t.Fatalf("dry run created a backup: %v", err)
			}
			out, _ = settingsCLI(t, dir, append([]string{"settings", "--verbose"}, args...)...)
			if !strings.Contains(out, "Updated 5 settings.") || !strings.Contains(out, "Backup") {
				t.Fatal(out)
			}
			check(updated)
			suffix := backupSuffix(raw, xml)
			for name, data := range map[string][]byte{"iTunesPrefs": raw, "iTunesPrefs.plist": xml} {
				if data != nil {
					must(t, verifyFile(dir, syncpodDir+"/"+name+suffix, data))
				}
			}
			out, _ = settingsCLI(t, dir, "settings", "--verbose", "disk-use=on")
			if !strings.Contains(out, "already match") || strings.Contains(out, "Backup") {
				t.Fatal(out)
			}
			out, _ = settingsCLI(t, dir, "settings")
			if !strings.Contains(out, "music-sync manual") || strings.Contains(out, "voiceover") != tc.shuffle {
				t.Fatal(out)
			}
			check(updated)
			out, _ = settingsCLI(t, dir, "settings", "music-sync=automatic")
			if !strings.Contains(out, "Automatic sync can remove tracks") {
				t.Fatal(out)
			}
			updated[10] = 1
			check(updated)
			assertNoStaging(t, dir)
		})
	}
}

func TestSettingsRejectUnsafeChanges(t *testing.T) {
	dir := newDevice(t)
	data := make([]byte, 236)
	copy(data, "frpd")
	data[9] = 2
	reject := func(want string) {
		t.Helper()
		var out bytes.Buffer
		code := testCLI().Run(t.Context(), []string{"settings", "disk-use=on", "open-itunes=off", dir.Name()}, nil, &out, &out)
		if code != 1 || !strings.Contains(out.String(), want) {
			t.Fatalf("exit %d: %s", code, &out)
		}
		if _, err := dir.Stat(syncpodDir); !os.IsNotExist(err) {
			t.Fatalf("unexpected write: %v", err)
		}
	}
	reject("iTunesPrefs")
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", data, 0600))
	reject("unknown current value")
	lib := loadLibrary(t, nil, dir)
	plan, err := lib.PrepareSettings(t.Context(), service.SettingsChange{Preferences: service.Preferences{DiskUse: service.On}})
	must(t, err)
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", preferencePlist(data), 0600))
	if _, err := plan.SavePreferences(t.Context()); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("accepted new preference file: %v", err)
	}
	other := bytes.Clone(data)
	other[9] = 1
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", preferencePlist(other), 0600))
	reject("disagree")
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs.plist", preferencePlist(other)))
}

func TestSettingsCombined(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	dir := emptyMacShuffle(t)
	db, sd := readPair(t, dir)
	data := make([]byte, 236)
	copy(data, "frpd")
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", data, 0600))
	must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", preferencePlist(data), 0600))
	want := bytes.Clone(data)
	want[31] = 1
	writes := 0
	vol := service.Volume{Label: "OLD", Unmounts: true, SetLabel: func(ctx context.Context, label string) error {
		writes++
		if label != "MIDNIGHT" {
			t.Fatal(label)
		}
		must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", want))
		must(t, verifyFile(dir, itunesDir+"/iTunesPrefs.plist", preferencePlist(want)))
		backend, err := OpenShuffle(nil, dir)
		must(t, err)
		current, err := backend.PrepareSettings(ctx, service.SettingsChange{})
		must(t, err)
		if current.Name != "Midnight" || current.VoiceOver != service.Off {
			t.Fatalf("changed label before saving settings: %+v", current.Settings)
		}
		return nil
	}}
	out := renameCLI(t, dir, vol, 0, "settings", "-n", "voiceover=off", "name=Midnight", "disk-use=on")
	for _, want := range []string{"Dry run", "voiceover on off", "disk-use off on", "volume label", "unmount"} {
		if !strings.Contains(strings.Join(strings.Fields(out), " "), want) {
			t.Fatal(out)
		}
	}
	checkPair(t, dir, db, sd)
	must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
	if _, err := dir.Stat(syncpodDir); !os.IsNotExist(err) || writes != 0 {
		t.Fatalf("dry run wrote files or label: %v, %d", err, writes)
	}
	out = renameCLI(t, dir, vol, 0, "settings", "disk-use=on", "name=Midnight", "voiceover=off")
	if !strings.Contains(out, "Updated 3 settings.") || writes != 1 {
		t.Fatal(out)
	}
	metadata, playback := backupPaths(db, sd)
	must(t, verifyFile(dir, metadata, db))
	must(t, verifyFile(dir, playback, sd))
	assertNoStaging(t, dir)
}

func TestSettingsRecordAfterRename(t *testing.T) {
	dir := playlistShuffle(t)
	installTestPiper(t)
	voiceCLI(t, dir, "", 0, "off")
	labeled := false
	v := service.Volume{Label: "OLD", SetLabel: func(ctx context.Context, label string) error {
		must(t, verifyFile(dir, playlistRecording, testWAV("Morning Run")))
		labeled = true
		return nil
	}}
	out := renameCLI(t, dir, v, 0, "settings", "name=Blue", "voiceover=on")
	if !labeled || !strings.Contains(out, "Updated 2 settings.") {
		t.Fatal(out)
	}
}

func TestSettingsValidateBeforeWriting(t *testing.T) {
	for _, shuffle := range []bool{false, true} {
		var dir *os.Root
		if shuffle {
			dir = emptyMacShuffle(t)
		} else {
			dir = newDevice(t)
		}
		db, err := load(dir)
		must(t, err)
		data := make([]byte, 236)
		copy(data, "frpd")
		if shuffle {
			data[31] = 2
		}
		must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", data, 0600))
		out := renameCLI(t, dir, service.Volume{Label: "RED"}, 1, "settings", "name=Blue", "voiceover=off", "disk-use=on")
		if shuffle && !strings.Contains(out, "unknown current value") || !shuffle && !strings.Contains(out, "requires an iPod shuffle") {
			t.Fatal(out)
		}
		must(t, verifyFile(dir, databasePath, db))
		must(t, verifyFile(dir, itunesDir+"/iTunesPrefs", data))
		if _, err := dir.Stat(syncpodDir); !os.IsNotExist(err) {
			t.Fatal("unexpected write")
		}
	}
}

func TestSettingsSeparateCommands(t *testing.T) {
	dir := emptyMacShuffle(t)
	vol := service.Volume{Label: "IPOD BLUE"}
	renameCLI(t, dir, vol, 0, "settings", "name=iPod Blue")
	db, sd := readPair(t, dir)
	settingsCLI(t, dir, "settings", "-n", "voiceover=off")
	checkPair(t, dir, db, sd)
	settingsCLI(t, dir, "settings", "voiceover=off")
	sd[29] = 0
	checkPair(t, dir, db, sd)
	out, _ := settingsCLI(t, dir, "settings")
	if !strings.Contains(out, "name iPod Blue") || !strings.Contains(out, "voiceover off") {
		t.Fatal(out)
	}
}

func TestReadPreferences(t *testing.T) {
	data := make([]byte, 236)
	copy(data, "frpd")
	data[8], data[9], data[10], data[34], data[90] = 1, 1, 1, 1, 2
	other := bytes.Clone(data)
	other[31] = 1
	for _, tc := range []struct {
		name        string
		file, plist []byte
		failure     string
	}{
		{"binary", data, nil, ""},
		{"plist", nil, preferencePlist(data), ""},
		{"disagree", data, preferencePlist(other), "disagree"},
		{"short", data[:35], nil, "format"},
		{"bad header", make([]byte, 236), nil, "format"},
		{"bad plist", data, []byte("<plist/>"), "missing iPodPrefs"},
		{"duplicate", data, bytes.Replace(preferencePlist(data), []byte("</dict>"), []byte("<key>iPodPrefs</key><data>AAAA</data></dict>"), 1), "invalid iPodPrefs"},
		{"oversize", make([]byte, 1<<20+1), nil, "1 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newDevice(t)
			if tc.file != nil {
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs", tc.file, 0600))
			}
			if tc.plist != nil {
				must(t, dir.WriteFile(itunesDir+"/iTunesPrefs.plist", tc.plist, 0600))
			}
			files, err := readPreferences(dir)
			if tc.failure != "" {
				if err == nil || !strings.Contains(err.Error(), tc.failure) || files.data != nil {
					t.Fatalf("got %v", err)
				}
				return
			}
			must(t, err)
			got := files.preferences()
			want := service.Preferences{
				AutomaticMusic: service.On, AutomaticPodcasts: service.Unknown,
				OpenOnAttach: service.On, DiskUse: service.Off, CheckedOnly: service.On,
			}
			if got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}
