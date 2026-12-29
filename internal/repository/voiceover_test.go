package repository

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

func testWAV(text string) []byte {
	data := make([]byte, 44)
	copy(data, "RIFF")
	copy(data[8:], "WAVEfmt ")
	le := binary.LittleEndian
	le.PutUint32(data[16:], 16)
	le.PutUint16(data[20:], 1)
	le.PutUint16(data[22:], 1)
	le.PutUint32(data[24:], 22050)
	le.PutUint32(data[28:], 44100)
	le.PutUint16(data[32:], 2)
	le.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	for _, b := range []byte(text) {
		data = append(data, b, 0)
	}
	le.PutUint32(data[4:], uint32(len(data)-8))
	le.PutUint32(data[40:], uint32(len(data)-44))
	return data
}

func TestMain(m *testing.M) {
	if strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe") != "piper-tts" {
		os.Exit(m.Run())
	}
	if len(os.Args) < 7 || os.Args[1] != "-m" || os.Args[3] != "-d" ||
		os.Args[5] != "--sentence-silence" || os.Args[6] != "0.2" {
		os.Exit(2)
	}
	if filepath.Base(os.Args[2]) == "en_GB-aru-medium.onnx" {
		if len(os.Args) != 9 || os.Args[7] != "--speaker" || os.Args[8] != "5" {
			os.Exit(5)
		}
	} else if len(os.Args) != 7 {
		os.Exit(6)
	}
	mode, err := os.ReadFile(os.Args[2])
	if err != nil || string(mode) == "fail" {
		os.Exit(3)
	}
	scanner := bufio.NewScanner(os.Stdin)
	for stamp := 9; scanner.Scan(); stamp++ {
		if string(mode) == "short" && stamp > 9 {
			break
		}
		wav := testWAV(scanner.Text())
		if string(mode) == "invalid" {
			wav[24] = 0
		}
		if err := os.WriteFile(filepath.Join(os.Args[4], fmt.Sprintf("%d.wav", stamp)), wav, 0600); err != nil {
			os.Exit(4)
		}
	}
	os.Exit(0)
}

func installTestPiper(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	data := filepath.Join(home, ".local", "share")
	switch runtime.GOOS {
	case "linux":
		t.Setenv("XDG_DATA_HOME", "")
	case "darwin":
		data = filepath.Join(home, "Library", "Application Support")
	case "windows":
		data = filepath.Join(home, "AppData", "Local")
		t.Setenv("LOCALAPPDATA", data)
	}
	t.Setenv("SYNCPOD_PIPER_MODEL", "")
	t.Setenv("PATH", home)
	exe, err := os.Executable()
	must(t, err)
	name := "piper-tts"
	if strings.HasSuffix(exe, ".exe") {
		name += ".exe"
	}
	must(t, os.Link(exe, filepath.Join(home, name)))
	model := filepath.Join(data, "syncpod", "en_GB-aru-medium.onnx")
	must(t, os.MkdirAll(filepath.Dir(model), 0700))
	must(t, os.WriteFile(model, nil, 0600))
	must(t, os.WriteFile(model+".json", nil, 0600))
	return model
}

func TestShuffleVoiceOver(t *testing.T) {
	source, dir := testMusic(t), newShuffle(t)
	model := installTestPiper(t)
	must(t, dir.Mkdir(speakableDir, 0700))
	must(t, dir.WriteFile(voicePath, []byte("original"), 0600))
	mustSync(t, source, dir, io.Discard, io.Discard, "-n")
	if _, err := dir.Stat(voiceTracks); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("preview changed Tracks: %v", err)
	}
	var out, warnings bytes.Buffer
	mustSync(t, source, dir, &out, &warnings, "--verify")
	if !strings.Contains(out.String(), "VoiceOver") || warnings.Len() > 0 {
		t.Fatalf("output %q warnings %q", out.String(), warnings.String())
	}
	db, sd := readPair(t, dir)
	if sd[29] != 1 {
		t.Fatal("sync disabled track announcements")
	}
	var names []string
	for i, text := range []string{"Artist. Пісня.", "Band. Two."} {
		offset := binary.LittleEndian.Uint32(sd[84+i*4:])
		id := binary.LittleEndian.Uint64(sd[offset+328:])
		name := fmt.Sprintf("%s/%016X.wav", voiceTracks, id)
		must(t, verifyFile(dir, name, testWAV(text)))
		names = append(names, name)
	}
	must(t, dir.WriteFile(names[0], []byte("Apple"), 0600))
	must(t, dir.Remove(names[1]))
	mustSync(t, source, dir, io.Discard, &warnings)
	must(t, verifyFile(dir, names[0], []byte("Apple")))
	must(t, verifyFile(dir, names[1], testWAV("Band. Two.")))
	must(t, os.WriteFile(model, []byte("fail"), 0600))
	mustSync(t, source, dir, io.Discard, &warnings)
	if warnings.Len() > 0 {
		t.Fatal(warnings.String())
	}
	checkPair(t, dir, db, sd)
	must(t, verifyFile(dir, voicePath, []byte("original")))
	assertNoStaging(t, dir)
}

