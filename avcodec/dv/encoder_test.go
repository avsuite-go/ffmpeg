// Tests of the DV encoder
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

package dv

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
dvvideo yuv411p 720x480 -dct int = e6ca428c
dvvideo yuv411p 720x480 -dct int -flags +ildct = e6ca428c
dvvideo yuv420p 720x576 -dct int -flags +ildct -quant_deadzone 40 = 4cb17ec3
dvvideo yuv411p 720x576 -dct int = 1c81faba
dvvideo yuv422p 720x480 -dct int -flags +ildct -ildctcmp vsse = 31d99c3a
dvvideo yuv422p 720x576 -dct int = 44a299ad
dvvideo yuv422p 1280x1080 -dct int -flags +ildct = 5dc850fa
dvvideo yuv422p 1440x1080 -dct int = ef1db636
dvvideo yuv422p 960x720 -dct int -threads 1 = a2bf7f49
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// noise returns a picture with random pixels. Most of its segments have more bits than the format permits, thus the encoder must
// remove coefficients.
//
// Parameters:
//   - p: the format of the video.
func noise(p *Profile) *avutil.Frame {
	random := rand.New(rand.NewPCG(1, 2))
	f := codectest.Pictures(p.Format, p.Width, p.Height, 1)[0]
	for _, plane := range f.Data {
		for i := range plane {
			plane[i] = byte(random.Uint32()) >> 7 * 255
		}
	}
	return f
}

// TestNoise encodes and decodes noise. The mean values of the blocks must remain correct.
func TestNoise(t *testing.T) {
	const size, limit = 8, 6
	for i := range profiles {
		p := &profiles[i]
		if p.Width == 1280 || p.Divisor != 25 {
			continue // The function codectest.EncodeVideo gives only 25 frames in one second.
		}
		f := noise(p)
		packets, stream := codectest.EncodeVideo(t, "dvvideo", "-flags +ildct", []*avutil.Frame{f})
		got := codectest.DecodePictures(t, stream, packets)[0]
		if got.PixelFormat != f.PixelFormat {
			t.Fatalf("%dx%d: the format is %v, not %v", p.Width, p.Height, got.PixelFormat, f.PixelFormat)
		}
		for _, at := range []int{0, 320, 648} {
			var sums [2]int
			for j, frame := range []*avutil.Frame{f, got} {
				for y := range size {
					for _, v := range frame.Data[0][y*frame.Linesize[0]+at:][:size] {
						sums[j] += int(v)
					}
				}
			}
			if d := (sums[0] - sums[1]) / (size * size); max(d, -d) > limit {
				t.Errorf("%dx%d: the mean value of the block at %d changed by %d", p.Width, p.Height, at, d)
			}
		}
	}
}

// BenchmarkEncoder measures the speed with one thread.
func BenchmarkEncoder(b *testing.B) {
	for _, i := range []int{1, 4, 6} {
		p := &profiles[i]
		b.Run(fmt.Sprintf("%dx%d %v", p.Width, p.Height, p.Format), func(b *testing.B) {
			frames := codectest.Pictures(p.Format, p.Width, p.Height, 1)
			b.SetBytes(int64(len(codectest.AppendImage(nil, frames[0]))))
			for b.Loop() {
				codectest.EncodeVideo(b, "dvvideo", "-threads 1", frames)
			}
		})
	}
}
