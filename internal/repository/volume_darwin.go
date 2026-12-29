package repository

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

const unmountForLabel = false

type volume struct {
	device, uuid, label string
}

func (r *repository) Eject(ctx context.Context) error {
	path := r.Name()
	if err := r.releaseDevice(ctx); err != nil {
		return err
	}
	data, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "eject", path).CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("diskutil eject: %s: %w", strings.TrimSpace(string(data)), err)
	}
	return nil
}

func readVolume(ctx context.Context, path string) (volume, error) {
	data, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", path).Output()
	if err != nil {
		return volume{}, fmt.Errorf("diskutil info: %w", err)
	}
	return parseDiskInfo(data)
}

func parseDiskInfo(data []byte) (volume, error) {
	var plist struct {
		Dict struct {
			Entries []struct {
				XMLName xml.Name
				Value   string `xml:",chardata"`
			} `xml:",any"`
		} `xml:"dict"`
	}
	if err := xml.Unmarshal(data, &plist); err != nil {
		return volume{}, err
	}
	fields := make(map[string]string)
	entries := plist.Dict.Entries
	for i := 0; i+1 < len(entries); i += 2 {
		if entries[i].XMLName.Local == "key" && entries[i+1].XMLName.Local == "string" {
			fields[entries[i].Value] = entries[i+1].Value
		}
	}
	v := volume{device: fields["DeviceNode"], uuid: fields["VolumeUUID"], label: fields["VolumeName"]}
	if fields["FilesystemType"] != "msdos" || !strings.HasPrefix(v.device, "/dev/disk") || v.uuid == "" {
		return volume{}, errors.New("rename requires a FAT volume with a volume ID")
	}
	return v, nil
}

func (v volume) setLabel(ctx context.Context, label string) error {
	if data, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "renameVolume", v.device, label).CombinedOutput(); err != nil {
		return fmt.Errorf("diskutil renameVolume: %s: %w", strings.TrimSpace(string(data)), err)
	}
	got, err := readVolume(ctx, v.device)
	if err != nil {
		return err
	}
	if got.uuid != v.uuid || got.label != label {
		return fmt.Errorf("could not verify volume label %q", label)
	}
	return nil
}