func TestShuffleVoiceOverDisabled(t *testing.T) {
	for _, setting := range []byte{0, 2} {
		t.Run(fmt.Sprint(setting), func(t *testing.T) {
			source, dir := testMusic(t), newShuffle(t)
			installTestPiper(t)
			_, sd := readPair(t, dir)
			sd[28], sd[29] = 1, setting
			must(t, dir.WriteFile(playbackPath, sd, 0600))
			must(t, dir.MkdirAll(voiceTracks, 0700))
			must(t, dir.WriteFile(voicePath, []byte("original"), 0600))
			var out, warnings bytes.Buffer
			mustSync(t, source, dir, &out, &warnings)
			_, sd = readPair(t, dir)
			if sd[29] != setting || !strings.Contains(out.String(), "Added 2") {
				t.Fatalf("setting %d, output %q", sd[29], out.String())
			}
			t.Setenv("SYNCPOD_PIPER_MODEL", filepath.Join(t.TempDir(), "absent.onnx"))
			mustSync(t, source, dir, &out, &warnings)
			if strings.Contains(out.String(), "VoiceOver") || warnings.Len() != 0 {
				t.Fatalf("output %q warnings %q", out.String(), warnings.String())
			}
			files, err := fs.ReadDir(dir.FS(), voiceTracks)
			must(t, err)
			if len(files) != 0 {
				t.Fatalf("unexpected announcements %v", files)
			}
			must(t, verifyFile(dir, voicePath, []byte("original")))
		})
	}
}

func TestVoiceOverSettingChangedDuringSync(t *testing.T) {
	source, dir := clearTestDevice(t, true)
	installTestPiper(t)
	backend, err := OpenShuffle(source, dir)
	must(t, err)
	_, sd := readPair(t, dir)
	sd[29] = 0
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	plan, err := backend.PrepareVoiceOver(t.Context(), "")
	must(t, err)
	if len(plan.Paths) != 0 || plan.Generate != nil {
		t.Fatal("planned announcements after VoiceOver was disabled")
	}
	sd[29] = 1
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	mustSync(t, source, dir, io.Discard, io.Discard)
	files, err := fs.ReadDir(dir.FS(), voiceTracks)
	must(t, err)
	if len(files) != 2 {
		t.Fatalf("expected two announcements after re-enabling VoiceOver, got %d", len(files))
	}
}

func TestOptionalVoiceOver(t *testing.T) {
	for _, mode := range []string{"absent", "missing model", "fail", "short", "invalid", "video"} {
		t.Run(mode, func(t *testing.T) {
			source := testMusic(t)
			dir := newShuffle(t)
			if mode == "video" {
				dir = newDevice(t)
			}
			if mode != "absent" {
				model := installTestPiper(t)
				must(t, os.WriteFile(model, []byte(mode), 0600))
				if mode == "missing model" {
					must(t, os.Remove(model))
				}
			}
			var out, warnings bytes.Buffer
			mustSync(t, source, dir, &out, &warnings)
			wantWarning := mode == "fail" || mode == "short" || mode == "invalid"
			if !strings.Contains(out.String(), "Added 2") || strings.Contains(warnings.String(), "VoiceOver") != wantWarning {
				t.Fatalf("output %q warnings %q", out.String(), warnings.String())
			}
			if _, err := dir.Lstat(voiceTracks); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("unexpected announcement directory: %v", err)
			}
			if mode != "video" {
				readPair(t, dir)
			}
			assertNoStaging(t, dir)
		})
	}
}

