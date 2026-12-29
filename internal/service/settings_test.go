package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

type settingsRun struct {
	testRepository
	fail    string
	preview SettingsPreview
	warning error
}

func (r *settingsRun) step(name string) error {
	r.calls = append(r.calls, name)
	if name == r.fail {
		return io.ErrClosedPipe
	}
	return nil
}

func (r *settingsRun) open(source, mount string, check func() error) (Repository, error) {
	if source != "" || mount != r.Name() {
		return nil, errors.New("wrong device")
	}
	if check != nil {
		return r, check()
	}
	return r, r.step("open")
}

func (r *settingsRun) PrepareSettings(_ context.Context, changes SettingsChange) (SettingsPlan, error) {
	plan := SettingsPlan{Settings: Settings{Name: "Red", VoiceOver: Off}}
	if changes.Name != "" || changes.VoiceOver != Unknown {
		plan.SaveDatabase = func(context.Context) (string, error) {
			return "db.bak", r.step("database")
		}
	}
	if changes.DiskUse != Unknown {
		plan.SavePreferences = func(context.Context) ([]string, error) {
			return []string{"prefs.bak", "plist.bak"}, r.step("preferences")
		}
	}
	if changes.VoiceOver == On {
		plan.Recordings = r.recordings()
	}
	return plan, r.step("plan")
}

func (r *settingsRun) Volume(context.Context) (Volume, error) {
	return Volume{Label: "RED", Unmounts: true, SetLabel: func(_ context.Context, label string) error {
		return r.step("label=" + label)
	}}, r.step("volume")
}

func (r *settingsRun) Recover(context.Context, bool) (string, error) {
	return "", r.step("recover")
}

func (r *settingsRun) SaveCache() error { return r.step("cache") }

func (r *settingsRun) PreviewSettings(mount string, p SettingsPreview) error {
	r.preview = p
	return r.step("preview=" + mount)
}

func (r *settingsRun) Backup(path string) { r.calls = append(r.calls, path) }
func (r *settingsRun) SettingsUpdated()   { r.calls = append(r.calls, "done") }
func (r *settingsRun) Warning(err error)  { r.warning = err }
func (r *settingsRun) VoiceOver(n int)    { r.calls = append(r.calls, fmt.Sprint(n)) }

