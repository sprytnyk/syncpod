package repository

import (
	"os"
	"strings"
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

func mountpoints() ([]string, error) {
	const nowait = 2
	n, err := syscall.Getfsstat(nil, nowait)
	if err != nil {
		return nil, err
	}
	for {
		mounts := make([]syscall.Statfs_t, n+1)
		n, err = syscall.Getfsstat(mounts, nowait)
		if err != nil {
			return nil, err
		}
		if n >= len(mounts) {
			continue
		}
		var paths []string
		for i := range mounts[:n] {
			m := &mounts[i]
			if strings.HasPrefix(mountString(m.Mntfromname[:]), "/dev/disk") {
				paths = append(paths, mountString(m.Mntonname[:]))
			}
		}
		return paths, nil
	}
}

func mountString(raw []int8) string {
	var s strings.Builder
	for _, c := range raw {
		if c == 0 {
			break
		}
		s.WriteByte(byte(c))
	}
	return s.String()
}

func publishSong(dir *os.Root, staged, target string) error { return publishNew(dir, staged, target) }
