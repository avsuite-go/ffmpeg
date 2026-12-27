# Technical details

This module is a port of the NVIDIA parts of FFmpeg 9.1.

## Packages

| Package | Contents |
| --- | --- |
| `cuda` | The type of device `cuda`: frames in the memory of the card, and the copies to and from them. Port of `libavutil/hwcontext_cuda.c` |
| `cuvid` | The decoders. Port of `libavcodec/cuviddec.c` |
| `internal/driver` | The functions and the structures of the driver |
| `internal/fakedriver` | A simulated card for the tests |
| `cmd/ffmpeg` | The `ffmpeg` command with the components of the core module and of this module |

## The driver

The libraries `nvcuda.dll` and `nvcuvid.dll` are a part of the graphics driver. The program loads them from the system directory of Windows when it opens a device. It uses the package `syscall` of Go, thus it needs no cgo and no other module. A program with this module also starts on a computer without a card. The device then gives the error "the NVIDIA driver is not available".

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

## Differences from FFmpeg

- In FFmpeg, `-hwaccel cuda` reads the headers with the decoder of FFmpeg, and only the pictures with the card. The port uses the parser of the driver for both. Thus frames do not have the data that only a full decoder finds, such as HDR metadata in the stream and closed captions.
- The parser of the driver ignores the default display window of HEVC, as in the `_cuvid` decoders of FFmpeg.
- VP9 streams with a repeated frame in a superframe give an error, as in `vp9_cuvid` of FFmpeg. The Go decoder supports them.
- WMV 9 streams (`wmv3`) use the Go decoder.
- The options `primary_ctx` and `current_ctx` of the device give an error.

## Tests

The usual tests use the simulated card, so they need no hardware. It decodes with the Go decoders. It also finds memory that stays allocated, incorrect addresses, and calls without a context.

To test a real card, make the test program and copy it to a computer with a card:

```
GOOS=windows go test -c -o gputest.exe ./gpu/nvidia/cmd/ffmpeg
```

Put video files in a directory, and then start the test in PowerShell:

```
$env:NVIDIA_TEST_SAMPLES = 'C:\samples'
.\gputest.exe '-test.v' '-test.run' TestGraphicsCard
```

The test decodes each file with the card and with the Go decoder, and compares each frame. It also shows the time of both.

The pictures of the card are not always equal to those of the Go decoder:

- The standards for MPEG-1, MPEG-2 and MPEG-4 Part 2 permit small differences in the transform. The card has its own transform.
- When the size of a VP9 stream changes, the card shows some pictures two times.

The test does not compare the pictures of the files with these properties. The list is in `main_test.go`. For the files that were compared with FFmpeg on the same card (RTX 5000 Ada, driver 596.58), all pictures were equal.