func TestSettingsWriteOrder(t *testing.T) {
	changes := SettingsChange{Name: "Blue", VoiceOver: On, Preferences: Preferences{DiskUse: On}}
	const preview = "open plan volume preview=iPod"
	const saved = preview + " recover database db.bak cache"
	const recorded = saved + " preferences prefs.bak plist.bak 2 generate"
	const done = recorded + " label=BLUE done close"
	for _, tc := range []struct {
		name, fail string
		dry        bool
		want       string
		warning    error
	}{
		{"preview", "", true, preview + " close", nil},
		{"apply", "", false, done, nil},
		{"cache failure", "cache", false, done, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &settingsRun{fail: tc.fail}
			err := New(r.open).Settings(t.Context(), "iPod", changes, tc.dry, r)
			if err != nil || !errors.Is(r.warning, tc.warning) {
				t.Fatalf("error %v, warning %v", err, r.warning)
			}
			p := r.preview
			if p.Name != "Red" || p.Changes != changes || p.Label != (LabelChange{"RED", "BLUE", true}) || len(p.Recordings.Paths) != 2 {
				t.Fatalf("wrong preview: %+v", p)
			}
			if got := strings.Join(r.calls, " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	for _, tc := range []struct{ fail, want string }{
		{"open", "open"},
		{"plan", "open plan close"},
		{"volume", "open plan volume close"},
		{"preview=iPod", preview + " close"},
		{"recover", preview + " recover close"},
		{"database", preview + " recover database close"},
		{"preferences", saved + " preferences close"},
		{"generate", recorded + " close"},
		{"label=BLUE", recorded + " label=BLUE close"},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			r := &settingsRun{fail: tc.fail}
			err := New(r.open).Settings(t.Context(), "iPod", changes, false, r)
			if !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("lost failure at %s: %v", tc.fail, err)
			}
			if tc.fail == "generate" && !strings.Contains(err.Error(), "volume label unchanged") {
				t.Fatalf("missing partial update warning: %v", err)
			}
			if got := strings.Join(r.calls, " "); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSettingsWithoutLabelChange(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r := new(settingsRun)
	if err := New(r.open).Settings(ctx, "iPod", SettingsChange{}, false, r); !errors.Is(err, context.Canceled) || len(r.calls) != 0 {
		t.Fatalf("opened canceled request: %v %v", err, r.calls)
	}
	for _, tc := range []struct {
		change SettingsChange
		fail   string
		want   string
	}{
		{SettingsChange{}, "", "open plan preview=iPod close"},
		{SettingsChange{Name: "-bad"}, "invalid", "open plan close"},
		{SettingsChange{Name: "RED"}, "", "open plan volume preview=iPod recover database db.bak cache done close"},
		{SettingsChange{VoiceOver: On}, "unavailable", "open plan preview=iPod recover database db.bak cache done close"},
		{SettingsChange{VoiceOver: On}, "generate", "open plan preview=iPod recover database db.bak cache 2 generate close"},
		{SettingsChange{Preferences: Preferences{DiskUse: On}}, "preferences", "open plan preview=iPod recover preferences close"},
	} {
		r := &settingsRun{fail: tc.fail}
		err := New(r.open).Settings(t.Context(), "iPod", tc.change, false, r)
		if got := strings.Join(r.calls, " "); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
		wantWarning := tc.fail == "unavailable"
		wantError := tc.fail != "" && !wantWarning
		if (err != nil) != wantError || (r.warning != nil) != wantWarning {
			t.Errorf("%s: error %v, warning %v", tc.fail, err, r.warning)
		}
	}
}

func (r *settingsRun) recordings() VoiceOverPlan {
	plan := VoiceOverPlan{VoiceOverSummary: VoiceOverSummary{Tracks: 2, Paths: []string{"a.wav", "b.wav"}}}
	if r.fail == "unavailable" {
		plan.Unavailable = io.ErrClosedPipe
	} else {
		plan.Generate = func(context.Context) error { return r.step("generate") }
	}
	return plan
}

func (r *settingsRun) PrepareVoiceOver(_ context.Context, mode string) (VoiceOverPlan, error) {
	return r.recordings(), r.step(mode)
}

func (r *settingsRun) CheckingDatabase() error { return r.step("check") }

func (r *settingsRun) PreviewRebuild(mount string, s VoiceOverSummary) error {
	return r.step(fmt.Sprintf("%s=%d", mount, s.Tracks))
}

func (r *settingsRun) ConfirmRebuild(context.Context, string) error { return r.step("confirm") }

func TestRebuildVoiceOver(t *testing.T) {
	for _, tc := range []struct {
		fail string
		dry  bool
		want string
	}{
		{"check", false, "check"},
		{"rebuild", false, "check rebuild close"},
		{"iPod=2", false, "check rebuild iPod=2 close"},
		{"unavailable", true, "check rebuild iPod=2 close"},
		{"unavailable", false, "check rebuild iPod=2 close"},
		{"confirm", false, "check rebuild iPod=2 confirm close"},
		{"recover", false, "check rebuild iPod=2 confirm recover close"},
		{"", false, "check rebuild iPod=2 confirm recover 2 generate close"},
	} {
		r := &settingsRun{fail: tc.fail}
		err := New(r.open).RebuildVoiceOver(t.Context(), "iPod", tc.dry, r)
		if got := strings.Join(r.calls, " "); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
		var wantErr, wantWarning error
		if tc.dry {
			wantWarning = io.ErrClosedPipe
		} else if tc.fail != "" {
			wantErr = io.ErrClosedPipe
		}
		if !errors.Is(err, wantErr) || !errors.Is(r.warning, wantWarning) {
			t.Errorf("%s: error %v, warning %v", tc.fail, err, r.warning)
		}
	}
}
