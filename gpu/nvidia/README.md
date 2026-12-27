# NVIDIA graphics cards for ffmpeg-go

This module reads, scales and writes video with an NVIDIA graphics card. The processor then has more time for other work. The module needs no C compiler and no NVIDIA software development kit. The usual graphics driver is sufficient.

**NVIDIA does not make or endorse this project.**

## Status

The module operates on Windows with 64-bit Intel and AMD processors. It reads H.264, HEVC, AV1, VP9, VP8, VC-1, MPEG-1, MPEG-2, MPEG-4 and Motion JPEG video, if your graphics card has the necessary decoder. For a stream that the card cannot read, the program uses the usual decoder.

It writes H.264, HEVC and AV1 video, if your graphics card has the necessary encoder. This needs a graphics driver with the version 570 or later.

It also changes the size and the pixel format of video on the card.

## Try it

Build the `ffmpeg` command with this module:

```
GOEXPERIMENT=simd go build -o ffmpeg.exe ./gpu/nvidia/cmd/ffmpeg
```

Read a video with the card and convert it:

```
./ffmpeg -hwaccel cuda -i in.mp4 -c:v mpeg4 out.mp4
```

Read and write a video with the card. The frames stay in the memory of the card, so this is the fastest method:

```
./ffmpeg -hwaccel cuda -hwaccel_output_format cuda -i in.mp4 -c:v hevc_nvenc out.mp4
```

Make the video smaller on the card:

```
./ffmpeg -hwaccel cuda -hwaccel_output_format cuda -i in.mp4 -vf scale_cuda=1280:720 -c:v hevc_nvenc out.mp4
```

The command with the GPL parts, `./gpl/cmd/ffmpeg`, also contains this module.

## Licence

The licence is the same as for ffmpeg-go: LGPL 2.1 or later.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
