// Tests for the VC-3 (DNxHD and DNxHR) encoder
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

package dnxhd

import (
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// encoders has the encoders, their options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
// The C version without vector code stops with a memory error if a picture has 10 bits and a size that is not a multiple of 16.
const encoders = `
dnxhd yuv422p 1280x720 -b 90000000 = 4f43891a
dnxhd yuv422p10le 1280x720 -b 90000000 = bcc9810d
dnxhd yuv422p 1920x1080 -b 120000000 = c9b3c5da
dnxhd yuv422p 1920x1080 -b 120000000 -flags +ildct = dd022c40
dnxhd yuv422p 960x720 -b 42000000 -mbd rd -qmax 40 = ffc32672
dnxhd yuv422p 271x135 -profile dnxhr_lb = ec88fa12
dnxhd yuv422p 354x202 -profile dnxhr_sq -nitris_compat 1 = b757ca65
dnxhd yuv422p 271x135 -profile dnxhr_hq -mbd rd -qmax 20 = 1c81c294
dnxhd yuv422p10le 352x208 -profile dnxhr_hqx = 50bee887
dnxhd yuv444p10le 352x208 -profile dnxhr_444 = a65fbf48
dnxhd gbrp10le 352x208 -profile dnxhr_444 = 0f78c421
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
dnxhd yuv422p 1x1 -profile dnxhr_hq = 0
dnxhd yuv422p 1x1 -profile dnxhr_hq -mbd rd -qmax 16 = 0
dnxhd yuv422p10le 1x1 -profile dnxhr_hqx = 0
dnxhd yuv444p10le 1x1 -profile dnxhr_444 = 0`)
}

// randomBlock returns a block with numbers that have different sizes.
//
// Parameters:
//   - random: the source of the numbers.
//   - depth: the largest number of bits in a number.
func randomBlock(random *rand.Rand, depth int) (b blocks.Block) {
	for i := range b {
		b[i] = int16(random.IntN(1<<depth)-1<<(depth-1)) >> random.IntN(depth)
	}
	return b
}

// TestKernels compares all versions of the vector functions.
func TestKernels(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, c := range []struct {
		id    uint32
		depth int
	}{{1237, 8}, {1271, 10}, {1235, 10}} {
		s := &encoderSettings{format: formats[c.id], mostQuantizer: 1024}
		s.setFactors(c.depth, c.id == 1271)
		for q := 1; q < s.mostQuantizer; q++ {
			b, other := randomBlock(random, c.depth+4), randomBlock(random, c.depth+4)
			var want quantized
			quantizeAll(&want, &b, &s.factors[q][q&1], s.scale)
			for name, quantize := range quantizeLevels.All() {
				var got quantized
				if quantize(&got, &b, &s.factors[q][q&1], s.scale); got != want {
					t.Fatalf("%s: format %d, quantizer %d: got %v, want %v", name, c.id, q, got, want)
				}
			}
			sum := sumAllSquares(&b, &other)
			for name, squares := range sumSquares.All() {
				if got := squares(&b, &other); got != sum {
					t.Fatalf("%s: the sum of the squares is %d, want %d", name, got, sum)
				}
			}
		}
	}
}

// TestSize compares the calculated size of a block with the size in the bitstream.
func TestSize(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	for id, depth := range map[uint32]int{1237: 8, 1235: 10, 1271: 10} {
		c := newEncoderCodes(formats[id], depth)
		var ones factors
		for i := 1; i < len(ones); i++ {
			ones[i] = 1 << 16
		}
		for range 100 {
			var levels quantized
			var w bitio.Writer
			b := randomBlock(random, depth+4)
			quantizeAll(&levels, &b, &ones, 0)
			c.writeMean(&w, int(b[0]))
			c.write(&w, &b, &levels)
			if got, want := c.meanSize(int(b[0]))+c.size(&levels)+c.end.Length, w.Len(); got != want {
				t.Fatalf("format %d: got %d bits, want %d", id, got, want)
			}
		}
	}
}

// FuzzEncoders encodes pictures with any samples and decodes them.
func FuzzEncoders(f *testing.F) {
	f.Add(uint8(0), uint8(0), uint8(0), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(uint8(3), uint8(16), uint8(33), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	f.Fuzz(func(t *testing.T, kind, width, height uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		c := []struct {
			format  avutil.PixelFormat
			options string
		}{
			{avutil.PixelFormatYUV422P, "-profile dnxhr_hq"}, {avutil.PixelFormatYUV422P, "-profile dnxhr_hq -mbd rd -qmax 400"},
			{avutil.PixelFormatYUV422P10LE, "-profile dnxhr_hqx"}, {avutil.PixelFormatYUV444P10LE, "-profile dnxhr_444"},
		}[kind%4]
		frames := codectest.Pictures(c.format, 256+int(width), 120+int(height), 1)
		at := 0
		for _, plane := range frames[0].Data {
			for i := range plane {
				plane[i] = data[at%len(data)]
				at++
			}
			if c.format != avutil.PixelFormatYUV422P {
				samples := avutil.View[uint16](plane)
				for i := range samples {
					samples[i] &= 1<<10 - 1
				}
			}
		}
		packets, stream := codectest.EncodeVideo(t, "dnxhd", c.options, frames)
		if decoded := codectest.DecodePictures(t, stream, packets); len(decoded) != 1 {
			t.Fatalf("got %d pictures", len(decoded))
		}
	})
}
