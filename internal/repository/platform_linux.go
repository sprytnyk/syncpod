package repository

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func userDataDir() (string, error) {
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share"), nil
}

func prepareVerification(f *os.File) error {
	const posixFadvDontneed = 4
	_, _, errno := syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, posixFadvDontneed, 0, 0)
	if errno != 0 {
		return os.NewSyscallError("fadvise", errno)
	}
	return nil
}

func mountpoints() ([]string, error) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return nil, err
	}
	return localMounts(string(data)), nil
}

func localMounts(info string) []string {
	unescape := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	var paths []string
	for line := range strings.SplitSeq(info, "\n") {
		before, after, ok := strings.Cut(line, " - ")
		if !ok {
			continue
		}
		_, source, _ := strings.Cut(after, " ")
		if !strings.HasPrefix(source, "/dev/") {
			continue
		}
		fields := strings.SplitN(before, " ", 6)
		if len(fields) == 6 && fields[3] == "/" && fields[4] != "/" {
			paths = append(paths, unescape.Replace(fields[4]))
		}
	}
	return paths
}
