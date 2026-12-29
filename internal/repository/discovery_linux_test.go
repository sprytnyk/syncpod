package repository

import (
	"slices"
	"testing"
)

func TestLocalMounts(t *testing.T) {
	const info = `21 1 8:1 / / rw - ext4 /dev/sda1 rw
22 21 8:2 / /media/My\040iPod rw shared:1 - vfat /dev/sdb2 rw
23 21 8:3 / /mnt/A\134040B ro - hfsplus /dev/sdc3 ro
24 21 8:2 /Music /mnt/bind rw - vfat /dev/sdb2 rw
25 21 0:4 / /network rw - nfs host:/music rw
26 21 0:5 / /run rw - tmpfs tmpfs rw
`
	want := []string{"/media/My iPod", `/mnt/A\040B`}
	if got := localMounts(info); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
