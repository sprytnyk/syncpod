# VoiceOver for iPod Shuffle

VoiceOver support is experimental. I tested announcements on my
[Shuffle 4G](../TESTING.txt). The Shuffle 3G is untested.

## Turn track announcements on or off

Replace `IPOD` with your Shuffle's mountpoint, such as `"/media/$USER/IPOD"`.
Choose one command. Add `-n` after `settings` to preview the change.

```sh
syncpod settings voiceover=on IPOD
syncpod settings voiceover=off IPOD
```

If [Piper](https://pypi.org/project/piper-tts/) or its voice is missing,
syncpod still turns VoiceOver on and warns you. It doesn't download either.

Turning VoiceOver off keeps all recordings.

## What syncpod records

When you enable VoiceOver and each time you sync with it on, syncpod
checks for missing announcements. Piper runs on your computer and reads
each MP3's artist and title and each regular playlist's name.

Syncpod saves the WAV files under `iPod_Control/Speakable/`. Dry runs skip
recording. If recording fails, syncpod warns you and retries on the next sync.

## Install Piper and a voice

Install Piper with [uv](https://docs.astral.sh/uv/).

```sh
uv tool install --python 3.14 piper-tts==1.9.2
```

Run `piper-tts --version` to check the installation. If your shell can't
find the command, run `uv tool update-shell` and open a new terminal.

Syncpod defaults to speaker 08 from
[Aru Medium](https://piperhub.org/model/aru-english-gb-medium/), a female
British English voice. Run the command for your system to download it.
If you already have the voice in `~/.syncpod`, move its `.onnx` and
`.onnx.json` files to the directory after `--download-dir` and skip the download.

### Linux

Syncpod uses `~/.local/share/syncpod` by default. If you set
`XDG_DATA_HOME`, use an absolute path.

```sh
"$(uv tool dir)/piper-tts/bin/python" -m piper_tts.download_voices --download-dir "${XDG_DATA_HOME:-$HOME/.local/share}/syncpod" en_GB-aru-medium
```

### macOS

```sh
"$(uv tool dir)/piper-tts/bin/python" -m piper_tts.download_voices --download-dir "$HOME/Library/Application Support/syncpod" en_GB-aru-medium
```

### Windows PowerShell

```powershell
& "$(uv tool dir)\piper-tts\Scripts\python.exe" -m piper_tts.download_voices --download-dir "$env:LOCALAPPDATA\syncpod" en_GB-aru-medium
```

## Use a different voice

Choose a 22,050 Hz voice. Set `SYNCPOD_PIPER_MODEL` to the full path to its
`.onnx` file and keep the matching `.onnx.json` file next to it. Changing
the voice affects only new recordings.

## Replace existing recordings

**Rebuilding permanently replaces recordings, including Apple's originals.**

Turn VoiceOver on. Review the files with the first command. To proceed,
run the second and type the name shown.

```sh
syncpod voiceover --rebuild -n --verbose IPOD
syncpod voiceover --rebuild IPOD
```

Syncpod records new track and playlist announcements and replaces recognized
system messages with English recordings. It leaves tones, unknown files and
`VoiceOverDB` unchanged.
