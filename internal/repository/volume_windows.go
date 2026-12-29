package repository

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"syscall"
	"unsafe"
)

const unmountForLabel = false

type volume struct {
	path, label string
	serial      uint32
}

func (r *repository) Eject(ctx context.Context) error {
	drive := filepath.VolumeName(r.Name())
	if len(drive) != 2 || drive[1] != ':' {
		return errors.New("expected an iPod drive letter")
	}
	name, err := syscall.UTF16PtrFromString(`\\.\` + drive)
	if err != nil {
		return err
	}
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return fmt.Errorf("open %s: %w", drive, err)
	}
	defer syscall.CloseHandle(handle)
	if err := r.releaseDevice(ctx); err != nil {
		return err
	}
	const (
		fsctlLockVolume        = 0x00090018
		fsctlDismountVolume    = 0x00090020
		ioctlStorageEjectMedia = 0x002d4808
	)
	var returned uint32
	control := func(code uint32) error {
		return syscall.DeviceIoControl(handle, code, nil, 0, nil, 0, &returned, nil)
	}
	if err := control(fsctlLockVolume); err != nil {
		return fmt.Errorf("lock %s: %w", drive, err)
	}
	if err := control(fsctlDismountVolume); err != nil {
		return fmt.Errorf("dismount %s: %w", drive, err)
	}
	if err := control(ioctlStorageEjectMedia); err != nil {
		return fmt.Errorf("iPod dismounted but ejection failed: %w", err)
	}
	return nil
}

func readVolume(ctx context.Context, path string) (volume, error) {
	root, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return volume{}, err
	}
	v := volume{path: path}
	var label, kind [261]uint16
	info := syscall.NewLazyDLL("kernel32.dll").NewProc("GetVolumeInformationW")
	ok, _, err := info.Call(
		uintptr(unsafe.Pointer(root)),
		uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)),
		uintptr(unsafe.Pointer(&v.serial)), 0, 0,
		uintptr(unsafe.Pointer(&kind[0])), uintptr(len(kind)),
	)
	if ok == 0 {
		return volume{}, err
	}
	switch syscall.UTF16ToString(kind[:]) {
	case "FAT", "FAT32":
	default:
		return volume{}, errors.New("rename requires a FAT volume")
	}
	v.label = syscall.UTF16ToString(label[:])
	return v, nil
}

func (v volume) setLabel(ctx context.Context, label string) error {
	root, err := syscall.UTF16PtrFromString(v.path)
	if err != nil {
		return err
	}
	name, err := syscall.UTF16PtrFromString(label)
	if err != nil {
		return err
	}
	setLabel := syscall.NewLazyDLL("kernel32.dll").NewProc("SetVolumeLabelW")
	ok, _, err := setLabel.Call(uintptr(unsafe.Pointer(root)), uintptr(unsafe.Pointer(name)))
	if ok == 0 {
		return err
	}
	got, err := readVolume(ctx, v.path)
	if err != nil {
		return err
	}
	if got.serial != v.serial || got.label != label {
		return fmt.Errorf("could not verify volume label %q", label)
	}
	return nil
}
