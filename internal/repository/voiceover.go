package repository

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strings"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

const (
	speakableDir   = "iPod_Control/Speakable"
	voiceTracks    = speakableDir + "/Tracks"
	voicePlaylists = speakableDir + "/Playlists"
	voiceMessages  = speakableDir + "/Messages"
)

type announcement struct {
	path, text string
	original   fs.FileInfo
}

func (l *itunesLibrary) PrepareVoiceOver(ctx context.Context, mode string) (service.VoiceOverPlan, error) {
	state := databaseUpdate{device: l.dir, original: l.original, playback: l.playback}
	return l.prepareRecordings(ctx, mode, state)
}

func (l *itunesLibrary) prepareRecordings(ctx context.Context, mode string, state databaseUpdate) (service.VoiceOverPlan, error) {
	var plan service.VoiceOverPlan
	if mode == "" && (l.shuffle == nil || !l.shuffle.TrackVoiceOverEnabled()) {
		return plan, nil
	}
	if l.shuffle == nil {
		return plan, errors.New("VoiceOver requires an iPod shuffle")
	}
	if err := checkPendingClear(l.dir); err != nil {
		return plan, err
	}
	db := l.shuffle
	plan.Enabled = db.TrackVoiceOverEnabled()
	rebuild := mode == "rebuild"
	if rebuild && !plan.Enabled {
		return plan, errors.New("turn VoiceOver on before rebuilding recordings")
	}
	voice, err := findPiper()
	if mode == "" {
		if err != nil || voice.program == "" {
			return plan, err
		}
		state.original, state.playback, err = loadShuffle(l.dir)
		if err != nil {
			return plan, err
		}
		db, err = itunesdb.ParseShuffle(state.original, state.playback)
		if err != nil || !db.TrackVoiceOverEnabled() {
			return plan, err
		}
	} else if err != nil {
		plan.Unavailable = err
	} else if voice.program == "" {
		plan.Unavailable = errors.New("Piper and a voice model are required")
	}
	items, err := announcements(ctx, l.dir, db, rebuild, &plan.VoiceOverSummary)
	if err != nil || len(items) == 0 || plan.Unavailable != nil {
		return plan, err
	}
	plan.Generate = func(ctx context.Context) error {
		for batch := range slices.Chunk(items, 64) {
			if err := voice.generate(ctx, &state, batch); err != nil {
				return err
			}
		}
		return nil
	}
	return plan, nil
}

func announcements(ctx context.Context, dir *os.Root, db *itunesdb.Shuffle, rebuild bool, summary *service.VoiceOverSummary) ([]announcement, error) {
	tracks := make(map[string]string)
	for _, track := range db.Tracks {
		if track.PersistentID == 0 || !rebuild && !strings.EqualFold(path.Ext(track.Path), ".mp3") {
			continue
		}
		tracks[fmt.Sprintf("%016X.wav", track.PersistentID)] = service.AnnouncementText(track.Tags)
	}
	names, err := db.VoiceOverPlaylists()
	if err != nil {
		return nil, err
	}
	playlists := make(map[string]string)
	for id, name := range names {
		playlists[fmt.Sprintf("%016X.wav", id)] = strings.Join(strings.Fields(name), " ")
	}
	var items []announcement
	for _, group := range []struct {
		parent string
		texts  map[string]string
		count  *int
	}{
		{voiceTracks, tracks, &summary.Tracks},
		{voicePlaylists, playlists, &summary.Playlists},
		{voiceMessages, spokenMessages, &summary.Messages},
	} {
		if group.parent == voiceMessages && !rebuild {
			continue
		}
		files, err := selectAnnouncements(ctx, dir, group.parent, group.texts, rebuild)
		if err != nil {
			return nil, err
		}
		*group.count = len(files)
		items = append(items, files...)
	}
	for _, item := range items {
		summary.Paths = append(summary.Paths, item.path)
	}
	return items, nil
}

