<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/syncpod-dark.png">
    <img src="docs/syncpod.png" height="96" alt="syncpod">
  </picture>
</p>

<h1 align="center">Sync MP3s to an iPod</h1>

<p align="center">
  <a href="https://github.com/sprytnyk/syncpod/releases/latest"><img src="https://img.shields.io/github/v/release/sprytnyk/syncpod?label=release" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/made_in-Ukraine-ffd700.svg?labelColor=0057b7" alt="Made in Ukraine">
  <a href="https://github.com/sprytnyk/syncpod/actions/workflows/go.yml"><img src="https://github.com/sprytnyk/syncpod/actions/workflows/go.yml/badge.svg?branch=main" alt="Go"></a>
  <a href="https://codecov.io/gh/sprytnyk/syncpod"><img src="https://codecov.io/gh/sprytnyk/syncpod/branch/main/graph/badge.svg" alt="Linux test coverage"></a>
  <img src="https://img.shields.io/badge/AI-assisted-orange" alt="AI-assisted">
</p>

Syncpod scans a directory and its subdirectories for MP3s, skips duplicates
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

[iPod Video 5.5G sync tests and USB speeds](TESTING.txt)

## Build

With Go 1.25 or newer, run `make build` to create `dist/syncpod`.
Run `make check` to test it.