func TestVoiceOverDestinations(t *testing.T) {
	dir := newShuffle(t)
	texts := map[string]string{"00000000000000AB.wav": "Song."}
	name := voiceTracks + "/00000000000000ab.WAV"
	must(t, dir.MkdirAll(voiceTracks, 0700))
	must(t, dir.WriteFile(name, []byte("original"), 0600))
	missing, err := selectAnnouncements(t.Context(), dir, voiceTracks, texts, false)
	must(t, err)
	if len(missing) != 0 {
		t.Fatal("missed existing recording with different filename case")
	}
	if err := writeAnnouncement(dir, announcement{path: name}, testWAV("new")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("unexpected collision result: %v", err)
	}
	must(t, verifyFile(dir, name, []byte("original")))
	planned, err := selectAnnouncements(t.Context(), dir, voiceTracks, texts, true)
	must(t, err)
	must(t, dir.WriteFile(name, []byte("changed"), 0600))
	if err := writeAnnouncement(dir, planned[0], testWAV("new")); err == nil {
		t.Fatal("replaced a changed recording")
	}
	must(t, verifyFile(dir, name, []byte("changed")))
	assertNoStaging(t, dir)
	must(t, dir.Rename(voiceTracks, speakableDir+"/System"))
	if err := dir.Symlink("System", voiceTracks); err != nil {
		t.Skip(err)
	}
	if _, err := selectAnnouncements(t.Context(), dir, voiceTracks, texts, true); err == nil {
		t.Fatal("accepted symlink to System")
	}
	must(t, dir.Mkdir(voiceMessages, 0700))
	must(t, dir.Symlink("../System/00000000000000ab.WAV", voiceMessages+"/sv01.wav"))
	if _, err := selectAnnouncements(t.Context(), dir, voiceMessages, spokenMessages, true); err == nil {
		t.Fatal("accepted symlink to a tone")
	}
}

func voiceCLI(t *testing.T, dir *os.Root, answer string, code int, mode string, flags ...string) string {
	t.Helper()
	var out bytes.Buffer
	command, change := "settings", "voiceover="+mode
	if mode == "rebuild" {
		command, change = "voiceover", "--rebuild"
	}
	args := append([]string{command}, flags...)
	got := testCLI().Run(t.Context(), append(args, change, dir.Name()), strings.NewReader(answer), &out, &out)
	if got != code {
		t.Fatalf("exit %d, want %d: %s", got, code, out.String())
	}
	return out.String()
}

func TestPiperXDGDataHome(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG data directories are used on Linux")
	}
	model := installTestPiper(t)
	t.Setenv("XDG_DATA_HOME", "relative")
	voice, err := findPiper()
	must(t, err)
	if voice.model != model {
		t.Fatalf("selected %q, want %q", voice.model, model)
	}
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	must(t, os.Rename(filepath.Dir(model), filepath.Join(data, "syncpod")))
	voice, err = findPiper()
	must(t, err)
	want := filepath.Join(data, "syncpod", filepath.Base(model))
	if voice.model != want {
		t.Fatalf("selected %q, want %q", voice.model, want)
	}
}

func TestPiperModelOverride(t *testing.T) {
	installTestPiper(t)
	model := filepath.Join(t.TempDir(), "another voice.onnx")
	t.Setenv("SYNCPOD_PIPER_MODEL", model)
	must(t, os.WriteFile(model, nil, 0600))
	if _, err := findPiper(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected missing configuration, got %v", err)
	}
	must(t, os.WriteFile(model+".json", nil, 0600))
	voice, err := findPiper()
	must(t, err)
	if voice.model != model {
		t.Fatalf("selected %q, want %q", voice.model, model)
	}
	_, err = voice.render(t.Context(), t.TempDir(), []announcement{{text: "Song."}})
	must(t, err)
}

const playlistRecording = voicePlaylists + "/ABCD0123456789EF.wav"

