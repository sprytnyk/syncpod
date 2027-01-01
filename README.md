<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/syncpod-dark.png">
    <img src="docs/syncpod.png" height="96" alt="syncpod">
  </picture>
</p>

<h1 align="center">Sync MP3s to an iPod</h1>

<p align="center">
  <a href="https://github.com/sprytnyk/syncpod/releases/latest"><img src="https://img.shields.io/github/v/release/sprytnyk/syncpod?label=release&amp;color=007ec6" alt="Latest release"></a>
  <a href="https://github.com/sprytnyk/syncpod/releases/latest"><img src="https://img.shields.io/badge/platforms-Linux_%7C_macOS_%7C_Windows-6a737d" alt="Platforms: Linux, macOS, Windows"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-6a737d" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/AI-assisted-8250df" alt="AI-assisted">
  <img src="https://img.shields.io/badge/made_in-Ukraine-ffd700.svg?labelColor=0057b7" alt="Made in Ukraine">
  <br>
  <a href="https://github.com/sprytnyk/syncpod/actions/workflows/go.yml"><img src="https://img.shields.io/github/actions/workflow/status/sprytnyk/syncpod/go.yml?branch=main&amp;label=CI" alt="CI status"></a>
  <a href="https://github.com/sprytnyk/syncpod/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/sprytnyk/syncpod/release.yml?event=push&amp;label=release%20builds" alt="Release build status"></a>
  <a href="https://codecov.io/gh/sprytnyk/syncpod"><img src="https://codecov.io/gh/sprytnyk/syncpod/branch/main/graph/badge.svg" alt="Linux test coverage"></a>
</p>

A standalone, cross-platform MP3 sync tool for classic iPods, with native
Shuffle playback and VoiceOver support. No iTunes, libgpod or configuration
required.

## Install

[Download syncpod](https://github.com/sprytnyk/syncpod/releases/latest)
for Linux, macOS or Windows. On macOS, choose `darwin_arm64` for Apple
silicon or `darwin_amd64` for Intel.

<details>
<summary>Verify a download</summary>

Save `SHA256SUMS` and `SHA256SUMS.asc` from the same release beside the
archive. With the signing key in your GnuPG keyring, run this command in
that directory using GNU `sha256sum`.

```sh
gpg --verify SHA256SUMS.asc SHA256SUMS && sha256sum --ignore-missing -c SHA256SUMS
```

</details>

Unpack the archive. Put `syncpod` on your `PATH` or run `./syncpod` from
the unpacked directory. On Windows, run `.\syncpod.exe` in PowerShell.

## Sync music

Syncpod scans your music directory and its subdirectories, skips duplicates
and keeps existing tracks and playlists.

On an iPod Video, syncpod makes 100×100 and 200×200 thumbnails from JPEG
and PNG covers embedded in MP3s. Within one sync, tracks share a pair
when both thumbnails match. Syncpod leaves earlier covers in place.

For new MP3s with a valid LAME tag in the Xing or Info header, syncpod
writes gapless playback timing to the iPod without changing the audio.

Mount your iPod. If several are mounted, end each command with the exact
name or mountpoint from `syncpod list`. Preview with `-n`, then sync.

```sh
syncpod -n ~/Music
syncpod ~/Music
```

Use `--verbose` to see file paths. With `--verify`, syncpod reads back only
the MP3s it copied or reused before updating the library.

Close files on the iPod and run `syncpod eject` from outside its mountpoint.
Wait for `iPod ejected.` before unplugging it.

## Compatibility

Syncpod needs an existing, uncompressed and unprotected `iTunesDB`.

| Status | iPod models |
|---|---|
| [Tested on Linux and macOS](TESTING.txt) | Video 5.5G (MA446FD), Shuffle 4G (A1373) |
| Untested | Video 5G, Mini 1G/2G, Nano 1G/2G, Shuffle 3G |
| Unsupported | Nano 3G/4G/5G, Classic 6G/7G, Shuffle 1G/2G |

On macOS, I synced music to both iPods on FAT32 and to the Video 5.5G
on journaled HFS+. I haven't tested syncpod on Windows.

Linux mounted the Video's journaled HFS+ partition read-only. I could
sync on Linux after
[converting it to FAT32](docs/fat32.md). **Conversion erases the data volume.**

## Settings

Close iTunes. Run `syncpod settings` to see current values or
`syncpod settings -h` for all options. Remove `-n` to apply a change.

```sh
syncpod settings -n name="My iPod"
syncpod settings -n music-sync=manual disk-use=on
syncpod settings -n voiceover=on
```

- Renaming also sets the FAT volume label. Only the label has an 11-character limit.
- **Automatic sync can remove tracks when you connect to iTunes.**
- On a Shuffle, [set up VoiceOver](docs/voiceover.md) to hear track and
  playlist names.

On Linux, renaming and ejecting require `findmnt`, `busctl` and UDisks2.
Changing the label unmounts the iPod. Reconnect it and run `syncpod list`.

## Clear music

**Back up your music first.** Run `syncpod clear -n --verbose` to see which
files syncpod will delete. Run `syncpod clear` and type the name shown
to confirm. Add `--verbose` to see each path during deletion.

Syncpod permanently deletes the listed MP3s, regular playlists, play counts,
indexed album covers and VoiceOver announcements for tracks and playlists.
It keeps your settings.

## Recovery

Syncpod backs up the database and iTunes preferences in
`iPod_Control/syncpod/`. These backups can't restore deleted media.

- If a sync stops, preview recovery with `-n`, then sync again. Syncpod
  restores a damaged database only if it can verify exactly one matching
  backup and find all its tracks.
- If syncpod stops while writing album covers, sync again before running
  `clear` or changing settings. Syncpod checks the covers and resumes the update.
- If `clear` stops, rerun `syncpod clear` before syncing or renaming.

## Build

With Go 1.25 or newer, run `make build` to create `dist/syncpod`.
Run `make check` to test it.

### Sound Check

Syncpod doesn't support [Sound Check][sound-check] (volume normalization)
on any iPod. It doesn't calculate volume adjustments or use existing
ReplayGain or `iTunNORM` tags.

If you need Sound Check, enable it in iTunes and sync your music there.
On an [iPod Shuffle][shuffle-sound-check], also select **Enable Sound Check**
on the device's Summary page before syncing.

[sound-check]: https://cdsassets.apple.com/live/6GJYWVAV/user/ma630_ipod_classic_120gb_en.pdf#page=32
[shuffle-sound-check]: https://support.apple.com/guide/itunes/manage-ipod-shuffle-itns3206/windows
