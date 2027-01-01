# x265 for Go

This module is a port of [x265](https://www.x265.org), the H.265 video encoder, to the Go language. H.265 (also called HEVC) makes smaller files than H.264 with the same quality. Most new phones, televisions and computers can play it. The module needs no C compiler and no separate library.

**This is not the official x265 project.** The x265 project does not make or endorse it.

## Status

The encoder has all presets, tunes and profiles, and pictures with 8, 10 and 12 bits. The tests compare its output with x265, byte for byte. A small number of special functions are not available. [DETAILS.md](DETAILS.md#differences-from-x265) has the list.

The port is as fast as x265 without its assembly code. The usual builds of x265 have this code and are approximately three times as fast.

## Try it

Build the `ffmpeg` command that includes the encoder, and convert a video:

```
GOEXPERIMENT=simd go build -o ffmpeg-gpl ./gpl/cmd/ffmpeg
./ffmpeg-gpl -i in.mov -c:v libx265 -tag:v hvc1 out.mp4
```

Apple devices need the part `-tag:v hvc1`.

Select the quality (a smaller number is better) and the speed:

```
./ffmpeg-gpl -i in.mov -c:v libx265 -crf 24 -preset fast out.mp4
```

Make a file with a known bit rate in two passes:

```
./ffmpeg-gpl -i in.mov -c:v libx265 -b:v 2M -pass 1 -f null -
./ffmpeg-gpl -i in.mov -c:v libx265 -b:v 2M -pass 2 out.mp4
```

## Licence

The licence is the GPL, version 2 or later. A program that includes this module must follow it. The other parts of ffmpeg-go do not need this module.

H.265 has patents in many countries. This licence does not give you rights to those patents.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
