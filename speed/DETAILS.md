# Speed dashboard: technical details

`results.csv` has the measurements. The program `tools/cmd/speed` makes `README.md` from it. Do not edit `README.md` manually, because CI compares the two files.

## When to measure

Measure each time a change has an effect on the speed of work in the dashboard. Put the new results in the same pull request. This rule also applies to changes in the repositories `picturemagic` and `imagelibs`. For these, make a pull request here after the change is merged.

## Measure on the processor

Use a computer with four processor cores that does no other work.

1. Build the originals: `scripts/build-speed-originals.sh ORIGINALS`. The comment at the start of the script lists the necessary packages.
2. Make the input files: `scripts/make-speed-clips.sh CLIPS`.
3. Build the ports:

   ```
   GOEXPERIMENT=simd CGO_ENABLED=0 go build -o PORTS/ffmpeg-go ./gpl/cmd/ffmpeg
   (cd ../picturemagic && GOEXPERIMENT=simd CGO_ENABLED=0 go build -o PORTS/picmagic ./cmd/picmagic)
   ```

4. Measure. This example measures only the H.264 decoder:

   ```
   go run ./tools/cmd/speed measure -cases '^decode-h264$' \
       -ffmpeg ORIGINALS/bin/ffmpeg -ffmpeg-go PORTS/ffmpeg-go -magick ORIGINALS/bin/magick -picmagic PORTS/picmagic \
       -clips CLIPS -commit "$(git rev-parse --short HEAD)" -machine "Processor, 4 cores, system"
   ```

`go run ./tools/cmd/speed list` shows the names of the cases. The new results replace the old results for the same case, and the other results stay. A full run needs approximately 30 minutes. If the computer is different from the one in the dashboard, measure all cases.

To add work, add a case in `tools/internal/speed/cases.go`.

## Measure on the graphics card

This needs Windows, a graphics card from NVIDIA, and the installed `ffmpeg`. To write video with the NVIDIA interface, this version of FFmpeg needs the driver 610.00 or later. Use the option `-mode gpu`. The other options are the same. The directory for `-clips` must have these files, with 1800 frames each. The port can make them:

```
ffmpeg-go -f lavfi -i "testsrc2=size=1920x1080:rate=60:duration=30,noise=alls=12:allf=t" -pix_fmt yuv420p -c:v h264_nvenc -b:v 12M -bf 2 gpu-h264.mp4
```

Use `hevc_nvenc` for `gpu-hevc.mp4`, and `av1_nvenc` without `-bf 2` for `gpu-av1.mp4`.

## Method

- Both programs get the same arguments. They do not write a video file. The time includes the start of the program.
- The programs alternate. The first run of each does not count. The result is the run with the median time, usually of 5.
- For one core, `taskset` permits the use of only one core. Both programs then start the correct number of threads.
- The CPU time is the user time and the system time of the process. Work in the graphics driver outside the process is not included.
- A program that writes an error message gets no result, because it possibly did only a part of the work.
- The mean in the summary is a geometric mean.
- The colors use the limits in `tools/internal/speed/render.go`: 10% for "same", and two times for red.

The originals for the processor are FFmpeg 9.1 with dav1d 1.6.0, x264 and x265 4.2, and ImageMagick 7.1.2-39 with OpenMP. They have all of their assembly code. The reference builds for the tests do not have it, so do not use them here. The installed FFmpeg on the laptop is the version N-127043 (September 2026).

## Known causes of large differences

- The filters `yadif` and `gblur` of the port use only one core.

## Limits of the results

- The results of `picture-lab` are from 2026-12-31. The virtual machine had the same type of processor as the one for the other results, but it was approximately 1.4 times slower. The factor is correct, because both programs ran on the same machine. Do not compare its pictures per second with those of other cases.
- The results of `decode-h264`, `decode-hevc` and `decode-av1` are from 2026-12-31 and are the medians of 13 runs, because the speed of the virtual machine changed by up to 25% between runs. A different run can give a factor that is up to 0.2 higher or lower.
- The results of `encode-h264`, `encode-h264-fast` and `convert` are from 2026-12-31 and are the medians of 21 runs. The virtual machine was up to 1.4 times slower than for the other results. The factor is correct, but do not compare the pictures per second with those of other cases.
- The results of `encode-hevc` and `encode-hevc-fast` are from 2027-01-02. The speed of the virtual machine changed during these measurements, and it was up to 1.4 times slower than for the other results. The factor can be up to 0.2 higher or lower. Do not compare the pictures per second with those of other cases.
- The video for the processor is camera video with 8 Mbit/s. Other video can give a different factor.
- The video for the graphics card is a test pattern with noise.
- Other programs used a part of the laptop's processor during the measurements for the graphics card. The total load was usually 15% to 30%. For `nvidia-encode-hevc`, `vulkan-decode-h264` and `vulkan-decode-hevc`, it was up to 46%.
- PictureMagic and ImageMagick use different PNG and JPEG libraries, and different compression settings can cause a part of the difference.
- The dashboard has no results for the SoX port, the browser and ARM. [DETAILS.md](../DETAILS.md#speed) has some values for ARM, and [gpu/browser/DETAILS.md](../gpu/browser/DETAILS.md#speed) has some for the browser.
