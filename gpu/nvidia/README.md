# NVIDIA graphics cards for ffmpeg-go

This module reads video with the video engine of an NVIDIA graphics card. The processor then has more time for other work. The module needs no C compiler and no NVIDIA software development kit. The usual graphics driver is sufficient.

**NVIDIA does not make or endorse this project.**

## Status

The module operates on Windows with 64-bit Intel and AMD processors. It reads H.264, HEVC, AV1, VP9, VP8, VC-1, MPEG-1, MPEG-2, MPEG-4 and Motion JPEG video, if your graphics card has the necessary decoder. For a stream that the card cannot read, the program uses the usual decoder.

The program does not write video with the card yet. This comes next.

## Try it

Build the `ffmpeg` command with this module:

```
GOEXPERIMENT=simd go build -o ffmpeg.exe ./gpu/nvidia/cmd/ffmpeg
```

Read a video with the card and convert it:

```
./ffmpeg -hwaccel cuda -i in.mp4 -c:v mpeg4 out.mp4
```

The command with the GPL parts, `./gpl/cmd/ffmpeg`, also contains this module.

## Licence

The licence is the same as for ffmpeg-go: LGPL 2.1 or later.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
