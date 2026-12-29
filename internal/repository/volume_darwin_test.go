package repository

import (
	"strings"
	"testing"
)

func TestDiskInfo(t *testing.T) {
	const data = `<plist><dict>
	<key>DeviceNode</key><string>/dev/disk4s2</string>
	<key>Writable</key><true/>
	<key>FilesystemType</key><string>msdos</string>
	<key>VolumeName</key><string>ROCK &amp; POP</string>
	<key>VolumeUUID</key><string>test-id</string>
	</dict></plist>`
	got, err := parseDiskInfo([]byte(data))
	if err != nil || got != (volume{device: "/dev/disk4s2", uuid: "test-id", label: "ROCK & POP"}) {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := parseDiskInfo([]byte(strings.Replace(data, "msdos", "apfs", 1))); err == nil {
		t.Fatal("accepted APFS")
	}
}
