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

Syncpod scans a directory and its subdirectories for MP3s and keeps
existing tracks and playlists intact. Tested on an iPod Video 5.5G
running stock firmware.

```text
Sync MP3s to an iPod.

Usage:
  syncpod [options] <source> <ipod-mountpoint>

Options:
  -n, --dry-run   Preview changes without writing
      --verbose   Show detailed output
  -h, --help      Show help
  -v, --version   Show version
```

[Download syncpod](https://github.com/sprytnyk/syncpod/releases/latest) for Linux,
macOS or Windows. Unpack the archive and mount the iPod.

```sh
syncpod -n ~/Music /media/$USER/IPOD
syncpod ~/Music /media/$USER/IPOD
```

The first command previews changes. The second skips duplicates, backs up
`iTunesDB` beside the original, copies new tracks and verifies the updated
database. During the transfer, `Copied 3/12` means three of the twelve new
tracks have been copied. Use `--verbose` to see the source and destination
paths for each track. Eject the iPod before unplugging it. [Test results](TESTING.txt)

Build with Go 1.25 or newer using `make build`. The standalone executable is
`dist/syncpod`. Run `make check` to test it or `make release` to package
all five builds under `dist/release/`. Run `make clean` to remove the entire
`dist/` directory, including any saved release files.
