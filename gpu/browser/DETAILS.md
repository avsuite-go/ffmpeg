# Technical details: browser module

The module connects the port to the WebCodecs interface of a browser. All code is for `GOOS=js`. On other systems, the package has no effect.

## Files

| File | Contents |
| --- | --- |
| `value_js.go` | Exceptions, promises and memory of JavaScript |
| `session_js.go` | One `VideoDecoder` or `VideoEncoder`, with the queue of its results |
| `surface_js.go` | The type of device `webcodecs`, and the copy of pixels to and from a `VideoFrame` |
| `format_js.go` | The name of the codec and the configuration that a browser needs for a stream |
| `history_js.go` | The packets whose frames can still arrive |
| `decoder_js.go`, `encoder_js.go` | The decoders and the encoders |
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

## Tests

The command `tools/cmd/browserexec` runs a test in Chrome without a window:

```
export GOEXPERIMENT=simd
go build -o /tmp/browserexec ./tools/cmd/browserexec
GOOS=js GOARCH=wasm go test -exec /tmp/browserexec ./gpu/browser/...
```

The tests compare each frame with the result of the Go decoder. They also stop the browser at different packets, and make sure that the program gets each frame one time. Set `BROWSER_ACCELERATION=prefer-hardware` and `BROWSER_FLAGS=` to test the hardware.

## Speed

These values are for video with 1920x1080 pixels, in Chrome 159 on 4 processor cores. The computer has no video hardware, thus the browser used its own software.

| Decoder, frames in a second | Go | Browser, pixels in the program | Browser, frames in the browser |
| --- | --- | --- | --- |
| H.264 | 25 | 458 | 770 |
| VP9 | 7 | 255 | 366 |
| AV1 | 9 | 386 | 602 |

The Go code had no vector code for WebAssembly at this time. The encoders of the browser made 112 (H.264), 71 (VP9) and 96 (AV1) frames in a second. To copy a frame took 1.4 ms to the browser and 1.8 ms from the browser.

To measure again, add `-run '^$' -bench .` to the command for the tests.
