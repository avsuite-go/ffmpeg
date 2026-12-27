# Technical details: browser module

The module connects the port to the WebCodecs and WebGPU interfaces of a browser. All code is for `GOOS=js`. On other systems, the package has no effect.

## Files

| File | Contents |
| --- | --- |
| `value_js.go` | Exceptions, promises and memory of JavaScript |
| `session_js.go` | One `VideoDecoder` or `VideoEncoder`, with the queue of its results |
| `surface_js.go` | The type of device `webcodecs`, and the copy of pixels to and from a `VideoFrame` |
| `format_js.go` | The name of the codec and the configuration that a browser needs for a stream |
| `history_js.go` | The packets whose frames can still arrive |
| `decoder_js.go`, `encoder_js.go` | The decoders and the encoders |
| `filter_js.go` | The filters that use WebGPU |
| `kernel_js.go` | One change of frames with the graphics card, and its memory |
| `shader_js.go`, `color_js.go` | The text of the programs for the graphics card |
| `webgpu_js.go` | The connection to the graphics card |
| `level_js.go` | The level that an encoder needs for a size and a rate |
| `cmd/ffmpeg` | The `ffmpeg` command with the module |

## Asynchronous results

A browser gives its results at any time, but a codec of the port gives them only during a call. The type `session` keeps the results until the next call. A call waits only if more than 8 inputs are in the queue of the browser. While it waits, the goroutine is blocked, and the browser can continue. It also gives frames to the program while it waits. If it did not, a hardware decoder that has only a few pictures could stop.

Thus, do not call a codec from a function that JavaScript calls directly. Start a goroutine.

## Decoders

Select the device with `-hwaccel webcodecs`. The frames go to the memory of the program. Add `-hwaccel_output_format webcodecs` to keep them in the browser for an encoder.

The browser gets the time of each packet in microseconds and returns it with the frame. This time finds the entry of the packet in the history. The frame gets its exact time, duration and position from this entry.

The Go decoder decodes the stream in these conditions:

- The browser does not support the profile or the size.
- The video is interlaced, because a browser does not give this property.
- The planes contain RGB.
- The packets have no times and the frames are not in the order of the packets.

A browser can also fail later. The history keeps the packets from the last key frames, with a maximum of 64 MiB. The Go decoder decodes them again, and the program gets only the frames that it does not have. The console of the browser shows a warning.

Some browsers hide the pixels of the frames from video hardware. Edge on Windows does this for colors of 10 bits. The decoder of the browser without video hardware then continues in the same way. If the browser has no such decoder for the codec, as for HEVC, the Go decoder continues.

The frames do not have the type of the picture or the data of SEI messages, such as closed captions. Use the Go decoder if you need them.

## Encoders

The encoders are `h264_webcodecs`, `hevc_webcodecs`, `vp9_webcodecs` and `av1_webcodecs`. They accept frames in the browser, `yuv420p`, `nv12` and RGB with 32 bits.

| Option | Function |
| --- | --- |
| `b` | The bit rate. The usual value is 2 Mbit/s |
| `rc` | `vbr` (variable rate) or `cbr` (constant rate) |
| `qp` | A constant quantizer, which replaces the bit rate. Not all browsers support it |
| `g` | The largest distance between two key frames. The usual value is 250 |
| `profile` | `baseline`, `main` or `high` for H.264 |
| `realtime` | Give each packet as soon as possible |
| `hardware_acceleration` | `no-preference`, `prefer-hardware` or `prefer-software` |

A browser gives the header of the stream only with the first packet, but some files need it before. For these files, the encoder first encodes one black frame in a different session.

To set `hardware_acceleration` for the decoders, use an option of the device: `-init_hw_device webcodecs,hardware_acceleration=prefer-hardware`.

## Filters

The filters get frames in the browser and give frames in the browser. Use `hwupload` and `hwdownload` for frames in the memory of the program.

`scale_webgpu` changes the size, the pixel format and the range of the colors:

| Option | Function |
| --- | --- |
| `w`, `h`, `size` | The size, with the same expressions as those of `scale` |
| `format` | The pixel format of the output. The usual one is that of the input |
| `flags` | The algorithm, such as `bilinear`, `bicubic` or `lanczos` |
| `out_range` | The range of the output, `tv` or `pc` |
| `out_color_matrix` | The matrix of the output, such as `bt709` |
| `force_original_aspect_ratio`, `force_divisible_by`, `reset_sar` | The same as for `scale` |

The filter cannot change the matrix between two formats without full chroma. It does not change the primaries or the transfer function.

`gblur_webgpu` blurs the picture. Its options are those of `gblur_vulkan`: `sigma`, `sigmaV`, `planes`, `size` and `sizeV`.

