package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

func mounted(path string) (bool, error) {
	return filepath.VolumeName(path)+"\\" == path, nil
}

func freeSpace(path string) (uint64, error) {
	space := syscall.NewLazyDLL("kernel32.dll").NewProc("GetDiskFreeSpaceExW")
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var available uint64
	ok, _, err := space.Call(uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&available)), 0, 0)
	if ok == 0 {
		return 0, errors.New("cannot check free space: " + err.Error())
	}
	return available, nil
}

func syncDir(*os.Root, string) error { return nil }
