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
	"errors"
	"maps"
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

const testWidth, testHeight = 192, 112

// testFrame returns a frame with a gradient that moves.
//
// Parameters:
//   - tb: the test.
//   - width, height: the size.
//   - index: the number of the frame.
func testFrame(tb testing.TB, width, height, index int) *avutil.Frame {
	tb.Helper()
	f := &avutil.Frame{PixelFormat: avutil.PixelFormatYUV420P, Width: width, Height: height, PTS: int64(index), Duration: 1}
	if err := f.AllocateImage(); err != nil {
		tb.Fatal(err)
	}
	for p, plane := range f.Data {
		for y := range f.PixelFormat.Descriptor().PlaneHeight(p, height) {
			row := plane[y*f.Linesize[p]:][:f.Linesize[p]]
			for x := range row {
				row[x] = byte(128 + 80*math.Sin(float64(x+2*index)/17+float64(p))*math.Cos(float64(y-index)/13))
			}
		}
	}
	return f
}

// openEncoder makes an encoder. It skips the test if the browser does not have the encoder.
//
// Parameters:
//   - tb: the test.
//   - name: the name of the encoder.
//   - frames: the format of the frames.
//   - options: the options.
func openEncoder(tb testing.TB, name string, frames avcodec.Parameters, options map[string]string) avcodec.Encoder {
	tb.Helper()
	descriptor, err := avcodec.EncoderByName(name)
	if err != nil {
		tb.Fatal(err)
	}
	maps.Copy(options, testAcceleration())
	e, err := avcodec.OpenEncoder(descriptor, &frames, testBase, avutil.NewOptions(options))
	if err != nil {
		// Not all browsers have an encoder for HEVC, or a constant quantizer for H.264.
		if errors.Is(err, avutil.ErrUnsupported) && (len(testAcceleration()) > 0 || name == "hevc_webcodecs" || name == "h264_webcodecs" && options["qp"] != "") {
			tb.Skip(err)
		}
		tb.Fatal(err)
	}
	tb.Cleanup(func() { avcodec.Close(e) })
	return e
}

// encode encodes frames. It returns copies of the packets.
//
// Parameters:
//   - tb: the test.
//   - e: the encoder.
//   - frames: the frames.
func encode(tb testing.TB, e avcodec.Encoder, frames []*avutil.Frame) (packets []*avcodec.Packet) {
	tb.Helper()
	for _, f := range append(frames, nil) {
		err := e.Encode(f, func(p *avcodec.Packet) error {
			packets = append(packets, p.Share())
			return nil
		})
		if err != nil {
			tb.Fatal(err)
		}
	}
	return packets
}

// quality returns the peak signal-to-noise ratio of two images in decibels.
//
// Parameters:
//   - got, want: the samples.
func quality(got, want []byte) float64 {
	sum := 0.0
	for i := range got {
		d := float64(got[i]) - float64(want[i])
		sum += d * d
	}
	return 10 * math.Log10(255*255*float64(len(got))/max(sum, 1e-9))
}

// TestEncode encodes frames with the browser and decodes the packets with the decoders in Go.
func TestEncode(t *testing.T) {
	const count, group = 24, 10
	device := openDevice(t)
	pool, err := device.NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatWEBCODECS, Contents: avutil.PixelFormatYUV420P, Width: testWidth, Height: testHeight,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Release()
	for _, id := range []avcodec.ID{avcodec.H264, avcodec.HEVC, avcodec.VP9, avcodec.AV1} {
		for _, test := range []struct {
			name     string
			inDevice bool
			options  map[string]string
		}{
			{"rate", false, map[string]string{}},
			{"device", true, map[string]string{"flags": "+global_header"}},
			{"header", false, map[string]string{"flags": "+global_header", "rc": "cbr"}},
			{"quantizer", false, map[string]string{"qp": "20"}},
		} {
			t.Run(string(id)+"/"+test.name, func(t *testing.T) {
				format := avcodec.Parameters{
					Type: avcodec.Video, PixelFormat: avutil.PixelFormatYUV420P, Width: testWidth, Height: testHeight, FrameRate: avutil.Rational{Num: 25, Den: 1},
				}
				var frames []*avutil.Frame
				var want [][]byte
				for i := range count {
					f := testFrame(t, testWidth, testHeight, i)
					want = append(want, codectest.AppendImage(nil, f))
					if test.inDevice {
						uploaded, err := pool.Upload(f)
						if err != nil {
							t.Fatal(err)
						}
						f.Release()
						f = uploaded
						format.PixelFormat, format.Pool, format.Device = avutil.PixelFormatWEBCODECS, pool, device
					}
					defer f.Release()
					frames = append(frames, f)
				}
				test.options["g"] = "10"
				e := openEncoder(t, string(id)+"_webcodecs", format, test.options)
				packets := encode(t, e, frames)
				if len(packets) != count {
					t.Fatalf("%d packets instead of %d", len(packets), count)
				}
				size := 0
				for i, p := range packets {
					if p.PTS != int64(i) || p.DTS != int64(i) || p.Duration != 1 || p.Key != (i%group == 0) {
						t.Errorf("packet %d has the times %d, %d and %d, and key is %t", i, p.PTS, p.DTS, p.Duration, p.Key)
					}
					size += len(p.Data)
				}
				stream := *e.Parameters()
				if global := test.options["flags"] != ""; global != (len(stream.Extradata) > 0) && id != avcodec.VP9 {
					t.Errorf("the extradata has %d bytes", len(stream.Extradata))
				}
				stream.Device, stream.Pool = nil, nil
				got, err := decode(t, open(t, stream), packets)
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != count {
					t.Fatalf("%d frames instead of %d", len(got), count)
				}
				worst := math.Inf(1)
				for i := range got {
					worst = min(worst, quality(got[i].pixels, want[i]))
				}
				t.Logf("%d bytes, %.1f dB", size, worst)
				if worst < 30 {
					t.Error("the quality is too low")
				}
			})
		}
	}
}

// TestEncoderOptions examines options with incorrect values.
func TestEncoderOptions(t *testing.T) {
	descriptor, err := avcodec.EncoderByName("h264_webcodecs")
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"rc": "best", "profile": "low", accelerationOption: "yes", "qp": "52"} {
		format := avcodec.Parameters{Type: avcodec.Video, PixelFormat: avutil.PixelFormatYUV420P, Width: 64, Height: 64}
		if e, err := descriptor.New(&format, avutil.NewOptions(map[string]string{name: value})); err == nil {
			avcodec.Close(e)
			t.Errorf("the option %s accepts %s", name, value)
		}
	}
}
