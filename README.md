# ffmpeg-go

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/avsuite-go/brand/main/ffmpeg-go/logo-dark.svg">
  <img src="https://raw.githubusercontent.com/avsuite-go/brand/main/ffmpeg-go/logo-light.svg" alt="ffmpeg-go logo" width="420">
</picture>

<img src="https://raw.githubusercontent.com/avsuite-go/brand/main/ffmpeg-go/gopher.svg" alt="The ffmpeg-go gopher, with headphones and a play button" width="150" align="right">

ffmpeg-go converts, streams and examines video and audio. It is a port of [FFmpeg](https://ffmpeg.org) to the Go language: one program that needs no C compiler and no separate libraries.

**This is not the official FFmpeg project.** The FFmpeg project does not make or endorse it. FFmpeg is a trademark of Fabrice Bellard.

## What it can do

- **Convert** video, sound and subtitles. It reads almost all common formats, and many old and rare ones.
- **Edit** files: cut, join, change the size, correct the colors, write text and subtitles on the picture, and mix or change the sound.
- **Stream** live video to websites and media servers, and record streams and network cameras.
- **Examine** files with the `ffprobe` command.

[FORMATS.md](FORMATS.md) lists what the program can read, write and stream.

## Status

You can use the project now, but it is not complete. More than two thirds of the parts of FFmpeg are ready, and the [parity report](parity/README.md) shows each one.

- **Correct:** the tests compare the results with those of FFmpeg.
- **Slower for video:** most video work takes approximately two to three times as long as with FFmpeg. The [speed dashboard](speed/README.md) compares the two programs.
- **Not ready:** some rare video formats cannot be read yet. AV1, HEVC and VP9 video can be written only with a graphics card or a web browser.

## Try it

Download the [nightly release](https://github.com/avsuite-go/ffmpeg/releases/tag/nightly) for Linux, Windows or macOS, and unpack it. It has the newest version that passed all tests. The files with `gpl` in their names can also write H.264 and H.265 video.

Or install [Go](https://go.dev/dl) 1.27 or later, and then install the commands:

```
GOEXPERIMENT=simd go install github.com/avsuite-go/ffmpeg/cmd/ffmpeg@latest
GOEXPERIMENT=simd go install github.com/avsuite-go/ffmpeg/cmd/ffprobe@latest
```

The setting `GOEXPERIMENT=simd` makes the program faster, because it turns on all of the vector code. In PowerShell, use `$env:GOEXPERIMENT = "simd"` before `go install`.

Convert a sound, make a video smaller, and show information about a file:

```
ffmpeg -i in.wav out.mp3
ffmpeg -i in.mov -vf scale=1280:720 out.mp4
ffprobe -show_streams out.mp4
```

[EXAMPLES.md](EXAMPLES.md) has more commands, such as those for live streams and subtitles.

## Optional parts

| Part | Use |
| --- | --- |
| [x264](x264/README.md) | Writes H.264 video, which almost all devices can play |
| [x265](x265/README.md) | Writes H.265 (HEVC) video, which makes smaller files than H.264 |
| [NVIDIA](gpu/nvidia/README.md) | Reads, scales and writes video with an NVIDIA graphics card |
| [Vulkan](gpu/vulkan/README.md) | Reads, changes and writes video with a graphics card of any maker |
| [Browser](gpu/browser/README.md) | Reads, writes and resizes video in a web page, with the hardware of the computer |
| [Dolby Atmos](atmos/README.md) | Reads the sound objects of Dolby Atmos, and plays them on your loudspeakers |
| [SoX](sox/README.md) | Adds sound effects to Go programs |
| [Dolby AC-4](EXAMPLES.md#read-dolby-ac-4-sound) | Reads the sound of some television and streaming recordings |

## Licence

The licence is the same as FFmpeg's: LGPL 2.1 or later. The parts x264, x265, SoX and Dolby AC-4 use the GPL, and the part Dolby Atmos uses the Apache licence. [LICENSING.md](LICENSING.md) tells you what this means for your product.

The [brand repository](https://github.com/avsuite-go/brand) has the logo. The gopher is based on the Go gopher by [Renee French](https://reneefrench.blogspot.com/), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/).

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