var spokenMessages = map[string]string{
	"bv00.wav": "Battery Full", "bv01.wav": "Battery 75%", "bv02.wav": "Battery 50%",
	"bv03.wav": "Battery 25%", "bv04.wav": "Battery Low",
	"ev00.wav": "Please use iTunes to restore.", "ev01.wav": "Please use iTunes to sync music.",
	"sv00.wav": "Genius Mix", "sv01.wav": "All Songs", "sv02.wav": "Playlist",
	"sv03.wav": "Audiobook", "sv04.wav": "Podcast", "sv05.wav": "iTunes U",
	"nv00.wav": "Zero", "nv01.wav": "One", "nv02.wav": "Two", "nv03.wav": "Three",
	"nv04.wav": "Four", "nv05.wav": "Five", "nv06.wav": "Six", "nv07.wav": "Seven",
	"nv08.wav": "Eight", "nv09.wav": "Nine", "nv0a.wav": "Ten",
}

func selectAnnouncements(ctx context.Context, dir *os.Root, parent string, texts map[string]string, rebuild bool) ([]announcement, error) {
	existing := make(map[string]fs.DirEntry)
	if err := checkDirs(dir, parent); err == nil {
		entries, err := fs.ReadDir(dir.FS(), parent)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			key := strings.ToLower(e.Name())
			if _, ok := existing[key]; ok {
				existing[key] = nil
			} else {
				existing[key] = e
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var items []announcement
	for _, name := range slices.Sorted(maps.Keys(texts)) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e, found := existing[strings.ToLower(name)]
		if texts[name] == "" || found && !rebuild || !found && parent == voiceMessages {
			continue
		}
		item := announcement{path: parent + "/" + name, text: texts[name]}
		if found {
			if e == nil {
				return nil, fmt.Errorf("ambiguous recording at %s", item.path)
			}
			item.path = parent + "/" + e.Name()
			info, err := dir.Lstat(item.path)
			if err != nil {
				return nil, err
			}
			if !info.Mode().IsRegular() {
				return nil, fmt.Errorf("unexpected file or symlink at %s", item.path)
			}
			item.original = info
		}
		items = append(items, item)
	}
	return items, nil
}

func (p piper) generate(ctx context.Context, state *databaseUpdate, tracks []announcement) error {
	dir := state.device
	tmp, err := os.MkdirTemp("", "syncpod-voice-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	names, err := p.render(ctx, tmp, tracks)
	if err != nil {
		return err
	}
	output, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer output.Close()
	if err := state.verifyOriginal(); err != nil {
		return err
	}
	changed := map[string]bool{syncpodDir: true}
	for i, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		wav, err := readAnnouncement(output, name)
		if err != nil {
			return err
		}
		if err := writeAnnouncement(dir, tracks[i], wav); err != nil {
			return err
		}
		changed[path.Dir(tracks[i].path)] = true
	}
	return syncDirs(dir, changed)
}

func writeAnnouncement(dir *os.Root, item announcement, wav []byte) error {
	if err := checkWriteSpace(dir, len(wav)); err != nil {
		return err
	}
	if err := ensureSyncpodDir(dir); err != nil {
		return err
	}
	for _, parent := range []string{speakableDir, path.Dir(item.path)} {
		if err := checkDirs(dir, parent); errors.Is(err, fs.ErrNotExist) {
			if err := dir.Mkdir(parent, 0755); err != nil {
				return err
			}
			if err := syncDir(dir, path.Dir(parent)); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	file, err := stageBytes(dir, syncpodDir+"/syncpod.wav", wav)
	if err != nil {
		return err
	}
	if item.original != nil {
		if err := verifyFile(dir, file.path, wav); err != nil {
			return errors.Join(err, file.remove(dir))
		}
	}
	if err := item.publish(dir, file.path); err != nil {
		return errors.Join(err, file.remove(dir))
	}
	return nil
}

func (item announcement) publish(dir *os.Root, staged string) error {
	if item.original == nil {
		return publishNew(dir, staged, item.path)
	}
	current, err := statRegularFile(dir, item.path, int(item.original.Size()))
	if err != nil {
		return err
	}
	if !unchangedFile(item.original, current) {
		return fmt.Errorf("recording changed at %s", item.path)
	}
	return dir.Rename(staged, item.path)
}
