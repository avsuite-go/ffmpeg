// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

package browser

import (
	"strings"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const benchWidth, benchHeight, benchFrames = 1920, 1080, 30

// BenchmarkDecode decodes video with the decoders in Go and with the browser. The browser encodes the video first. The case "device" keeps
// the frames in the device, and the other cases give the pixels to the program.
func BenchmarkDecode(b *testing.B) {
	device := openDevice(b)
	for _, id := range []avcodec.ID{avcodec.H264, avcodec.HEVC, avcodec.VP9, avcodec.AV1} {
		b.Run(string(id), func(b *testing.B) {
			packets, stream := benchVideo(b, id, benchInput(b))
			for _, kind := range []string{"go", "browser", "device"} {
				b.Run(kind, func(b *testing.B) {
					for b.Loop() {
						s := stream
						if kind != "go" {
							s.Device = device
						}
						d := open(b, s)
						count := 0
						for _, p := range append(packets, nil) {
							err := d.Decode(p, func(f *avutil.Frame) error {
								count++
								if kind != "browser" {
									return nil
								}
								copied, err := f.Download(avutil.PixelNone)
								if err == nil {
									copied.Release()
								}
								return err
							})
							if err != nil {
								b.Fatal(err)
							}
						}
						if count != len(packets) {
							b.Fatalf("%d frames instead of %d", count, len(packets))
						}
					}
					reportRate(b, len(packets))
				})
			}
		})
	}
}

// reportRate shows the number of frames in a second.
//
// Parameters:
//   - b: the benchmark.
//   - frames: the number of frames in one operation.
func reportRate(b *testing.B, frames int) {
	b.ReportMetric(float64(b.N*frames)/b.Elapsed().Seconds(), "frames/s")
}

// benchInput returns the frames that the benchmarks encode.
//
// Parameters:
//   - b: the benchmark.
func benchInput(b *testing.B) (frames []*avutil.Frame) {
	for i := range benchFrames {
		f := testFrame(b, benchWidth, benchHeight, i)
		b.Cleanup(f.Release)
		frames = append(frames, f)
	}
	return frames
}

// benchVideo encodes frames. The results are the packets and the format of the stream.
//
// Parameters:
//   - b: the benchmark.
//   - id: the codec.
//   - frames: the frames.
func benchVideo(b *testing.B, id avcodec.ID, frames []*avutil.Frame) ([]*avcodec.Packet, avcodec.Parameters) {
	b.Helper()
	format := avcodec.Parameters{
		Type: avcodec.Video, PixelFormat: avutil.PixelFormatYUV420P, Width: benchWidth, Height: benchHeight, FrameRate: avutil.Rational{Num: 25, Den: 1},
	}
	e := openEncoder(b, string(id)+"_webcodecs", format, map[string]string{"b": "8000000"})
	packets := encode(b, e, frames)
	return packets, *e.Parameters()
}

// BenchmarkEncode encodes video with the browser.
func BenchmarkEncode(b *testing.B) {
	for _, id := range []avcodec.ID{avcodec.H264, avcodec.HEVC, avcodec.VP9, avcodec.AV1} {
		b.Run(string(id), func(b *testing.B) {
			frames := benchInput(b)
			for b.Loop() {
				benchVideo(b, id, frames)
			}
			reportRate(b, benchFrames)
		})
	}
}

// BenchmarkTransfer copies frames to the device and back.
func BenchmarkTransfer(b *testing.B) {
	device := openDevice(b)
	pool, err := device.NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatWEBCODECS, Contents: avutil.PixelFormatYUV420P, Width: benchWidth, Height: benchHeight,
	}, 0)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Release()
	frame := testFrame(b, benchWidth, benchHeight, 0)
	defer frame.Release()
	b.Run("upload", func(b *testing.B) {
		for b.Loop() {
			f, err := pool.Upload(frame)
			if err != nil {
				b.Fatal(err)
			}
			f.Release()
		}
	})
	copied, err := pool.Upload(frame)
	if err != nil {
		b.Fatal(err)
	}
	defer copied.Release()
	b.Run("download", func(b *testing.B) {
		for b.Loop() {
			f, err := copied.Download(avutil.PixelNone)
			if err != nil {
				b.Fatal(err)
			}
			f.Release()
		}
	})
}

// BenchmarkFilter changes frames with the filters in Go and with WebGPU. The case "copied" copies the frames to the browser and back, and
// the case "device" keeps them in the browser.
func BenchmarkFilter(b *testing.B) {
	frames := benchInput(b)
	pool, err := openDevice(b).NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatWEBCODECS, Contents: avutil.PixelFormatYUV420P, Width: benchWidth, Height: benchHeight,
	}, 0)
	if err != nil {
		b.Fatal(err)
	}
	defer pool.Release()
	var uploaded []*avutil.Frame
	for _, f := range frames {
		u, err := pool.Upload(f)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(u.Release)
		uploaded = append(uploaded, u)
	}
	for _, test := range []struct{ name, usual, graphics string }{
		{"smaller", "scale=1280:720", "scale_webgpu=1280:720"},
		{"larger", "scale=3840:2160", "scale_webgpu=3840:2160"},
		{"rgb", "scale,format=rgba", "scale_webgpu=format=rgba"},
		{"blur", "gblur=2", "gblur_webgpu=2:size=13"},
	} {
		for _, kind := range []struct {
			name, text string
			frames     []*avutil.Frame
		}{
			{"go", test.usual, frames}, {"copied", "hwupload," + test.graphics + ",hwdownload,format=yuv420p|rgba", frames},
			{"device", test.graphics, uploaded},
		} {
			if test.name == "rgb" {
				kind.text = strings.Replace(kind.text, "yuv420p|", "", 1)
			}
			b.Run(test.name+"/"+kind.name, func(b *testing.B) {
				for b.Loop() {
					filterFrames(b, kind.text, kind.frames, func(*avutil.Frame) error { return nil })
				}
				reportRate(b, benchFrames)
			})
		}
	}
}
