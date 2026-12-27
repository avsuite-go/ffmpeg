# Technical details

This module is a port of the NVIDIA parts of FFmpeg 9.1.

## Packages

| Package | Contents |
| --- | --- |
| `cuda` | The type of device `cuda`: frames in the memory of the card, and the copies to and from them. Port of `libavutil/hwcontext_cuda.c` |
| `cuvid` | The decoders. Port of `libavcodec/cuviddec.c` |
| `nvenc` | The encoders. Port of `libavcodec/nvenc.c`, `nvenc_h264.c`, `nvenc_hevc.c` and `nvenc_av1.c` |
| `cudafilter` | The filters `hwupload_cuda` and `scale_cuda`. Port of `libavfilter/vf_hwupload_cuda.c` and `vf_scale_cuda.c` |
| `internal/driver` | The functions and the structures of the driver |
| `internal/fakedriver` | A simulated card for the tests |
| `cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of this module |

## The driver

The libraries `nvcuda.dll`, `nvcuvid.dll` and `nvEncodeAPI64.dll` are a part of the graphics driver. The program loads them from the system directory of Windows when it opens a device. It uses the package `syscall` of Go, thus it needs no cgo and no other module. A program with this module also starts on a computer without a card. The device then gives the error "the NVIDIA driver is not available".

On Linux, Go cannot call a C library without cgo or a special module. The known module for this has a licence that is not compatible with version 2 of the GPL. Thus the device gives the same error on Linux.

The structures in `internal/driver` must have the same layout as in C. `layout_test.go` compares their sizes and positions with values from a C compiler. If you change a structure, change these values also.

A CUDA context belongs to a thread of the operating system. Call the driver only in a function that you give to `cuda.Device.Do`. This function keeps the goroutine on its thread while the context is active.

## Select a decoder

| Command | Result |
| --- | --- |
| `-hwaccel cuda -i in.mp4` | The card decodes. The program copies the frames to its own memory |
| `-hwaccel cuda -hwaccel_output_format cuda -i in.mp4` | The frames stay on the card |
| `-c:v h264_cuvid -i in.mp4` | The same decoder, with its options |

These decoders have the options `deint`, `gpu`, `surfaces`, `drop_second_field`, `crop` and `resize` of FFmpeg.

## Select an encoder

| Command | Result |
| --- | --- |
| `-c:v h264_nvenc` | The program copies the frames to the card, and the card codes them |
| `-hwaccel cuda -hwaccel_output_format cuda -i in.mp4 -c:v h264_nvenc` | The decoder and the encoder use the same frames in the memory of the card |
| `-init_hw_device cuda=card:0 -filter_hw_device card -vf format=nv12,hwupload -c:v h264_nvenc` | A filter copies the frames to the card |

The encoders are `h264_nvenc`, `hevc_nvenc` and `av1_nvenc`. They have the options of FFmpeg, with the same names and the same usual values. Without frames in the memory of a card, the option `gpu` selects the card. Its usual value `any` selects the first card that can encode the stream.

The encoder needs version 13.0 of the interface for encoding. Drivers from version 570.0 have it.

Each frame uses one surface. The encoder keeps some pictures to select the types and the sizes, thus the packets come later than the frames. The options `surfaces`, `delay` and `rc-lookahead` control the number of these pictures.

## Filters

| Filter | Result |
| --- | --- |
| `hwupload_cuda` | Copies frames to the card. The option `device` selects the card |
| `scale_cuda` | Changes the size and the pixel format of frames on the card |

`scale_cuda` has the options of FFmpeg, with the same names and the same usual values. Its usual bicubic filter is softer than the one of the filter `scale`. The option `param=0.6` gives the same filter as `scale`.

The filter runs one program of the card for each step, or a pair of programs if the format has separate chroma:

- If a dimension becomes smaller, or with `interp_algo=lanczos`, one step changes the width and the next step changes the height.
- If the size changes between YUV and RGB, these steps operate on RGB with floating-point numbers. An additional step changes the colors.
- For all other work, one step is sufficient.

### Programs for the card

The programs are the files of FFmpeg in `cudafilter/kernels`. Clang compiles them to PTX, the text form of a program for the card. The Go package contains this text, thus a build needs no compiler for the card. The driver compiles the text again for the card of the computer.

After a change of a program, make the PTX text again and commit it:

```
scripts/build-cuda-kernels.sh
```

The file has 740 programs. The filter gives only the necessary programs to the driver, because the driver needs much time for all of them.

## Differences from FFmpeg

- In FFmpeg, `-hwaccel cuda` reads the headers with the decoder of FFmpeg, and only the pictures with the card. The port uses the parser of the driver for both. Thus frames do not have the data that only a full decoder finds, such as HDR metadata in the stream and closed captions.
- The parser of the driver ignores the default display window of HEVC, as in the `_cuvid` decoders of FFmpeg.
- The parser of the driver ignores VP9 packets that only show a reference again. The program follows the references and shows these frames. FFmpeg does this with `-hwaccel cuda`, but not with `vp9_cuvid`.
- WMV 9 streams (`wmv3`) use the Go decoder.
- The encoders do not have the mode `hierarchical` of the option `b_ref_mode`, the value `list` of the option `gpu`, and the profile `mv` for streams with more than one view.
- The input of the encoders cannot be a CUDA array or a Direct3D 11 picture.
- The encoders do not accept the pixel formats NV24 and P410 to P416.
- Intra refresh does not operate with B-pictures, because the driver then makes incorrect pictures. The program shows a warning and turns the B-pictures off.
- The options of an encoder cannot change while it operates.
- `hwupload_cuda` cannot make CUDA arrays, and does not accept Vulkan frames.
- The options `primary_ctx` and `current_ctx` of the device give an error.

## Tests

The usual tests use the simulated card, so they need no hardware. It decodes with the Go decoders, and its encoder writes the pixels without a change. It does the instructions of the PTX programs on the processor (`internal/fakedriver/ptx`). If a new program has an instruction that this package does not know, add it there. It also finds memory that stays allocated, incorrect addresses, and calls without a context.

To test a real card, make the test program and copy it to a computer with a card:

```
GOOS=windows go test -c -o gputest.exe ./gpu/nvidia/cmd/ffmpeg
```

Put video files in a directory, and then start the test in PowerShell:

```
$env:NVIDIA_TEST_SAMPLES = 'C:\samples'
.\gputest.exe '-test.v' '-test.run' TestGraphics
```

`TestGraphicsEncoder` codes a test picture with many options, decodes it with the Go decoder, and measures the difference.

`TestGraphicsScale` changes the size and the format of pictures, and compares them with those of the simulated card.

`TestGraphicsCard` decodes each file with the card and with the Go decoder, and compares each frame. It also shows the time of both.

The pictures of the card are not always equal to those of the Go decoder:

- The standards for MPEG-1, MPEG-2 and MPEG-4 Part 2 permit small differences in the transform. The card has its own transform.
- When the size of a VP9 stream changes, the card shows some pictures two times.

`TestGraphicsCard` does not compare the pictures of the files with these properties. The list is in `main_test.go`. For the files that were compared with FFmpeg on the same card (RTX 5000 Ada, driver 596.58), all pictures were equal.

## Speed

These are the results for 1800 frames of H.264 video with 1920x1080 pixels, on an RTX 5000 Ada Laptop GPU with the driver 596.58. The time includes the start of the program.

| Work | ffmpeg-go | FFmpeg |
| --- | --- | --- |
| Decode, frames stay on the card | 724 frames per second | 715 frames per second |
| Decode and copy the frames to the memory of the program | 701 frames per second | 568 frames per second |
| Decode and code as HEVC, preset `p1` | 683 frames per second | Not measured |
| Decode and code as AV1, preset `p4` | 418 frames per second | Not measured |
| Decode with the Go decoder | 54 frames per second | Not measured |

These are the results for 1200 frames of H.264 video with 1920x1080 pixels, which become 1280x720. They are the medians of 3 runs. This version of FFmpeg cannot encode with the driver.

| Work | ffmpeg-go | FFmpeg |
| --- | --- | --- |
| Decode only | 716 frames per second | 710 frames per second |
| Decode and scale with `scale_cuda` | 719 frames per second | 691 frames per second |
| Decode, scale with `scale_cuda` and code as HEVC | 655 frames per second | Not measured |
| Decode on the card and scale with `scale` | 231 frames per second | 454 frames per second |

The filter `scale_cuda` gives the same pixels as the filter of FFmpeg on this card.
