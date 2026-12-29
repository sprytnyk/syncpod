package repository

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

func publishSong(dir *os.Root, staged, target string) error {
	var renameat2 uintptr
	switch runtime.GOARCH {
	case "amd64":
		renameat2 = 316
	case "arm64", "riscv64":
		renameat2 = 276
	default:
		return publishNew(dir, staged, target)
	}
	from, err := dir.Open(filepath.Dir(staged))
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := dir.Open(filepath.Dir(target))
	if err != nil {
		return err
	}
	defer to.Close()
	oldName, err := syscall.BytePtrFromString(filepath.Base(staged))
	if err != nil {
		return err
	}
	newName, err := syscall.BytePtrFromString(filepath.Base(target))
	if err != nil {
		return err
	}
	const noReplace = 1
	_, _, errno := syscall.Syscall6(renameat2, from.Fd(), uintptr(unsafe.Pointer(oldName)), to.Fd(), uintptr(unsafe.Pointer(newName)), noReplace, 0)
	switch errno {
	case 0:
		return nil
	case syscall.ENOSYS, syscall.EINVAL, syscall.EOPNOTSUPP:
		return publishNew(dir, staged, target)
	default:
		return &os.LinkError{Op: "renameat2", Old: staged, New: target, Err: errno}
	}
}
