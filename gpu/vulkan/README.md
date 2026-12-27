# Vulkan for ffmpeg-go

This module changes video with a graphics card. It operates with cards of all makers that support Vulkan, such as AMD, Intel and NVIDIA. The processor then has more time for other work. The module needs no C compiler and no software development kit. The usual graphics driver is sufficient.

## Status

The module operates on Windows with 64-bit Intel and AMD processors. It needs a graphics driver with Vulkan 1.3 or later.

It reads H.264, HEVC, VP9 and AV1 video, if your graphics card has the necessary decoder. For a stream that the card cannot read, the program uses the usual decoder. It also writes H.264, HEVC and AV1 video, if your card has the necessary encoder.

It can also change the size and the pixel format of video, flip and turn pictures, and blur them.

## Try it

Build the `ffmpeg` command with this module:

```
GOEXPERIMENT=simd go build -o ffmpeg.exe ./gpu/vulkan/cmd/ffmpeg
```

Make a video smaller on the card:

```
./ffmpeg -init_hw_device vulkan -i in.mp4 -vf format=nv12,hwupload,scale_vulkan=1280:720,hwdownload,format=nv12 -c:v mpeg4 out.mp4
```

The command with the GPL parts, `./gpl/cmd/ffmpeg`, also contains this module.

Read a video on the card, make it smaller there, and copy the result back:

```
./ffmpeg -hwaccel vulkan -hwaccel_output_format vulkan -i in.mp4 -vf scale_vulkan=1280:720,hwdownload,format=nv12 -c:v mpeg4 out.mp4
```

Do all the work on the card, and write HEVC video:

```
./ffmpeg -hwaccel vulkan -hwaccel_output_format vulkan -i in.mp4 -vf scale_vulkan=1280:720 -c:v hevc_vulkan -b:v 4M out.mp4
```

## Licence

The licence is the same as for ffmpeg-go: LGPL 2.1 or later.

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
