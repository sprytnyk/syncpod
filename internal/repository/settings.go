package repository

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"syncpod/internal/service"
)

const voiceOverOffset = 249

var errNoPreferences = errors.New("find iTunesPrefs or iTunesPrefs.plist")

func (l *itunesLibrary) PrepareSettings(ctx context.Context, changes service.SettingsChange) (service.SettingsPlan, error) {
	var plan service.SettingsPlan
	name, err := l.DeviceName()
	if err != nil {
		return plan, err
	}
	free, err := freeSpace(l.dir.Name())
	if err != nil {
		return plan, err
	}
	plan.Settings = service.Settings{
		Name: name, Free: free, Version: l.db.Version(),
		Tracks: len(l.db.Tracks), Playlists: l.db.RegularPlaylistCount(),
		DatabaseBytes: len(l.original), PlaybackBytes: len(l.playback),
	}
	if l.shuffle != nil {
		plan.VoiceOver = toggle(l.playback[29])
	}
	changePrefs := changes.Preferences != (service.Preferences{})
	changeVoice := changes.VoiceOver != service.Unknown
	if changes.Name != "" || changeVoice {
		if err := l.prepareDeviceChanges(ctx, changes, &plan); err != nil {
			return plan, err
		}
		if !changePrefs && !changeVoice {
			return plan, nil
		}
	}
	files, err := readPreferences(l.dir)
	if err != nil {
		if changeVoice && !changePrefs && errors.Is(err, errNoPreferences) {
			return plan, nil
		}
		if changePrefs || changeVoice {
			return plan, err
		}
		plan.PreferenceError = err
		return plan, nil
	}
	plan.PreferenceSource = files.source()
	plan.Preferences = files.preferences()
	if l.shuffle != nil && len(files.data) > voiceOverOffset {
		plan.VoiceOverPreference = toggle(files.data[voiceOverOffset])
	}
	if !changePrefs && !changeVoice {
		return plan, nil
	}
	updated, err := files.update(changes)
	if err != nil || bytes.Equal(updated, files.data) {
		return plan, err
	}
	plan.SavePreferences = func(ctx context.Context) ([]string, error) {
		return l.savePreferences(ctx, files, updated)
	}
	return plan, nil
}

func (l *itunesLibrary) prepareDeviceChanges(ctx context.Context, changes service.SettingsChange, plan *service.SettingsPlan) error {
	metadata, playback := l.original, l.playback
	rename := changes.Name != "" && changes.Name != plan.Name
	if rename {
		updated, err := l.db.Rename(changes.Name)
		if err != nil {
			return err
		}
		metadata = updated
	}
	if changes.VoiceOver != service.Unknown {
		if l.shuffle == nil {
			return errors.New("VoiceOver requires an iPod shuffle")
		}
		enabled := changes.VoiceOver == service.On
		updated, err := l.shuffle.WithVoiceOver(enabled)
		if err != nil {
			return err
		}
		playback = updated
		if enabled {
			state := databaseUpdate{device: l.dir, original: metadata, playback: playback}
			plan.Recordings, err = l.prepareRecordings(ctx, "on", state)
			if err != nil {
				return err
			}
		}
	}
	if rename || !bytes.Equal(playback, l.playback) {
		plan.SaveDatabase = func(ctx context.Context) (string, error) {
			return l.updateSettings(ctx, metadata, playback)
		}
	}
	return nil
}

func toggle(value byte) service.Toggle {
	switch value {
	case 0:
		return service.Off
	case 1:
		return service.On
	default:
		return service.Unknown
	}
}

type preferenceFiles struct {
	data, binary, plist []byte
	start, end          int
}

func (f preferenceFiles) source() string {
	if f.binary == nil {
		return "iTunesPrefs.plist"
	}
	if f.plist == nil {
		return "iTunesPrefs"
	}
	return "iTunesPrefs, iTunesPrefs.plist"
}

func (f preferenceFiles) preferences() service.Preferences {
	return service.Preferences{
		OpenOnAttach: toggle(f.data[9]), AutomaticMusic: toggle(f.data[10]),
		DiskUse: toggle(f.data[31]), CheckedOnly: toggle(f.data[34]),
		AutomaticPodcasts: toggle(f.data[90]),
	}
}

