# Fast video in the browser

ffmpeg-go can run in a web browser. This module lets it use the video hardware of the computer there, through the browser. Your page can then read and write H.264, HEVC, VP9 and AV1 video much faster, and it uses less power.

In our first tests, a browser read Full HD video 13 to 22 times as fast as our own code in the same browser. The pictures were the same. These tests used a computer without video hardware.

The module can also change the size and the colors of video, and blur it, with the graphics card. The quality is the same as that of our own code. On a laptop with an NVIDIA graphics card, ffmpeg-go made a Full HD video smaller 5 to 7 times as fast as without the hardware.

The module can also change the size and the colors of video, and blur it, with the graphics card. The quality is the same as that of our own code. On a laptop with an NVIDIA graphics card, ffmpeg-go made a Full HD video smaller approximately 10 times as fast as without the hardware.

## What you need

- A browser with the WebCodecs interface, such as a current version of Chrome, Edge, Firefox or Safari.
- A page with a safe address (HTTPS or localhost).
- For the work with the graphics card: a graphics card, and a browser with the WebGPU interface.

We tested the module only with Chrome and Edge. Each browser supports different formats. If yours cannot read a video, ffmpeg-go reads it with its own code. HEVC is the format that is most often missing.

## Try it

Build the command for the browser:

```
GOOS=js GOARCH=wasm go build -o ffmpeg.wasm ./gpu/browser/cmd/ffmpeg
```

Read and write video with the browser:

```
ffmpeg -hwaccel webcodecs -hwaccel_output_format webcodecs -i in.mp4 -c:v h264_webcodecs -b:v 6M out.mp4
```

Make the video smaller with the graphics card at the same time:

```
ffmpeg -hwaccel webcodecs -hwaccel_output_format webcodecs -i in.mp4 -vf scale_webgpu=1280:720 -c:v h264_webcodecs -b:v 4M out.mp4
```

## More information

[DETAILS.md](DETAILS.md) has the technical information for developers.
