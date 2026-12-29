#!/usr/bin/env bash
set -euo pipefail
umask 077
export LC_ALL=C

die() {
    printf 'Error: %s\n' "$*" >&2
    exit 1
}

usage() {
    printf '%s\n' 'Usage: convert-ipod.sh [--apply] [/dev/sdX]' \
        'Preview the FAT32 layout for a Mac-formatted iPod Video 5.5G.' \
        'Run as root with --apply to back up the iPod, erase it and restore the files and firmware.'
}

is_video() {
    local properties
    [[ $1 =~ ^/dev/sd[a-z]+$ && -b $1 && ! -L $1 ]] || return 1
    properties=$(udevadm info -q property -n "$1") || return 1
    grep -qx ID_BUS=usb <<<"$properties" &&
        grep -qx ID_VENDOR_ID=05ac <<<"$properties" &&
        grep -qx ID_MODEL_ID=1209 <<<"$properties"
}

select_video() {
    local candidate
    if [[ -z $disk ]]; then
        for candidate in /dev/sd*; do
            is_video "$candidate" || continue
            [[ -z $disk ]] || die "More than one iPod Video is connected. Specify the whole disk path."
            disk=$candidate
        done
    fi
    is_video "$disk" || die "Expected a USB iPod Video (05ac:1209)."
    sys=/sys/class/block/${disk##*/}
    sequence=$(<"$sys/diskseq")
    [[ $sequence =~ ^[0-9]+$ ]] || die "Missing kernel disk sequence."
}

check_device() {
    local node
    is_video "$disk" || die "Device changed."
    [[ $(<"$sys/diskseq") == "$sequence" ]] || die "Device changed."
    [[ $(<"$sys/ro") == 0 && $(<"$sys/queue/logical_block_size") == 2048 ]] ||
        die "Expected a writable Video with 2048-byte logical sectors."
    for node in "$disk" "$disk"[0-9]*; do
        [[ -b $node && ! -L $node ]] || die "Missing block device $node."
        [[ $(stat -c '%Hr:%Lr' "$node") == "$(<"/sys/class/block/${node##*/}/dev")" ]] ||
            die "Device node changed."
        if compgen -G "/sys/class/block/${node##*/}/holders/*" >/dev/null; then
            die "$node is in use."
        fi
    done
}

check_unmounted() {
    check_device
    local mounts
    mounts=$(lsblk -nrpo MOUNTPOINTS "$disk")
    [[ -z ${mounts//[[:space:]]/} ]] || die "The iPod is still mounted."
}

geometry() {
    local start size
    start=$(<"$sys$1/start")
    size=$(<"$sys$1/size")
    (( start % 4 == 0 && size % 4 == 0 )) || die "Partition is not sector-aligned."
    printf '%d %d\n' "$((start / 4))" "$((size / 4))"
}

plan_layout() {
    local map_start=$1 map_size=$2 total=$7
    fw_start=$3 fw_size=$4 data_start=$5 data_size=$6
    (( map_start == 1 && map_size + 1 == fw_start && fw_start >= 2 &&
        fw_start <= 4096 && fw_size == 81920 &&
        data_start >= fw_start + fw_size && data_size >= 2097152 &&
        data_start + data_size <= total && total <= 4294967295 )) ||
        die "Unsafe partition sizes or offsets."
    printf -v layout 'label: dos\nunit: sectors\n\nstart=%d, size=%d, type=0\nstart=%d, size=%d, type=b\n' \
        "$fw_start" "$fw_size" "$data_start" "$data_size"
}

check_mac() {
    check_device
    [[ $(lsblk -dnro PTTYPE "$disk") == mac &&
        $(lsblk -dnro PARTTYPE "${disk}1") == Apple_partition_map &&
        $(lsblk -dnro PARTTYPE "${disk}2") == Apple_MDFW &&
        $(lsblk -dnro PARTTYPE "${disk}3") == Apple_HFS &&
        $(lsblk -dnro FSTYPE "${disk}3") == hfsplus &&
        $(lsblk -nr -o TYPE "$disk") == $'disk\npart\npart\npart' ]] ||
        die "Expected an Apple partition map, Apple_MDFW firmware and an HFS+ data partition. This script cannot convert a FAT32 volume."
}

read_layout() {
    local first second third
    local -a fields
    check_mac
    first=$(geometry 1)
    second=$(geometry 2)
    third=$(geometry 3)
    read -r -a fields <<<"$first $second $third"
    plan_layout "${fields[@]}" "$(( $(<"$sys/size") / 4 ))"
}

partition_type() {
    sfdisk --part-type "$disk" "$1" | tr -d '[:space:]'
}

check_mbr() {
    check_unmounted
    [[ ! -e ${sys}3 && $(geometry 1) == "$fw_start $fw_size" &&
        $(geometry 2) == "$data_start $data_size" &&
        $(partition_type 1) == 0 &&
        $(partition_type 2) == b ]] || die "Unexpected MBR. Stopping before further writes."
}

copy_tree() {
    python3 -I - "$1" "$work" "$((data_size * 2048))" <<'PY'
import hashlib
import json
from pathlib import Path
import shutil
import stat
import sys
import unicodedata

action, work, capacity = sys.argv[1:]
work = Path(work)
volume, tree, manifest = work / "volume", work / "tree", work / "tree.json"
exclude = {".journal", ".journal_info_block", ".HFS+ Private Directory Data\r",
           ".Spotlight-V100", ".fseventsd", ".Trashes", ".TemporaryItems"}

def entries(root):
    def walk(directory):
        seen = set()
        for p in directory.iterdir():
            if directory == volume and p.name in exclude:
                continue
            name = p.name
            key = unicodedata.normalize("NFC", name).casefold()
            if (key in seen or name.endswith((" ", ".")) or len(name.encode("utf-16-le")) > 510
                    or any(ord(c) < 32 or c in '"*/:<>?\\|' for c in name)):
                sys.exit(f"Name cannot be safely restored on FAT32: {p!r}")
            seen.add(key)
            info = p.lstat()
            if stat.S_ISDIR(info.st_mode):
                yield p.relative_to(root), None
                yield from walk(p)
            elif stat.S_ISREG(info.st_mode) and info.st_size <= 0xffffffff:
                yield p.relative_to(root), info.st_size
            else:
                sys.exit(f"Expected a regular file smaller than 4 GiB: {p!r}")
    return dict(walk(root))

def hashes(root, files):
    result = {}
    for name, size in files.items():
        digest = None
        if size is not None:
            with (root / name).open("rb") as f:
                digest = hashlib.file_digest(f, "sha256").hexdigest()
        result[str(name)] = digest
    return result

def copy(src, dst, files):
    for name, size in files.items():
        if size is None:
            (dst / name).mkdir()
        else:
            with (src / name).open("rb") as f, (dst / name).open("xb") as out:
                shutil.copyfileobj(f, out, 1024 * 1024)

if action == "backup":
    files = entries(volume)
    if not files.get(Path("iPod_Control/iTunes/iTunesDB")):
        sys.exit("Missing or empty iTunesDB")
    sizes = [size for size in files.values() if size is not None]
    if shutil.disk_usage(work).free < sum(sizes) + len(files)*4096 + 192*1024**2:
        sys.exit("Insufficient free space in /tmp")
    if sum(sizes) + len(files)*32768 + 16*1024**2 > int(capacity)*0.99:
        sys.exit("The files may not fit on the FAT32 partition")
    tree.mkdir()
    copy(volume, tree, files)
    expected = hashes(volume, files)
    manifest.write_text(json.dumps(expected))
    if entries(tree) != files or hashes(tree, files) != expected:
        sys.exit("Backup verification failed")
    print(f"Verified {len(sizes)} files and {len(files)-len(sizes)} directories")
else:
    expected = json.loads(manifest.read_text())
    if action in ("check", "restore"):
        files = entries(tree)
        if hashes(tree, files) != expected:
            sys.exit("Backup changed")
        if action == "restore":
            copy(tree, volume, files)
    elif action == "verify":
        if hashes(volume, entries(volume)) != expected:
            sys.exit("Restored tree differs from backup")
    else:
        sys.exit("Unknown operation")
PY
}

save_images() {
    dd if="$disk" of="$work/partition-map.bin" bs=2048 count="$fw_start" iflag=fullblock status=none
    dd if="${disk}2" of="$work/firmware.bin" bs=1M iflag=fullblock status=none
    [[ $(stat -c %s "$work/partition-map.bin") == "$((fw_start * 2048))" &&
        $(stat -c %s "$work/firmware.bin") == "$((fw_size * 2048))" &&
        $(od -An -tx1 -j256 -N4 "$work/firmware.bin" | tr -d '[:space:]') == 5d69685b ]] ||
        die "Unexpected partition map or firmware image."
    (cd "$work" && sha256sum firmware.bin partition-map.bin tree.json > SHA256SUMS)
    sync -f "$work"
    cmp -n "$((fw_start * 2048))" "$work/partition-map.bin" "$disk"
    cmp "$work/firmware.bin" "${disk}2"
}

write_partitions() {
    local preview approved=$layout
    preview=$(sfdisk --lock=no --no-act --wipe never --wipe-partitions never "$disk" <<<"$layout")
    printf '%s\n' "$preview"
    awk -v disk="$disk" -v fw="$fw_start" -v size="$fw_size" -v data="$data_start" -v count="$data_size" '
        $1 == disk "1" && $2 == fw && $4 == size && $6 == "0" { firmware++ }
        $1 == disk "2" && $2 == data && $4 == count && $6 == "b" { volume++ }
        END { exit !(firmware == 1 && volume == 1) }
    ' <<<"$preview" || die "Unexpected sfdisk preview."
    (cd "$work" && sha256sum -c SHA256SUMS)
    copy_tree check
    read_layout
    [[ $layout == "$approved" ]] || die "The partition layout changed."
    check_unmounted
    sfdisk --lock=no --wipe always --wipe-partitions never "$disk" <<<"$layout"
    check_mbr
    dd if="$work/firmware.bin" of="${disk}1" bs=1M conv=fsync,notrunc status=none
    cmp "$work/firmware.bin" "${disk}1"
    check_mbr
    mkfs.fat -F 32 -S 2048 -s 16 -h "$data_start" -n IPOD "${disk}2"
    check_mbr
    cmp "$work/firmware.bin" "${disk}1"
    fsck.fat -n "${disk}2"
}

finish() {
    local code=$?
    trap - EXIT
    if mountpoint -q "$work/volume"; then
        umount "$work/volume" || code=1
    fi
    printf 'Backup directory: %s\n' "$work" >&2
    exit "$code"
}

convert() {
    [[ $EUID == 0 ]] || die "Run with sudo to apply the conversion."
    local tool
    for tool in sfdisk mkfs.fat fsck.fat python3 mount umount mountpoint findmnt flock sha256sum cmp dd od sync awk; do
        command -v "$tool" >/dev/null || die "Missing $tool"
    done
    python3 -I -c 'import sys; sys.version_info >= (3, 11) or sys.exit("Python 3.11 or newer required")'
    printf 'This erases %s. Type %s to convert it: ' "$disk" "$disk" >&2
    local answer
    IFS= read -r answer
    [[ $answer == "$disk" ]] || die "Cancelled."
    work=$(mktemp -d /tmp/syncpod-video.XXXXXXXX)
    mkdir "$work/volume"
    trap finish EXIT
    printf 'Saving the original data under %s\n' "$work"
    exec 9<"$disk"
    flock -n 9 || die "Disk is busy."
    check_mac
    if findmnt -rn -S "${disk}3" >/dev/null; then
        umount "${disk}3"
    fi
    check_unmounted
    mount -t hfsplus -o ro,nosuid,nodev,noexec "${disk}3" "$work/volume"
    copy_tree backup
    umount "$work/volume"
    check_unmounted
    save_images
    write_partitions
    mount -t vfat -o rw,nosuid,nodev,noexec,utf8 "${disk}2" "$work/volume"
    copy_tree restore
    sync -f "$work/volume"
    umount "$work/volume"
    check_mbr
    fsck.fat -n "${disk}2"
    mount -t vfat -o ro,nosuid,nodev,noexec,utf8 "${disk}2" "$work/volume"
    copy_tree verify
    umount "$work/volume"
    check_mbr
    exec 9<&-
    udevadm trigger --action=change "$sys" "${sys}1" "${sys}2"
    udevadm settle --timeout=15
    echo "Verified firmware and restored files. Eject and reconnect the iPod."
}

main() {
    local apply=false
    disk=
    for arg in "$@"; do
        case "$arg" in
            -h|--help) usage; return ;;
            --apply) apply=true ;;
            /dev/sd*) [[ -z $disk ]] || die "Specify one disk."; disk=$arg ;;
            *) usage >&2; exit 2 ;;
        esac
    done
    select_video
    read_layout
    printf 'iPod Video %s, HFS+ to FAT32, 2048-byte sectors\n%s\n' "$disk" "$layout"
    if "$apply"; then
        convert
    else
        echo "Preview only. Use --apply to convert."
    fi
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
    main "$@"
fi
