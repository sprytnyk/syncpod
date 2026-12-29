package repository

import (
	"os"
	"syscall"
)

func userDataDir() (string, error) {
	return os.UserConfigDir()
}

func prepareVerification(f *os.File) error {
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_NOCACHE, 1)
	if errno != 0 {
		return os.NewSyscallError("fcntl", errno)
	}
	return nil
}
