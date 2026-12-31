// Tests for the Apple ProRes encoders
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

package prores

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
prores yuv422p10le 354x202 = ea691707
prores yuv422p10le 320x192 -profile 0 = 8bf5c0be
prores yuv422p10le 320x192 -profile 1 -flags +ildct = 53a6f6b0
prores_aw yuv422p10le 354x202 -profile 3 -flags +ildct = ada746e6
prores_aw yuv444p10le 354x202 = ee70ddfe
prores_aw yuva444p10le 102x67 -profile 5 = cea69fe2
prores_ks yuv422p10le 354x202 = 00bb3aeb
prores_ks yuv422p10le 354x202 -profile lt -bits_per_mb 128 = 426e4117
prores_ks yuv422p10le 354x202 -profile proxy -flags +ildct = c79127e9
prores_ks yuv422p10le 17x33 -profile standard -flags +ildct = 512628a2
prores_ks yuv422p10le 101x67 -q 7 = 336ec7f3
prores_ks yuv444p10le 101x67 -quant_mat default -mbs_per_slice 2 = aca13e75
prores_ks yuva444p10le 101x67 = 66c69a22
prores_ks yuva444p10le 101x67 -profile 4444xq -alpha_bits 8 = 881fec70
prores_ks yuva444p10le 101x67 -alpha_bits 0 = 7a5f3bd8
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, "prores yuv422p10le 1x1 = 0\nprores_ks yuv422p10le 1x1 = 0\nprores_ks yuva444p10le 1x1 = 0")
}

// TestQuantizer compares all versions of the quantizer with a division.
func TestQuantizer(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	var c coefficients
	for q := 1; q <= largestQuantizer; q++ {
		c.count = 2 << (q % 5)
		for i := range c.rows {
			for n := range c.rows[i] {
				c.rows[i][n] = int16(random.IntN(1<<16) - 1<<15)
				c.rows[i][n] = max(c.rows[i][n]>>random.IntN(14), -1<<15+1)
			}
		}
		matrix := &matrices[q%len(matrices)]
		d := newDivisors(matrix, &interlacedOrder, q)
		for name, quantize := range quantizeLevels.All() {
			var got quantized
			remainders, want := quantize(&got, &c, &d), 0
			for i := 1; i < len(c.rows); i++ {
				divisor := int(matrix[interlacedOrder[i]]) * q
				for n, v := range c.rows[i][:c.count] {
					size := max(int(v), -int(v))
					want += size % divisor
					if level := int(got.sizes[i][n]); level != size/divisor || (level != 0) != (got.others[i]>>n&1 != 0) {
						t.Fatalf("%s: %d / %d = %d", name, size, divisor, level)
					}
				}
				if c.count < mostBlocks && got.others[i]>>c.count != 0 {
					t.Fatalf("%s: the row has coefficients after the last block", name)
				}
			}
			if remainders != want {
				t.Fatalf("%s: the sum of the remainders is %d, want %d", name, remainders, want)
			}
		}
	}
}

// TestMeasure compares the calculated size of a plane with the size in the bitstream.
func TestMeasure(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	w := writer{settings: &settings{}}
	var c coefficients
	for _, c.count = range []int{2, 4, 8, 16, 32} {
		for i := range c.rows {
			for n := range c.rows[i] {
				c.rows[i][n] = int16(random.IntN(1<<15)-1<<14) >> random.IntN(15)
			}
		}
		d := newDivisors(&matrices[lightMatrix], &progressiveOrder, 3)
		quantizeAll(&w.levels, &c, &d)
		writePlane(&w.bits, &c, &w.levels, d.first())
		if got, want := measurePlane(&c, &w.levels, d.first(), math.MaxInt), w.bits.Len(); got != want {
			t.Errorf("%d blocks: got %d bits, want %d", c.count, got, want)
		}
		w.bits.Truncate(0)
	}
}

// FuzzEncoders encodes pictures with any samples and decodes them.
func FuzzEncoders(f *testing.F) {
	f.Add(uint8(0), uint8(40), uint8(20), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(uint8(7), uint8(16), uint8(33), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	f.Fuzz(func(t *testing.T, kind, width, height uint8, data []byte) {
		if len(data) == 0 || width == 0 || height == 0 {
			return
		}
		name, format, options := "prores_ks", support.PixelFormats[int(kind>>1)%len(support.PixelFormats)], ""
		if kind&1 != 0 {
			name, width = "prores", (width+1)&^1|2
		}
		if kind&8 != 0 {
			options = "-flags +ildct"
		}
		frames := codectest.Pictures(format, int(width), int(height), 1)
		at := 0
		for _, plane := range frames[0].Data {
			samples := avutil.View[uint16](plane)
			for i := range samples {
				samples[i] = uint16(data[at%len(data)]) << (at % 3)
				at++
			}
		}
		packets, stream := codectest.EncodeVideo(t, name, options, frames)
		if decoded := codectest.DecodePictures(t, stream, packets); len(decoded) != 1 {
			t.Fatalf("got %d pictures", len(decoded))
		}
	})
}
