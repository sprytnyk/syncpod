package repository

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"syncpod/internal/itunesdb"
	"syncpod/internal/service"
)

type discovery struct {
	mounts func() ([]string, error)
	open   func(string) (*os.Root, error)
}

var localDevices = discovery{mounts: mountpoints, open: openMount}

func ListDevices() ([]service.Device, error) {
	return localDevices.list()
}

func (d discovery) scan() ([]*os.Root, error) {
	paths, err := d.mounts()
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	var devices []*os.Root
	for _, path := range slices.Compact(paths) {
		dir, err := d.open(path)
		if err != nil {
			continue
		}
		if err := checkLibraryPaths(dir); err != nil {
			dir.Close()
			continue
		}
		devices = append(devices, dir)
	}
	return devices, nil
}

func describeDevice(dir *os.Root) service.Device {
	device := service.Device{Mount: dir.Name()}
	data, err := dir.ReadFile(databasePath)
	if err != nil {
		return device
	}
	_, err = dir.Lstat(playbackPath)
	device.Name, _ = itunesdb.ReadDeviceName(data, err == nil)
	return device
}

func (d discovery) list() ([]service.Device, error) {
	dirs, err := d.scan()
	if err != nil {
		return nil, err
	}
	devices := make([]service.Device, 0, len(dirs))
	for _, dir := range dirs {
		devices = append(devices, describeDevice(dir))
		dir.Close()
	}
	return devices, nil
}

func (d discovery) selectDevice(target string) (*os.Root, error) {
	parent, _ := filepath.Split(target)
	if parent != "" || target == "." || target == ".." {
		return d.open(target)
	}
	dirs, err := d.scan()
	if err != nil {
		return nil, err
	}
	selected, err := matchDevice(dirs, target)
	for _, dir := range dirs {
		if dir != selected {
			dir.Close()
		}
	}
	return selected, err
}

func matchDevice(dirs []*os.Root, target string) (*os.Root, error) {
	if len(dirs) == 0 {
		return nil, errors.New("no mounted iPods found")
	}
	if target == "" && len(dirs) == 1 {
		return dirs[0], nil
	}
	var selected *os.Root
	var matches []service.Device
	for _, dir := range dirs {
		device := describeDevice(dir)
		if target != "" && device.Name != target {
			continue
		}
		selected = dir
		matches = append(matches, device)
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("no mounted iPod named %q. Run 'syncpod list'", target)
	case 1:
		return selected, nil
	default:
		return nil, &service.AmbiguousDevice{Target: target, Matches: matches}
	}
}
