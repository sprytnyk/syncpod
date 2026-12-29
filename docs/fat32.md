# Convert an iPod Video 5.5G to FAT32 on Linux

I restored my Video 5.5G on macOS Sonoma 14.7.7 and again on macOS
Golden Gate 27.3.1. Both times, macOS formatted the data partition as
journaled HFS+. Linux mounted it read-only even with disk use enabled.
After converting it to FAT32, I could sync music on Linux.

**Conversion erases the data volume.** Make a separate backup first.

Run these commands from the syncpod source directory. The script needs
Bash, Python 3.11 or newer, util-linux, udev and dosfstools. Make sure
`/tmp` has room for a copy of the iPod's files and firmware.

## Preview

Connect the iPod and preview the partition layout without `sudo`.

```sh
./scripts/convert-ipod.sh
```

The script checks for a USB iPod Video with 2,048-byte sectors, an Apple
partition map, a 160 MiB firmware partition and an HFS+ data partition.
If you connect more than one Video, pass the disk path to the script.

## Convert

Close all files on the iPod. Use `lsblk` to find the whole disk and replace
`/dev/sdX` with its path. Type the same path at the prompt to confirm.

```sh
sudo ./scripts/convert-ipod.sh --apply /dev/sdX
```

The script backs up the partition map, firmware and files in a private
`/tmp/syncpod-video.*` directory. It skips macOS journals, indexes, trash
and temporary system directories. It checks the backup before writing to
the iPod.

The script writes a master boot record, restores and verifies the firmware,
then formats the data partition as FAT32 with the label `IPOD`. It copies
the files back, checks them against the backup and unmounts the iPod.
FAT32 drops Unix permissions and extended attributes.

Eject and reconnect the iPod.

If conversion stops, copy the backup from the path the script prints.
A reboot may clear `/tmp`.
