// Tests for the CineForm encoder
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

package cineform

import (
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
cfhd yuv422p10le 352x200 = 731c566e
cfhd yuv422p10le 352x200 -quality film2 = 6f8f6ccc
cfhd yuv422p10le 64x40 -quality film1.5 = cf629521
cfhd yuv422p10le 352x200 -quality high = 56fc0053
cfhd yuv422p10le 352x200 -quality low = c20b0b7e
cfhd gbrp12le 352x200 = a743149f
cfhd gbrp12le 352x200 -quality film1.5 = 91ace6e8
cfhd gbrp12le 32x32 -quality medium+ = 8025b080
cfhd gbrap12le 352x200 -quality film1+ = 6bb7b084
cfhd gbrap12le 352x200 -quality 11 = fccc7fa6
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 2) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
cfhd yuv422p10le 1x1 = 0
cfhd yuv422p10le 1x1 -quality low = 0
cfhd gbrp12le 1x1 = 0`)
}

// checkError encodes and decodes a picture, and compares the samples.
//
// Parameters:
//   - frame: the frame.
//   - options: the options.
//   - most: the largest permitted mean of the squared errors.
func checkError(t *testing.T, frame *avutil.Frame, options string, most float64) {
	t.Helper()
	packets, stream := codectest.EncodeVideo(t, "cfhd", options, []*avutil.Frame{frame})
	decoded := codectest.DecodePictures(t, stream, packets)
	if len(decoded) != 1 {
		t.Fatalf("%v %s: got %d pictures", frame.PixelFormat, options, len(decoded))
	}
	a, b := codectest.AppendImage(nil, frame), codectest.AppendImage(nil, decoded[0])
	if len(a) != len(b) {
		t.Fatalf("%v %s: the size changed", frame.PixelFormat, options)
	}
	sum := 0.0
	x, y := avutil.View[uint16](a), avutil.View[uint16](b)
	for i := range x {
		d := float64(x[i]) - float64(y[i])
		sum += d * d
	}
	if mean := sum / float64(len(x)); mean > most {
		t.Errorf("%v %dx%d %s: the mean of the squared errors is %.1f", frame.PixelFormat, frame.Width, frame.Height, options, mean)
	}
}

// TestDecoded decodes the output of the encoder. The heights are not always a multiple of 8, and some bands with a low frequency have an
// odd number of coefficients.
func TestDecoded(t *testing.T) {
	for format, most := range map[avutil.PixelFormat]float64{avutil.PixelFormatYUV422P10LE: 10, avutil.PixelFormatGBRP12LE: 120} {
		for _, width := range []int{48, 144, 352} {
			for _, height := range []int{32, 33, 40, 47, 200} {
				checkError(t, codectest.Pictures(format, width, height, 1)[0], "", most)
			}
		}
	}
}

// TestExtremes encodes the samples that give the largest coefficients.
func TestExtremes(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, format := range []avutil.PixelFormat{avutil.PixelFormatYUV422P10LE, avutil.PixelFormatGBRAP12LE} {
		frame := codectest.Pictures(format, 64, 40, 1)[0]
		most := uint16(1)<<format.Descriptor().Component[0].Depth - 1
		for _, plane := range frame.Data {
			row := avutil.View[uint16](plane)
			for i := range row {
				row[i] = most * uint16(random.IntN(2))
			}
		}
		packets, stream := codectest.EncodeVideo(t, "cfhd", "", []*avutil.Frame{frame})
		if len(codectest.DecodePictures(t, stream, packets)) != 1 {
			t.Errorf("%v: no picture", format)
		}
	}
}

// TestSplitters compares the filters with vectors with the portable ones.
func TestSplitters(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{1, 15, 16, 17, 100} {
		in := make([][]int16, 4)
		for i := range in {
			for range size {
				in[i] = append(in[i], int16(r.IntN(1<<14)-1<<13))
			}
		}
		check := func(name string, want, got []int16) {
			if !slices.Equal(got, want) {
				t.Errorf("%s with %d samples: got %v, want %v", name, size, got, want)
			}
		}
		want, got := make([]int16, size), make([]int16, size)
		for name, filter := range sum.All() {
			sumPlain(want, in[0], in[1])
			filter(got, in[0], in[1])
			check("sum "+name, want, got)
		}
		for name, filter := range detail.All() {
			detailPlain(want, in[0], in[1], in[2], in[3])
			filter(got, in[0], in[1], in[2], in[3])
			check("detail "+name, want, got)
		}
		for name, filter := range quarter.All() {
			want, got = slices.Clone(in[0]), slices.Clone(in[0])
			quarterPlain(want)
			filter(got)
			check("quarter "+name, want, got)
		}
	}
}

// FuzzEncoders encodes pictures with any samples.
func FuzzEncoders(f *testing.F) {
	f.Add(false, uint8(0), uint8(0), uint8(0), []byte{1, 2, 3, 200, 255, 0, 9})
	f.Add(true, uint8(4), uint8(3), uint8(33), []byte{255, 255, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 2})
	f.Fuzz(func(t *testing.T, isRGB bool, quality, width, height uint8, data []byte) {
		if len(data) == 0 {
			return
		}
		format := avutil.PixelFormatYUV422P10LE
		if isRGB {
			format = avutil.PixelFormatGBRAP12LE
		}
		frame, at := codectest.Pictures(format, 48+int(width%8)*16, 32+int(height%64), 1)[0], 0
		for _, plane := range frame.Data {
			for i := range plane {
				plane[i] = data[at%len(data)]
				at++
			}
		}
		packets, stream := codectest.EncodeVideo(t, "cfhd", "-quality "+qualities[int(quality)%len(qualities)], []*avutil.Frame{frame})
		if len(codectest.DecodePictures(t, stream, packets)) != 1 {
			t.Error("no picture")
		}
	})
}