func playlistShuffle(t *testing.T) *os.Root {
	t.Helper()
	dir := newShuffle(t)
	raw, sd := readPair(t, dir)
	db, err := itunesdb.ParseShuffle(raw, sd)
	must(t, err)
	raw, err = db.Rename("Morning\nRun")
	must(t, err)
	const id = 0xABCD0123456789EF
	le := binary.LittleEndian
	put := le.PutUint32
	for offset := int(le.Uint32(raw[4:])); offset < len(raw); {
		section := raw[offset:]
		size := int(le.Uint32(section[8:]))
		kind := le.Uint32(section[12:])
		if kind == 2 || kind == 3 {
			list := section[le.Uint32(section[4:]):]
			regular := bytes.Clone(list[le.Uint32(list[4:]) : size-int(le.Uint32(section[4:]))])
			regular[20] = 0
			le.PutUint64(regular[28:], id)
			put(list[8:], 2)
			put(section[8:], uint32(size+len(regular)))
			raw = append(raw[:offset+size], append(regular, section[size:]...)...)
			size += len(regular)
		}
		offset += size
	}
	put(raw[8:], uint32(len(raw)))
	must(t, dir.WriteFile(databasePath, raw, 0600))
	sd = append(sd[:156], append(make([]byte, 4), sd[156:]...)...)
	sd = append(sd, sd[160:]...)
	put(sd[16:], 2)
	put(sd[88:], 76)
	put(sd[92:], 2)
	put(sd[152:], 160)
	put(sd[156:], 204)
	le.PutUint64(sd[204+16:], id)
	put(sd[204+24:], 2)
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	return dir
}

func TestVoiceOverPlaylistsAndSettings(t *testing.T) {
	dir, source := playlistShuffle(t), testMusic(t)
	model := installTestPiper(t)
	mustSync(t, source, dir, io.Discard, io.Discard)
	must(t, verifyFile(dir, playlistRecording, testWAV("Morning Run")))
	raw, sd := readPair(t, dir)
	must(t, dir.WriteFile(playlistRecording, []byte("Apple"), 0600))
	t.Setenv("SYNCPOD_PIPER_MODEL", model+".missing")
	if out := voiceCLI(t, dir, "", 0, "off", "-n"); !strings.Contains(strings.Join(strings.Fields(out), " "), "voiceover on off") {
		t.Fatal(out)
	}
	checkPair(t, dir, raw, sd)
	if out := voiceCLI(t, dir, "", 0, "off"); !strings.Contains(out, "Updated 1 setting.") {
		t.Fatal(out)
	}
	sd[29] = 0
	checkPair(t, dir, raw, sd)
	must(t, verifyFile(dir, playlistRecording, []byte("Apple")))
	if out := voiceCLI(t, dir, confirm(dir), 1, "rebuild"); !strings.Contains(out, "turn VoiceOver on") {
		t.Fatal(out)
	}
	must(t, dir.Remove(playlistRecording))
	if out := voiceCLI(t, dir, "", 0, "on"); !strings.Contains(out, "Could not generate") {
		t.Fatal(out)
	}
	sd[29] = 1
	checkPair(t, dir, raw, sd)
	t.Setenv("SYNCPOD_PIPER_MODEL", "")
	if out := voiceCLI(t, dir, "", 0, "on", "-n", "--verbose"); !strings.Contains(out, playlistRecording) || !strings.Contains(out, "0 tracks and 1 playlist") {
		t.Fatal(out)
	}
	if _, err := dir.Lstat(playlistRecording); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("preview wrote recording", err)
	}
	voiceCLI(t, dir, "", 0, "on")
	must(t, verifyFile(dir, playlistRecording, testWAV("Morning Run")))
	checkPair(t, dir, raw, sd)
	must(t, dir.Remove(playlistRecording))
	voiceCLI(t, dir, "", 0, "off")
	voiceCLI(t, dir, "", 0, "on")
	must(t, verifyFile(dir, playlistRecording, testWAV("Morning Run")))
	checkPair(t, dir, raw, sd)
	assertNoStaging(t, dir)
}

func TestVoiceOverToggleRecovery(t *testing.T) {
	source, dir := clearTestDevice(t, true)
	raw, sd := readPair(t, dir)
	before, err := dir.Lstat(databasePath)
	must(t, err)
	voiceCLI(t, dir, "", 0, "off")
	metadata, playback := backupPaths(raw, sd)
	must(t, verifyFile(dir, metadata, raw))
	must(t, verifyFile(dir, playback, sd))
	must(t, dir.WriteFile(playbackPath, sd[:64], 0600))
	var out bytes.Buffer
	mustSync(t, source, dir, &out, io.Discard)
	if !strings.Contains(out.String(), "Restored iPod database") || !strings.Contains(out.String(), "Skipped 2 duplicates.") {
		t.Fatal(out.String())
	}
	checkPair(t, dir, raw, sd)
	after, err := dir.Lstat(databasePath)
	must(t, err)
	if !os.SameFile(before, after) {
		t.Fatal("setting or playback repair replaced iTunesDB")
	}
	assertNoStaging(t, dir)
}

