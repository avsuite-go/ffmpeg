// Tests for the FFV1 encoder
//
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

package ffv1_test

import (
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
// FFmpeg writes incorrect files for noise with 32 bits. Thus [TestLossless] has the tests for this format.
const encoders = `
ffv1 yuv420p 354x202 = 274d0fbb
ffv1 yuv420p 354x202 -coder range_def -context 1 = be1e7507
ffv1 yuv420p 354x202 -coder range_tab -slices 6 = b67d3952
ffv1 yuv422p 354x202 -level 1 = 8c4f6281
ffv1 yuv422p 354x202 -level 1 -coder range_tab = d80e6ebd
ffv1 yuv410p 101x67 -level 4 -strict -2 = 170fcb4d
ffv1 yuva444p10le 354x202 = 3146f459
ffv1 yuv444p16le 354x202 -qtable 1 = e6bf4223
ffv1 gray 354x202 -level 4 -strict -2 = 67093ee3
ffv1 gray16le 354x202 -context 1 = 0695d678
ffv1 ya8 354x202 -coder range_tab = dd584dbf
ffv1 bgr0 354x202 = dc24eb3c
ffv1 bgra 354x202 -level 4 -strict -2 -coder range_tab = 9a96aeac
ffv1 gbrp10le 354x202 = 85b95a8b
ffv1 gbrap12le 354x202 -level 4 -strict -2 = 836f88b9
ffv1 gbrp16le 354x202 = fd39278d
ffv1 rgba64le 354x202 -level 4 -strict -2 = c949c69b
ffv1 rgb48le 1280x720 -slices 24 = d658cf0e
ffv1 bayer_rggb16le 354x202 -level 4 -strict -2 = cd8f332d
ffv1 yaf16le 354x202 -level 4 -strict -2 -coder range_tab = 19709671
ffv1 gbrpf16le 354x202 -level 4 -strict -2 = dad72910
ffv1 gbrpf16le 354x202 -level 4 -strict -2 -remap_mode 1 -coder range_tab = 17a5351d
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
ffv1 yuv422p 1x1 = 0
ffv1 yuv422p 1x1 -coder range_tab = 0
ffv1 yuv422p10le 1x1 = 0
ffv1 bgr0 1x1 = 0
ffv1 gbrp10le 1x1 = 0
ffv1 gbrpf16le 1x1 -level 4 -strict -2 = 0
ffv1 gbrpf32le 1x1 -level 4 -strict -2 = 0`)
}

// losslessOptions has different methods of the encoder for [checkLossless].
var losslessOptions = []string{
	"-level 1", "-level 3", "-level 3 -coder range_def -context 1", "-level 3 -coder range_tab -g 1", "-level 4 -strict -2",
	"-level 4 -strict -2 -coder range_tab -slices 6", "-level 4 -strict -2 -coder range_def -remap_optimizer 5",
	"-level 4 -strict -2 -coder range_tab -remap_optimizer 1",
}

// losslessFormats has the formats for [checkLossless].
var losslessFormats = []avutil.PixelFormat{
	avutil.PixelFormatYUV420P, avutil.PixelFormatYUVA444P, avutil.PixelFormatYUV422P16LE, avutil.PixelFormatGRAY16LE, avutil.PixelFormatYA8,
	avutil.PixelFormatBGR0, avutil.PixelFormatBGRA, avutil.PixelFormatGBRP16LE, avutil.PixelFormatGBRAP16LE, avutil.PixelFormatBAYERRGGB16LE,
	avutil.PixelFormatGRAYF16LE, avutil.PixelFormatYAF16LE, avutil.PixelFormatGBRPF16LE, avutil.PixelFormatGBRPF32LE,
}

// checkLossless encodes and decodes two frames, and compares the samples.
//
// Parameters:
//   - format, options: the format and the options of the encoder. The function ignores a combination that is not possible.
//   - width, height: the size.
//   - fill: changes the bytes of a plane.
func checkLossless(t *testing.T, format avutil.PixelFormat, options string, width, height int, fill func(plane []byte)) {
	if isNew := format.Descriptor().Flags&(avutil.PixelFloat|avutil.PixelBayer) != 0; isNew && options[len("-level ")] != '4' {
		return
	}
	frames := codectest.Pictures(format, width, height, 2)
	for _, f := range frames {
		for _, plane := range f.Data {
			fill(plane)
		}
		if format == avutil.PixelFormatBGR0 {
			for i := 3; i < len(f.Data[0]); i += 4 {
				f.Data[0][i] = 0 // The decoder does not know the bytes that the format does not use.
			}
		}
	}
	packets, stream := codectest.EncodeVideo(t, "ffv1", options, frames)
	decoded := codectest.DecodePictures(t, stream, packets)
	if len(decoded) != len(frames) {
		t.Fatalf("got %d pictures, want %d", len(decoded), len(frames))
	}
	for i := range decoded {
		if !codectest.SamePixels(frames[i], decoded[i]) {
			t.Fatalf("%v %dx%d %s: the samples of picture %d changed", format, width, height, options, i)
		}
	}
}

// TestLossless decodes pictures that have a constant color, only a small number of colors, or noise.
func TestLossless(t *testing.T) {
	for name, mask := range map[string]byte{"constant": 0, "simple": 0x11, "noise": 0xFF} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			random := rand.New(rand.NewPCG(1, 2))
			for _, format := range losslessFormats {
				for _, options := range losslessOptions {
					checkLossless(t, format, options, 66, 34, func(plane []byte) {
						for i := range plane {
							plane[i] = byte(random.Uint32()) & mask
						}
					})
				}
			}
		})
	}
}

// FuzzEncoders encodes pictures with any samples and compares the decoded samples.
func FuzzEncoders(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), uint8(0), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(uint8(13), uint8(6), uint8(16), uint8(33), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	f.Fuzz(func(t *testing.T, format, options, width, height uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		at := 0
		checkLossless(t, losslessFormats[int(format)%len(losslessFormats)], losslessOptions[int(options)%len(losslessOptions)],
			32+int(width)&^1, 32+int(height)&^1, func(plane []byte) {
				for i := range plane {
					plane[i] = data[at%len(data)]
					at++
				}
			})
	})
}
