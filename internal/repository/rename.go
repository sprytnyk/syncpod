package repository

import (
	"context"
	"errors"

	"syncpod/internal/service"
)

func (l *itunesLibrary) DeviceName() (string, error) {
	if err := checkPendingClear(l.dir); err != nil {
		return "", err
	}
	return l.db.DeviceName()
}

func (r *repository) Volume(ctx context.Context) (service.Volume, error) {
	path := r.dir.Name()
	v, err := readVolume(ctx, path)
	if err != nil {
		return service.Volume{}, err
	}
	setLabel := func(ctx context.Context, label string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := readVolume(ctx, path)
		if err != nil {
			return err
		}
		if current != v {
			return errors.New("volume changed")
		}
		if err := r.releaseDevice(ctx); err != nil {
			return err
		}
		return v.setLabel(ctx, label)
	}
	return service.Volume{Label: v.label, Unmounts: unmountForLabel, SetLabel: setLabel}, nil
}
