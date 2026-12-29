package repository

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

const lockFlags = 0

func userDataDir() (string, error) {
	dir := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(dir) {
		return "", errors.New("LOCALAPPDATA must be an absolute path")
	}
	return dir, nil
}

func tryLock(file *os.File) error {
	const (
		failImmediately = 1
		exclusiveLock   = 2
		lockViolation   = syscall.Errno(33)
	)
	lock := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	var offset syscall.Overlapped
	ok, _, err := lock.Call(file.Fd(), failImmediately|exclusiveLock, 0, 1, 0, uintptr(unsafe.Pointer(&offset)))
	if ok != 0 {
		return nil
	}
	if err == lockViolation {
		return errAlreadyRunning
	}
	return err
}

func verificationBuffer() []byte {
	const alignment = 4096
	const size = 128 << 10
	buf := make([]byte, size+alignment)
	offset := -uintptr(unsafe.Pointer(&buf[0])) & (alignment - 1)
	return buf[offset : offset+size]
}

func openForVerify(dir *os.Root, name string) (*os.File, error) {
	const fileFlagNoBuffering = 0x20000000
	return dir.OpenFile(name, os.O_RDONLY|fileFlagNoBuffering, 0)
}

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

func mountpoints() ([]string, error) {
	const removable, fixed = 2, 3
	kernel := syscall.NewLazyDLL("kernel32.dll")
	drives, _, err := kernel.NewProc("GetLogicalDrives").Call()
	if drives == 0 {
		return nil, os.NewSyscallError("GetLogicalDrives", err)
	}
	driveType := kernel.NewProc("GetDriveTypeW")
	var paths []string
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		path := string(rune('A'+i)) + `:\`
		root, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return nil, err
		}
		kind, _, _ := driveType.Call(uintptr(unsafe.Pointer(root)))
		if kind == removable || kind == fixed {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

func publishSong(dir *os.Root, staged, target string) error { return publishNew(dir, staged, target) }
