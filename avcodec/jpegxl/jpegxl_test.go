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

package jpegxl

import (
	_ "embed"
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/picturetest"
)

// archive has small files without loss. FFmpeg in C made them with libjxl.
const archive = "testdata/pictures.zip"

// list has the results of FFmpeg in C.
//
//go:embed testdata/pictures.txt
var list string

// TestPictures compares the decoders with the results of the C version. The C version of the other tests has no libjxl.
func TestPictures(t *testing.T) { picturetest.CheckSummaries(t, archive, list) }

// FuzzPictures decodes damaged pictures.
func FuzzPictures(f *testing.F) { picturetest.Fuzz(f, archive) }

// BenchmarkPictures measures the speed of the decoders.
func BenchmarkPictures(b *testing.B) {
	picturetest.Benchmark(b, archive, "jpegxl/rgb24.jxl", "jpegxl_anim/rgba.jxl")
}

// formats has all pixel formats of the encoders.
var formats = []avutil.PixelFormat{
	avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGBA64LE, avutil.PixelFormatRGBF32LE,
	avutil.PixelFormatRGBAF32LE, avutil.PixelFormatGRAY8, avutil.PixelFormatYA8, avutil.PixelFormatGRAY16LE, avutil.PixelFormatYA16LE,
	avutil.PixelFormatGRAYF32LE,
}

// newPictures returns frames for a format.
//
// Parameters:
//   - format: the format.
//   - count: the number of frames.
func newPictures(format avutil.PixelFormat, count int) []*avutil.Frame {
	const width, height = 67, 45
	frames := codectest.Pictures(format, width, height, count)
	if format.Descriptor().Flags&avutil.PixelFloat != 0 {
		for _, f := range frames {
			samples := avutil.View[float32](f.Data[0])
			for i := range samples {
				samples[i] = float32(i%97) / 96
			}
		}
	}
	return frames
}

// TestLossless makes sure that no sample changes.
func TestLossless(t *testing.T) {
	for _, format := range formats {
		for name, count := range map[string]int{"libjxl": 1, "libjxl_anim": 3} {
			t.Run(name+" "+format.String(), func(t *testing.T) {
				t.Parallel()
				frames := newPictures(format, count)
				packets, stream := codectest.EncodeVideo(t, name, "-distance 0", frames)
				decoded := codectest.DecodePictures(t, stream, join(packets))
				if len(decoded) != count {
					t.Fatalf("got %d frames, not %d", len(decoded), count)
				}
				for i, f := range decoded {
					if !codectest.SamePixels(frames[i], f) {
						t.Errorf("the samples of frame %d changed", i)
					}
				}
			})
		}
	}
}

// join returns one packet with the data of all packets.
//
// Parameters:
//   - packets: the packets.
func join(packets []avcodec.Packet) []avcodec.Packet {
	all := avcodec.Packet{Key: true}
	for i := range packets {
		all.Data = append(all.Data, packets[i].Data...)
	}
	return []avcodec.Packet{all}
}

// TestLossy makes sure that a larger distance gives a smaller file with a larger error.
func TestLossy(t *testing.T) {
	frames := codectest.StillPictures(avutil.PixelFormatRGB24, 160, 120, 1)
	size, oldError := math.MaxInt, 0.0
	for _, options := range []string{"-distance 0.5", "-q 80", "-distance 6", "-q 5"} {
		packets, stream := codectest.EncodeVideo(t, "libjxl", options, frames)
		f := codectest.DecodePictures(t, stream, packets)[0]
		sum := 0.0
		for i, v := range f.Data[0][:3*160] {
			d := float64(v) - float64(frames[0].Data[0][i])
			sum += d * d
		}
		if n := len(packets[0].Data); n >= size || sum <= oldError {
			t.Errorf("%s: %d bytes with the error %.0f, after %d bytes with the error %.0f", options, n, sum, size, oldError)
		}
		size, oldError = len(packets[0].Data), sum
	}
}

// TestColors makes sure that a file keeps the color properties and the number of bits.
func TestColors(t *testing.T) {
	for _, color := range []avutil.Color{
		{Primaries: avutil.PrimariesBT709, Transfer: avutil.TransferIEC6196621},
		{Primaries: avutil.PrimariesBT2020, Transfer: avutil.TransferSMPTE2084},
		{Primaries: avutil.PrimariesSMPTE432, Transfer: avutil.TransferAribStdB67},
		{Primaries: avutil.PrimariesSMPTE431, Transfer: avutil.TransferLinear},
		{Primaries: avutil.PrimariesBT470BG, Transfer: avutil.TransferGamma22},
		{Primaries: avutil.PrimariesSMPTE170M, Transfer: avutil.TransferGamma28},
		{Primaries: avutil.PrimariesFilm, Transfer: avutil.TransferBT709},
	} {
		for _, options := range []string{"-distance 0", "-distance 1"} {
			frames := codectest.Pictures(avutil.PixelFormatRGB48LE, 16, 16, 1)
			frames[0].Color = color
			packets, stream := codectest.EncodeVideo(t, "libjxl", options, frames)
			f := codectest.DecodePictures(t, stream, packets)[0]
			if f.Color.Primaries != color.Primaries || f.Color.Transfer != color.Transfer || f.Color.Range != avutil.RangeFull {
				t.Errorf("%s: got the color properties %+v, not %+v", options, f.Color, color)
			}
		}
	}
}

// TestRefusedOptions makes sure that an option that the library does not have gives an error.
func TestRefusedOptions(t *testing.T) {
	d, err := avcodec.EncoderByName("libjxl")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"modular", "xyb"} {
		value := map[string]string{"modular": "1", "xyb": "0"}[name]
		frames := avcodec.Parameters{Type: avcodec.Video, PixelFormat: avutil.PixelFormatRGB24, Width: 8, Height: 8}
		if _, err := d.New(&frames, avutil.NewOptions(map[string]string{name: value})); err == nil {
			t.Errorf("no error for the option %s with loss", name)
		}
	}
}

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
libjxl rgb24 1x1 = 0
libjxl rgb24 1x1 -effort 3 = 0
libjxl rgb24 1x1 -distance 0 = 0`)
}
