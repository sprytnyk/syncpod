package repository

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

const unmountForLabel = true
const udisks = "org.freedesktop.UDisks2"

type volume struct {
	object, uuid, label string
}

func commandOutput(ctx context.Context, program string, args ...string) (string, error) {
	data, err := exec.CommandContext(ctx, program, args...).Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return "", fmt.Errorf("%s: %s: %w", program, strings.TrimSpace(string(exit.Stderr)), err)
		}
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

var blockDevice = regexp.MustCompile("^/dev/([a-zA-Z0-9]+)$")

func mountedVolume(ctx context.Context, path string) (volume, error) {
	source, err := commandOutput(ctx, "findmnt", "--noheadings", "--output", "SOURCE", "--mountpoint", path)
	if err != nil {
		return volume{}, err
	}
	device := blockDevice.FindStringSubmatch(source)
	if device == nil {
		return volume{}, fmt.Errorf("unsupported block device %q", source)
	}
	return volume{object: "/org/freedesktop/UDisks2/block_devices/" + device[1]}, nil
}

func readVolume(ctx context.Context, path string) (volume, error) {
	v, err := mountedVolume(ctx, path)
	if err != nil {
		return volume{}, err
	}
	kind, err := v.property(ctx, "IdType")
	if err != nil {
		return volume{}, err
	}
	if kind != "vfat" {
		return volume{}, errors.New("rename requires a FAT volume")
	}
	v.uuid, err = v.property(ctx, "IdUUID")
	if err != nil {
		return volume{}, err
	}
	if v.uuid == "" {
		return volume{}, errors.New("missing FAT volume ID")
	}
	v.label, err = v.property(ctx, "IdLabel")
	return v, err
}

func (v volume) property(ctx context.Context, name string) (string, error) {
	value, err := commandOutput(ctx, "busctl", "--system", "get-property", udisks, v.object, udisks+".Block", name)
	if err != nil {
		return "", err
	}
	if name == "Drive" {
		return strconv.Unquote(strings.TrimPrefix(value, "o "))
	}
	return strconv.Unquote(strings.TrimPrefix(value, "s "))
}

func (v volume) unmount(ctx context.Context) error {
	_, err := commandOutput(ctx, "busctl", "--system", "call", udisks, v.object, udisks+".Filesystem", "Unmount", "a{sv}", "0")
	if err != nil {
		return fmt.Errorf("unmount iPod: %w", err)
	}
	return nil
}

func (v volume) drive(ctx context.Context) (string, error) {
	drive, err := v.property(ctx, "Drive")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(drive, "/org/freedesktop/UDisks2/drives/") {
		return "", errors.New("missing iPod drive")
	}
	return drive, nil
}

func (r *repository) Eject(ctx context.Context) error {
	v, err := mountedVolume(ctx, r.Name())
	if err != nil {
		return err
	}
	drive, err := v.drive(ctx)
	if err != nil {
		return err
	}
	if err := r.releaseDevice(ctx); err != nil {
		return err
	}
	if err := v.unmount(ctx); err != nil {
		return err
	}
	current, err := v.drive(ctx)
	if err != nil {
		return fmt.Errorf("iPod unmounted, could not verify drive: %w", err)
	}
	if current != drive {
		return errors.New("drive changed after unmount")
	}
	_, err = commandOutput(ctx, "busctl", "--system", "call", udisks, drive, udisks+".Drive", "Eject", "a{sv}", "0")
	if err != nil {
		return fmt.Errorf("iPod unmounted but ejection failed: %w", err)
	}
	return nil
}

func (v volume) setLabel(ctx context.Context, label string) error {
	if err := v.unmount(ctx); err != nil {
		return err
	}
	id, err := v.property(ctx, "IdUUID")
	if err != nil {
		return err
	}
	if id != v.uuid {
		return errors.New("volume changed after unmount")
	}
	_, err = commandOutput(ctx, "busctl", "--system", "call", udisks, v.object, udisks+".Filesystem", "SetLabel", "sa{sv}", label, "0")
	if err != nil {
		return err
	}
	got, err := v.property(ctx, "IdLabel")
	if err != nil {
		return err
	}
	if got != label {
		return fmt.Errorf("read back volume label %q", got)
	}
	return nil
}
