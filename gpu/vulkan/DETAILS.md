# Technical details

This module is a port of the Vulkan parts of FFmpeg 9.1.

## Packages

| Package | Contents |
| --- | --- |
| `vulkan` | The type of device `vulkan`: frames in the memory of the card, the copies to and from them, and the programs for the card. Port of `libavutil/hwcontext_vulkan.c` and `libavutil/vulkan.c` |
| `vulkanfilter` | The filters. Port of `libavfilter/vf_*_vulkan.c` |
| `vulkancodec` | The decoders for H.264, HEVC, VP9 and AV1, and the encoders for H.264, HEVC and AV1. Port of `libavcodec/vulkan_decode.c`, `libavcodec/vulkan_encode.c` and `libavcodec/vulkan_*.c` |
| `internal/vk` | The functions and the structures of Vulkan |
| `cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of this module |

## The driver

The library `vulkan-1.dll` is a part of the graphics driver. The program loads it from the system directory of Windows when it opens a device. It uses the package `syscall` of Go, thus it needs no cgo and no other module.

On Linux, Go cannot call a C library without cgo or a special module. Thus the device gives an error on Linux.

The program `tools/cmd/vulkanapi` makes the file `internal/vk/api.go` from the registry of Vulkan, `vk.xml` and `video.xml`. The folder `registry` of [Vulkan-Headers](https://github.com/KhronosGroup/Vulkan-Headers) has these files. The file has only the names that the module uses. To use a new name, write it in the code and run the program again:

```
go run ./tools/cmd/vulkanapi REGISTRY/vk.xml REGISTRY/video.xml gpu/vulkan
```

## Select a device

| Option | Result |
| --- | --- |
| `-init_hw_device vulkan` | The usual device. A separate card has priority over a card in the processor |
| `-init_hw_device vulkan:1` | The device with this number |
| `-init_hw_device vulkan:nvidia` | The first device that has this text in its name |
| `-init_hw_device vulkan:0,debug=1` | The validation layer examines each call. This layer is a part of the Vulkan software development kit |
| `-init_hw_device vulkan:0,disable_multiplane=1` | Each plane of a frame has its own image |

## Frames

Each frame has one image for all planes, or one image for each plane. A timeline semaphore belongs to each queue. Each frame contains the points on these semaphores at which the last change and the last reads of the frame end. Thus the processor does not wait between the filters. It waits only when it reads the pixels.

Work that only reads a frame waits for the last change, but not for other reads. Thus an encoder can read a picture while the decoder uses it as a reference. This is only possible with the extension `VK_KHR_unified_image_layouts`. Without it, each type of access needs a different layout of the memory, and a new layout is a change. On an RTX 5000 Ada, this increased the speed of decoding and H.264 encoding from 377 to 553 frames per second.

## Decoders

The packages `avcodec/h264`, `avcodec/hevc`, `avcodec/vp9` and `avcodec/av1` read the headers, select the references and put the pictures in the correct sequence. An *engine* then makes the pixels. The package `internal/engine` has the interface for an engine. It contains no names of Vulkan, thus an engine for a different interface can use it.

`vulkancodec` has one engine for each type of video. An engine changes the headers into the structures of Vulkan. The type `card` has the common parts: the session, the frames, the memory for references and the parameters.

Some cards cannot use the pictures for the user as references. The session then keeps the references in separate images. It does the same for AV1 with film grain, because the references must not contain the grain.

The program uses the usual decoder if the card does not have the profile, the pixel format, the level or the size of the stream.

To add a type of video, write its engine and give the function that opens it to `register`.

## Encoders

The encoders are `h264_vulkan`, `hevc_vulkan` and `av1_vulkan`. They have the options of FFmpeg, with the same names and the same usual values. The input must be frames in the memory of the card, from a decoder or from the filter `hwupload`.

The package `internal/gop` selects the type, the references and the sequence of the pictures. It contains no names of Vulkan. The type `encoder` in `vulkancodec` has the common parts: the options, the control of the bit rate, the jobs and the packets. For each type of video, a type that implements the interface `format` makes the headers and the structures of Vulkan.

An encoder operates on more than one picture at the same time. The option `async_depth` sets the largest number of pictures. A larger number makes the encoder faster, but it uses more memory and the packets come later.

The driver can change some elements of the headers. The encoder reads the headers of the driver and uses these elements in its own headers.

AV1 has no packets in the sequence of the decoder. The encoder puts the hidden pictures into the packet of the next picture that a decoder shows. When a decoder must show a hidden picture, the packet contains only a short header with the number of the picture.

To add a type of video, write its format and give the function that makes it to `registerEncoder`.

## Filters

| Filter | Result |
| --- | --- |
| `scale_vulkan` | Changes the size and the pixel format |
| `hflip_vulkan`, `vflip_vulkan`, `flip_vulkan` | Flips the picture horizontally, vertically, or in both directions |
| `transpose_vulkan` | Turns the picture |
| `avgblur_vulkan`, `gblur_vulkan` | Blurs the picture |
| `chromaber_vulkan` | Moves the colors, as an incorrect lens does |

The filters have the options of FFmpeg, with the same names and the same usual values.

To add a filter, write a type that implements the interface `effect` and give it to `register`. The type `filter` makes the frames, starts the programs and closes the resources.

### Programs for the card

The programs are in `vulkanfilter/shaders`. They are files of FFmpeg, but not `convert.comp.glsl`, which is a part of this project. The compiler `glslc` makes the files with the format SPIR-V. The Go package contains these files, thus a build needs no compiler for the card.

After a change of a program, make the files again and commit them:

```
scripts/build-vulkan-shaders.sh
```

## Differences from FFmpeg

- `scale_vulkan` has its own program to change the pixel format. It accepts all planar, semi-planar and packed formats with 8 to 16 bits that have a component in each channel. FFmpeg can only change RGB to YUV, or uses the library `libswscale`.
- `gblur_vulkan` copies the planes that the option `planes` does not select. FFmpeg does not write them.
- `chromaber_vulkan` reads the centers of the pixels. FFmpeg reads the corners, and this blurs the picture. Two errors in the program of FFmpeg are also corrected: a division by zero, and an incorrect size for RGB.
- `transpose_vulkan` does not accept formats with a different subsampling in the two directions, such as 4:2:2.
- The frames cannot have a packed format with 4:2:2 subsampling, such as YUYV422.
- Frames of other interfaces, such as CUDA and DRM, cannot become Vulkan frames without a copy.
- One queue does the calculations and the copies.

## Tests

The usual tests examine only the calculations on the processor. A second set of tests needs a Vulkan device. On Linux, a script runs these tests with a device that operates on the processor:

```
scripts/test-vulkan.sh ./gpu/vulkan/...
```

The script needs the Debian packages `wine64`, `xvfb`, `mesa-vulkan-drivers` and `vulkan-validationlayers`. The validation layer examines each call. An error in this layer is an error of the test.

To test a real card, make the test program and copy it to a computer with a card:

```
GOOS=windows go test -c -o vulkantest.exe ./gpu/vulkan/cmd/ffmpeg
```

Then start the test in PowerShell. One test reads a stream of the source tree. Start the program in the folder `gpu/vulkan/cmd/ffmpeg` of the source tree, or this test gives an error.

```
$env:VULKAN_TEST_DEVICE = '0'
.\vulkantest.exe
```

## Comparison with FFmpeg

These results are for an RTX 5000 Ada Laptop GPU with the driver 596.58. The usual filters of the port are the reference for the pixels. The installed FFmpeg is a development build (N-127043).

- All tests of this module are correct on this card.
- The copies of the frames and `scale_vulkan` with a new size give the same pixels as FFmpeg.
- `hflip_vulkan` and `vflip_vulkan` of this FFmpeg build move the picture by one pixel. `transpose_vulkan=clock` mirrors the picture in the incorrect direction, `gblur_vulkan` makes an empty picture, and `scale_vulkan` does not change RGB to YUV correctly. The port gives the pixels of the usual filters.
- The decoders give the same pixels as the usual decoders of the port for all test streams that the card accepts: 7 for H.264, 6 for HEVC, 3 for VP9 and 4 for AV1.
- The card does not accept H.264 with 10 bits or with 4:2:2 subsampling, HEVC with 4:2:2 subsampling, VP9 with 4:4:4 subsampling, and very small VP9 pictures. The usual decoders read these streams.
- FFmpeg reads all 41 files of the encoder tests without errors: 13 for H.264, 14 for HEVC and 14 for AV1. The card does not make H.264 with 10 bits.
- For 600 frames with 1920x1080 pixels and 4 Mbit/s, the PSNR is 30.58 dB for H.264 and 30.63 dB for HEVC. FFmpeg gives 30.57 dB and 30.63 dB. The port gives 30.64 dB for AV1. This FFmpeg build cannot read its own AV1 file.
- VP9 with 10 bits is not examined on a card, because the test stream is too small for the card.

## Speed

These are the results for 1200 frames in the format NV12 with 1920x1080 pixels, on the same card. They are the medians of 3 runs. The time includes the start of the program.

| Work | ffmpeg-go | FFmpeg |
| --- | --- | --- |
| Copy to the card | 1252 frames per second | 845 frames per second |
| Copy to the card and scale to 1280x720 | 1289 frames per second | 800 frames per second |
| The same, and copy back | 680 frames per second | 601 frames per second |
| Copy to the card, blur with `gblur_vulkan=sigma=5`, and copy back | 574 frames per second | 378 frames per second |
| Scale with the usual filter on the processor | 376 frames per second | 898 frames per second |
| Blur with the usual filter on the processor | 89 frames per second | 234 frames per second |

The speeds of the decoders are for 1800 frames of 1920x1080 pixels with 12 Mbit/s. The command is `ffmpeg -hwaccel vulkan -hwaccel_output_format vulkan -i IN -f null -`. The command for the processor has no options for hardware acceleration.

| Decoder | ffmpeg-go | FFmpeg |
| --- | --- | --- |
| H.264 with Vulkan | 618 frames per second | 540 frames per second |
| H.264 on the processor | 66 frames per second | 524 frames per second |
| HEVC with Vulkan | 1049 frames per second | 910 frames per second |
| HEVC on the processor | 191 frames per second | 301 frames per second |
| AV1 with Vulkan | 802 frames per second | 730 frames per second |
| AV1 on the processor | 70 frames per second | 159 frames per second |

The speeds of the encoders are for the same stream. The command is `ffmpeg -hwaccel vulkan -hwaccel_output_format vulkan -i IN -c:v h264_vulkan -b:v 12M -async_depth 4 -f null -`. The work of the decoder is a part of the time. The last two lines are for the filter `scale_vulkan=1280:720`.

| Work | ffmpeg-go | FFmpeg |
| --- | --- | --- |
| Decode and encode with `h264_vulkan` | 553 frames per second | 574 frames per second |
| Decode and encode with `hevc_vulkan` | 503 frames per second | 519 frames per second |
| Decode and encode with `av1_vulkan` | 566 frames per second | 589 frames per second |
| Decode and scale | 629 frames per second | 591 frames per second |
| Decode, scale and encode with `h264_vulkan` (`async_depth` 2) | 568 frames per second | 592 frames per second |