### Method

The scaler in Go calculates the weights (`swscale.Options.NewFilters`). The type `kernel` writes a program for the graphics card with two steps. The first step filters the rows and writes floating-point numbers. The second step filters the columns, changes the colors, and writes the bytes of the planes. The blur uses the same program with different weights.

The browser copies the pixels of the `VideoFrame` to a buffer, and the result to a new `VideoFrame`. WebGPU can also read a `VideoFrame` directly. We tested this on an RTX 5000 Ada. The scaling was faster, but the browser changed the colors: the difference from the exact result was only 23 to 34 dB. Thus the filters do not use this method.

A filter has a maximum of 4 frames in work at the same time, because each step needs time to return its result.

Without a graphics card, some browsers do the work of WebGPU with the processor. This is slower than the filters in Go, and the filter writes a message about it.

## Tests

The command `tools/cmd/browserexec` runs a test in Chrome without a window:

```
export GOEXPERIMENT=simd
go build -o /tmp/browserexec ./tools/cmd/browserexec
GOOS=js GOARCH=wasm go test -exec /tmp/browserexec ./gpu/browser/...
```

The tests compare each frame with the result of the Go decoder. They also stop the browser at different packets, and make sure that the program gets each frame one time. The tests of `scale_webgpu` compare its pictures with those of `scale`. The signal-to-noise ratio must be 48 dB or more. The measured values are from 55 dB, and most are more than 70 dB. Set `BROWSER_ACCELERATION=prefer-hardware` and `BROWSER_FLAGS=` to test the hardware.

## Speed

These values are for video with 1920x1080 pixels, in Chrome 159 on 4 processor cores. The computer has no video hardware, thus the browser used its own software.

| Decoder, frames in a second | Go | Browser, pixels in the program | Browser, frames in the browser |
| --- | --- | --- | --- |
| H.264 | 32 | 413 | 741 |
| VP9 | 19 | 255 | 343 |
| AV1 | 17 | 376 | 572 |

The Go code uses its vector code for WebAssembly. The encoders of the browser made 139 (H.264), 68 (VP9) and 95 (AV1) frames in a second. To copy a frame took 1.4 ms to the browser and 2.1 ms from the browser.

The next values are for the filters, in Edge 159 on a laptop with an RTX 5000 Ada. Each value is the mean of 3 runs. If the pixels are in the program, the time includes the copies to and from the browser.

| Filter, frames in a second | Go | WebGPU, pixels in the program | WebGPU, frames in the browser |
| --- | --- | --- | --- |
| 1920x1080 to 1280x720 | 17 | 68 | 282 |
| 1920x1080 to 3840x2160 | 6 | 44 | 185 |
| Change to RGBA | 19 | 55 | 221 |
| Blur | 24 | 49 | 281 |

On the same laptop, we changed a video of 4 seconds from 1920x1080 to 1280x720 and wrote it as H.264. The browser encoded the video each time.

| Time in seconds | H.264 input | HEVC input |
| --- | --- | --- |
| Go decoder, `scale` | 19.2 | 18.0 |
| Browser decoder, `scale` | 11.9 | 11.9 |
| Browser decoder, `scale_webgpu` | 2.9 | 3.5 |

A software version of WebGPU is slower than the Go scaler: approximately 12 frames in a second against 27 on 4 processor cores. Thus the filters write a message if the browser has only such a version.

The next values are for the filters, in Edge 159 on a laptop with an RTX 5000 Ada. Each value is the mean of 3 runs. If the pixels are in the program, the time includes the copies to and from the browser.

| Filter, frames in a second | Go | WebGPU, pixels in the program | WebGPU, frames in the browser |
| --- | --- | --- | --- |
| 1920x1080 to 1280x720 | 9 | 58 | 276 |
| 1920x1080 to 3840x2160 | 2 | 42 | 187 |
| Change to RGBA | 25 | 47 | 193 |
| Blur | 5 | 37 | 248 |

On the same laptop, we changed a video of 4 seconds from 1920x1080 to 1280x720 and wrote it as H.264. The browser encoded the video each time.

| Time in seconds | H.264 input | HEVC input |
| --- | --- | --- |
| Go decoder, `scale` | 39.5 | 37.0 |
| Browser decoder, `scale` | 22.0 | 17.5 |
| Browser decoder, `scale_webgpu` | 3.9 | 3.9 |

A software version of WebGPU is slower than the Go scaler: approximately 4 frames in a second against 7 on 4 processor cores. Thus the filters write a message if the browser has only such a version.

To measure again, add `-run '^$' -bench .` to the command for the tests.