func TestVoiceOverSkipsOtherPlaylistTypes(t *testing.T) {
	dir := playlistShuffle(t)
	_, sd := readPair(t, dir)
	sd[204+24] = 3
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	installTestPiper(t)
	voiceCLI(t, dir, "", 0, "on")
	if _, err := dir.Stat(voicePlaylists); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("unexpected playlist announcements: %v", err)
	}
}

func TestVoiceOverRebuild(t *testing.T) {
	dir, source := playlistShuffle(t), testMusic(t)
	mustSync(t, source, dir, io.Discard, io.Discard)
	raw, sd := readPair(t, dir)
	id := binary.LittleEndian.Uint64(sd[92+328:])
	song := fmt.Sprintf("%s/%016X.wav", voiceTracks, id)
	for _, parent := range []string{voiceTracks, voicePlaylists, voiceMessages, speakableDir + "/System"} {
		must(t, dir.MkdirAll(parent, 0700))
	}
	original := []byte("Apple")
	known := []string{song, playlistRecording, voiceMessages + "/SV01.WAV", voiceMessages + "/nv0a.wav", voiceMessages + "/bv01.wav"}
	other := []string{voicePath, speakableDir + "/System/sv01.wav", voiceMessages + "/new.wav", voicePlaylists + "/0000000000000000.wav", voiceTracks + "/unknown.wav"}
	for _, name := range append(known, other...) {
		must(t, dir.WriteFile(name, original, 0600))
	}
	if out := voiceCLI(t, dir, "", 1, "rebuild"); !strings.Contains(out, "Piper") || strings.Contains(out, "Type ") {
		t.Fatal(out)
	}
	model := installTestPiper(t)
	must(t, os.WriteFile(model, []byte("fail"), 0600))
	out := voiceCLI(t, dir, "", 0, "rebuild", "-n", "--verbose")
	for _, want := range []string{"2 tracks, 1 playlist, 3 system messages", "Apple", playlistRecording, "SV01.WAV"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %s", want, out)
		}
	}
	voiceCLI(t, dir, "wrong\n", 1, "rebuild")
	voiceCLI(t, dir, confirm(dir), 1, "rebuild")
	for _, name := range known {
		must(t, verifyFile(dir, name, original))
	}
	must(t, os.WriteFile(model, nil, 0600))
	out = voiceCLI(t, dir, confirm(dir), 0, "rebuild")
	if strings.Count(out, "Type ") != 1 || !strings.Contains(out, "permanent") || !strings.Contains(out, "Total time: ") {
		t.Fatal(out)
	}
	for i, text := range []string{"Artist. Пісня.", "Morning Run", "All Songs", "Ten", "Battery 75%"} {
		must(t, verifyFile(dir, known[i], testWAV(text)))
	}
	for _, name := range other {
		must(t, verifyFile(dir, name, original))
	}
	files, err := fs.ReadDir(dir.FS(), voiceMessages)
	must(t, err)
	if len(files) != 4 {
		t.Fatal("created unexpected messages", files)
	}
	checkPair(t, dir, raw, sd)
	assertNoStaging(t, dir)
}

func TestVoiceOverRefusesUnsafeChanges(t *testing.T) {
	voiceCLI(t, newDevice(t), "", 1, "off")
	dir := newShuffle(t)
	raw, sd := readPair(t, dir)
	backend, err := OpenShuffle(nil, dir)
	must(t, err)
	plan, err := backend.PrepareSettings(t.Context(), service.SettingsChange{VoiceOver: service.Off})
	must(t, err)
	sd[28] ^= 1
	must(t, dir.WriteFile(playbackPath, sd, 0600))
	if _, err := plan.SaveDatabase(t.Context()); err == nil {
		t.Fatal("replaced a changed database")
	}
	checkPair(t, dir, raw, sd)
	assertNoStaging(t, dir)
	must(t, ensureSyncpodDir(dir))
	must(t, dir.WriteFile(clearPending, nil, 0600))
	voiceCLI(t, dir, "", 1, "off")
	checkPair(t, dir, raw, sd)
}
