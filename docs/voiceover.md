# VoiceOver for iPod Shuffle

Press the VoiceOver button once while a song plays to hear the artist and
title. I tested this on a [Shuffle 4G](../TESTING.txt). I haven't tried a 3G.

## Check or change track announcements

| What you want | Command |
|---|---|
| Check whether the Shuffle will announce tracks | `syncpod settings` |
| Turn announcements on and fill in missing recordings | `syncpod settings voiceover=on` |
| Turn announcements off and keep the recordings | `syncpod settings voiceover=off` |

If several iPods are connected, add the name from `syncpod list` to the
end of the command, for example `syncpod settings voiceover=off Red`.

**`voiceover off` means the Shuffle won't say the track name.** You can
still hear battery alerts. Turning VoiceOver back on reuses the recordings.

## If Finder shows a different setting

`syncpod settings` shows what the Shuffle will do during playback.
On my Mac, Finder showed the new setting after I ejected the Shuffle
with `syncpod eject`, unplugged it and reconnected it.

If syncpod warns that the saved preference differs, run the on or off
command above to save your choice. You don't need to rebuild anything.

## If VoiceOver is on but you don't hear the track name

Each track needs a recording. Check what's missing without writing anything.

```sh
syncpod settings -n --verbose voiceover=on
```

If recordings are missing, [install Piper and a voice](#install-piper-and-a-voice),
then run `syncpod settings voiceover=on` again. Piper runs on your computer.
It records the artist and title of each MP3 and the names of your playlists.

With VoiceOver on, syncpod also fills in missing recordings each time you
sync. It keeps existing WAV files in `iPod_Control/Speakable/`.

## Install Piper and a voice

Install [Piper](https://pypi.org/project/piper-tts/) with [uv](https://docs.astral.sh/uv/).

```sh
uv tool install --python 3.14 piper-tts==1.9.2
```

Run `piper-tts --version` to check the installation. If your shell can't
find the command, run `uv tool update-shell` and open a new terminal.

Syncpod defaults to speaker 08 from
[Aru Medium](https://piperhub.org/model/aru-english-gb-medium/), a female
British English voice. Run the command for your system to download it.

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

## Replace existing recordings with a different voice

**Rebuilding permanently replaces recordings, including Apple's originals.**

Turn VoiceOver on, then preview which files will change.

```sh
syncpod voiceover --rebuild -n --verbose
```

To proceed, run `syncpod voiceover --rebuild` and type the name shown.
Syncpod replaces track and playlist announcements and records recognized
system messages in English. It leaves tones, unknown files and `VoiceOverDB`
unchanged.
