package repository

import (
	"os"
	"path/filepath"
	"syscall"
)

const lockFlags = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

func userDataDir() (string, error) {
	return os.UserConfigDir()
}

func tryLock(file *os.File) error {
	err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == syscall.EWOULDBLOCK {
		return errAlreadyRunning
	}
	return err
}

func verificationBuffer() []byte { return make([]byte, 128<<10) }

func openForVerify(dir *os.Root, name string) (*os.File, error) {
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	_, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_NOCACHE, 1)
	if errno != 0 {
		f.Close()
		return nil, os.NewSyscallError("fcntl", errno)
	}
	return f, nil
}

func mounted(path string) (bool, error) {
	var here, parent syscall.Stat_t
	if err := syscall.Stat(path, &here); err != nil {
		return false, err
	}
	if err := syscall.Stat(filepath.Dir(path), &parent); err != nil {
		return false, err
	}
	return here.Dev != parent.Dev, nil
}

func freeSpace(path string) (uint64, error) {
	var info syscall.Statfs_t
	err := syscall.Statfs(path, &info)
	return uint64(info.Bavail) * uint64(info.Bsize), err
}

func syncDir(dir *os.Root, name string) error {
	f, err := dir.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
