package repository

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	aruModel     = "en_GB-aru-medium.onnx"
	aruSpeaker08 = "5"
)

type piper struct {
	program, model string
}

func findPiper() (piper, error) {
	program, err := exec.LookPath("piper-tts")
	if errors.Is(err, exec.ErrNotFound) {
		return piper{}, nil
	}
	if err != nil {
		return piper{}, err
	}
	model := os.Getenv("SYNCPOD_PIPER_MODEL")
	useDefault := model == ""
	if useDefault {
		data, err := userDataDir()
		if err != nil {
			return piper{}, err
		}
		model = filepath.Join(data, "syncpod", aruModel)
	}
	for _, name := range []string{model, model + ".json"} {
		info, err := os.Stat(name)
		if errors.Is(err, os.ErrNotExist) && useDefault {
			return piper{}, nil
		}
		if err != nil {
			return piper{}, err
		}
		if !info.Mode().IsRegular() {
			return piper{}, fmt.Errorf("expected a regular file at %s", name)
		}
	}
	return piper{program, model}, nil
}

func (p piper) render(ctx context.Context, output string, tracks []announcement) ([]string, error) {
	var input strings.Builder
	for _, track := range tracks {
		input.WriteString(track.text)
		input.WriteByte('\n')
	}
	args := []string{"-m", p.model, "-d", output, "--sentence-silence", "0.2"}
	if filepath.Base(p.model) == aruModel {
		args = append(args, "--speaker", aruSpeaker08)
	}
	cmd := exec.CommandContext(ctx, p.program, args...)
	cmd.Env = []string{"PYTHONUTF8=1", "PATH=" + os.Getenv("PATH")}
	cmd.Stdin = strings.NewReader(input.String())
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("run piper-tts: %w", err)
	}
	files, err := os.ReadDir(output)
	if err != nil {
		return nil, err
	}
	if len(files) != len(tracks) {
		return nil, fmt.Errorf("Piper produced %d files for %d announcements", len(files), len(tracks))
	}
	names := make([]string, len(files))
	for i, f := range files {
		name := f.Name()
		stamp, ok := strings.CutSuffix(name, ".wav")
		_, err := strconv.ParseUint(stamp, 10, 64)
		if !ok || err != nil || !f.Type().IsRegular() {
			return nil, fmt.Errorf("unexpected Piper output %q", name)
		}
		names[i] = name
	}
	slices.SortFunc(names, func(a, b string) int {
		if len(a) != len(b) {
			return len(a) - len(b)
		}
		return strings.Compare(a, b)
	})
	return names, nil
}

func readAnnouncement(dir *os.Root, name string) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 44 || info.Size() > 1<<20 {
		return nil, fmt.Errorf("unexpected Piper output size for %s", name)
	}
	wav, err := dir.ReadFile(name)
	if err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	if len(wav) <= 44 || len(wav)%2 != 0 || string(wav[:4]) != "RIFF" ||
		int(le.Uint32(wav[4:])) != len(wav)-8 || string(wav[8:16]) != "WAVEfmt " ||
		le.Uint32(wav[16:]) != 16 || le.Uint16(wav[20:]) != 1 || le.Uint16(wav[22:]) != 1 ||
		le.Uint32(wav[24:]) != 22050 || le.Uint32(wav[28:]) != 44100 ||
		le.Uint16(wav[32:]) != 2 || le.Uint16(wav[34:]) != 16 ||
		string(wav[36:40]) != "data" || int(le.Uint32(wav[40:])) != len(wav)-44 {
		return nil, errors.New("expected 22,050 Hz mono 16-bit PCM from Piper, use a medium voice")
	}
	return wav, nil
}