func (f preferenceFiles) update(changes service.SettingsChange) ([]byte, error) {
	data := bytes.Clone(f.data)
	for _, field := range []struct {
		offset int
		name   string
		value  service.Toggle
	}{
		{9, "open iTunes on connect", changes.OpenOnAttach},
		{10, "music sync", changes.AutomaticMusic},
		{31, "disk use", changes.DiskUse},
		{34, "sync checked only", changes.CheckedOnly},
		{90, "podcast sync", changes.AutomaticPodcasts},
		{voiceOverOffset, "VoiceOver", changes.VoiceOver},
	} {
		if field.value == service.Unknown || field.offset >= len(data) {
			continue
		}
		if toggle(data[field.offset]) == service.Unknown {
			return nil, fmt.Errorf("cannot change %s: unknown current value", field.name)
		}
		switch field.value {
		case service.On:
			data[field.offset] = 1
		case service.Off:
			data[field.offset] = 0
		default:
			return nil, fmt.Errorf("invalid value for %s", field.name)
		}
	}
	return data, nil
}

func readPreferences(dir *os.Root) (preferenceFiles, error) {
	var files preferenceFiles
	for _, name := range []string{"iTunesPrefs", "iTunesPrefs.plist"} {
		raw, err := preferenceFile(dir, itunesDir+"/"+name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err == nil && name == "iTunesPrefs.plist" {
			files.plist = raw
			raw, err = files.plistPreferences()
		} else {
			files.binary = raw
		}
		if err != nil {
			return preferenceFiles{}, fmt.Errorf("read %s: %w", name, err)
		}
		if len(raw) < 236 || string(raw[:4]) != "frpd" {
			return preferenceFiles{}, fmt.Errorf("recognize %s format", name)
		}
		if files.data != nil && !bytes.Equal(files.data, raw) {
			return preferenceFiles{}, errors.New("determine settings: iTunesPrefs and iTunesPrefs.plist disagree")
		}
		files.data = raw
	}
	if files.data == nil {
		return files, errNoPreferences
	}
	return files, nil
}

func preferenceFile(dir *os.Root, path string) ([]byte, error) {
	const limit = 1 << 20
	info, err := dir.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("expected a regular file up to 1 MiB")
	}
	f, err := dir.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && int64(len(data)) != info.Size() {
		err = errors.New("size changed while reading preferences")
	}
	return data, err
}

type plistEntry struct {
	name, value string
	start, end  int
}

func (e *plistEntry) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	e.name = start.Name.Local
	e.start = int(d.InputOffset())
	if e.name == "key" {
		return d.DecodeElement(&e.value, &start)
	}
	var content struct {
		Raw []byte `xml:",innerxml"`
	}
	if err := d.DecodeElement(&content, &start); err != nil {
		return err
	}
	e.end = e.start + len(content.Raw)
	return nil
}

func (f *preferenceFiles) plistPreferences() ([]byte, error) {
	var plist struct {
		XMLName xml.Name `xml:"plist"`
		Dicts   []struct {
			XMLName xml.Name
			Entries []plistEntry `xml:",any"`
		} `xml:",any"`
	}
	d := xml.NewDecoder(bytes.NewReader(f.plist))
	if err := d.Decode(&plist); err != nil {
		return nil, err
	}
	if len(plist.Dicts) == 0 {
		return nil, errors.New("missing iPodPrefs data")
	}
	if len(plist.Dicts) != 1 || plist.Dicts[0].XMLName.Local != "dict" || len(bytes.TrimSpace(f.plist[d.InputOffset():])) != 0 {
		return nil, errors.New("invalid preference dictionary")
	}
	entries := plist.Dicts[0].Entries
	for i := 0; i < len(entries); i += 2 {
		if entries[i].name != "key" || i+1 == len(entries) {
			return nil, errors.New("invalid preference dictionary")
		}
		if entries[i].value == "iPodPrefs" {
			entry := entries[i+1]
			if f.start != 0 || entry.name != "data" || entry.start == entry.end {
				return nil, errors.New("invalid iPodPrefs entry")
			}
			f.start, f.end = entry.start, entry.end
		}
	}
	if f.start == 0 {
		return nil, errors.New("missing iPodPrefs data")
	}
	encoded := bytes.Join(bytes.Fields(f.plist[f.start:f.end]), nil)
	return base64.StdEncoding.Strict().DecodeString(string(encoded))
}

func (f preferenceFiles) updatedPlist(data []byte) []byte {
	plist := bytes.Clone(f.plist)
	encoded := base64.StdEncoding.EncodeToString(data)
	for _, field := range bytes.Fields(plist[f.start:f.end]) {
		copy(field, encoded)
		encoded = encoded[len(field):]
	}
	return plist
}
