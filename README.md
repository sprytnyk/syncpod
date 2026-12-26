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

Syncpod is a small Go program that syncs MP3s to an iPod. It reads and
writes `iTunesDB` directly, without libgpod.

It scans a directory and its subdirectories for MP3s, skips duplicates
and keeps existing tracks and playlists intact.

[Download syncpod](https://github.com/sprytnyk/syncpod/releases/latest) for
Linux, macOS or Windows.

```text
Sync MP3s to an iPod.

Usage:
  syncpod [options] <source> <ipod-mountpoint>

Options:
  -n, --dry-run   Preview changes without writing
      --verify    Read back copied and reused MP3s before updating iTunesDB
                  Skipped duplicates are not rechecked
      --verbose   Show detailed output
  -h, --help      Show help
  -v, --version   Show version
```

Mount your iPod and replace `/media/$USER/IPOD` with its mountpoint.
Preview the changes, then sync.

```sh
syncpod -n ~/Music "/media/$USER/IPOD"
syncpod ~/Music "/media/$USER/IPOD"
```

Eject the iPod before unplugging it.

## iPod compatibility

Syncpod needs an existing, unprotected `iTunesDB` (version 48).
It can't update compressed databases or write either `iTunesSD` format.

| iPod | How music syncing works | Syncpod compatibility |
|---|---|---|
| Video 5G / 5.5G | Standard `iTunesDB` | Tested on 5.5G only |
| Mini 1G / 2G | Standard `iTunesDB` | Potentially compatible |
| Nano 1G / 2G | Standard `iTunesDB` | Potentially compatible |
| Nano 3G / 4G / 5G | Additional database protection | Unsupported |
| Classic 6G / 7G | Additional database protection | Unsupported |
| Shuffle 1G / 2G | Separate `iTunesSD` playback database | Unsupported |
| Shuffle 3G / 4G | Different `iTunesSD` format | Unsupported |

[iPod Video 5.5G sync tests and USB speeds](TESTING.txt)

## Build

With Go 1.25 or newer, run `make build` to create `dist/syncpod`.
Run `make check` to test it.
