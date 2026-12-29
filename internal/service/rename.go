package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Volume struct {
	Label    string
	Unmounts bool
	SetLabel func(context.Context, string) error
}

type LabelChange struct {
	Old, New string
	Unmounts bool
}

func fatLabel(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if !utf8.ValidString(name) || trimmed == "" || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", errors.New("expected a nonempty iPod name without control characters")
	}
	var label strings.Builder
	for _, r := range trimmed {
		if label.Len() == 11 {
			break
		}
		if r > 126 || strings.ContainsRune("\"*+,./:;<=>?[\\]|", r) {
			r = '_'
		}
		label.WriteRune(unicode.ToUpper(r))
	}
	result := strings.TrimRight(label.String(), " ")
	if strings.HasPrefix(result, "-") {
		return "", errors.New("volume label cannot start with a dash")
	}
	return result, nil
}

func prepareLabel(ctx context.Context, repo Repository, name string) (LabelChange, func(context.Context) error, error) {
	if name == "" {
		return LabelChange{}, nil, nil
	}
	label, err := fatLabel(name)
	if err != nil {
		return LabelChange{}, nil, err
	}
	vol, err := repo.Volume(ctx)
	if err != nil {
		return LabelChange{}, nil, fmt.Errorf("read volume label: %w", err)
	}
	if vol.Label == label {
		return LabelChange{}, nil, nil
	}
	change := LabelChange{Old: vol.Label, New: label, Unmounts: vol.Unmounts}
	return change, func(ctx context.Context) error {
		if err := vol.SetLabel(ctx, label); err != nil {
			return fmt.Errorf("the iPod name is %q. Could not confirm volume label %q: %w. Remount this iPod and retry 'syncpod settings name=NAME'", name, label, err)
		}
		return nil
	}, nil
}
