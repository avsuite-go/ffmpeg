// Radiance HDR image encoder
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

// Ported to Go from libavcodec/hdrenc.c in FFmpeg 9.1.

package still

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "hdr", LongName: "HDR (Radiance RGBE format) image"},
		picture.Formats(avutil.PixelFormatGBRPF32LE),
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
			return hdrWriter{aspect: stream.SampleAspect}.write, nil
		})
}

// hdrWriter writes HDR files.
type hdrWriter struct{ aspect avutil.Rational }

// write writes a file. Refer to [picture.Writer].
func (w hdrWriter) write(out []byte, f *avutil.Frame) ([]byte, error) {
	aspect := float64(w.aspect.Den) / float64(w.aspect.Num)
	out = append(out, avutil.Format("#?RADIANCE\nSOFTWARE=lavc\nPIXASPECT=%f\nFORMAT=32-bit_rle_rgbe\n\n-Y %d +X %d\n", aspect, f.Height, f.Width)...)
	row := make([]byte, 4*f.Width)
	for y := range f.Height {
		var planes [3][]float32
		for i := range planes {
			planes[i] = avutil.View[float32](picture.Row(f, i, y))[:f.Width]
		}
		green, blue, red := planes[0], planes[1], planes[2]
		for x := range green {
			pixel := hdrPixel(red[x], green[x], blue[x])
			copy(row[4*x:4*x+4], pixel[:])
		}
		if f.Width < hdrLeastPacked || f.Width > hdrMostPacked {
			out = append(out, row...)
			continue
		}
		out = append(out, 2, 2, byte(f.Width>>8), byte(f.Width))
		for component := range 4 {
			out = appendHDRRuns(out, row[component:], f.Width)
		}
	}
	return out, nil
}

// hdrPixel converts a pixel to three values with 8 bits and a common exponent.
//
// Parameters:
//   - red, green, blue: the values.
func hdrPixel(red, green, blue float32) (pixel [4]byte) {
	const least, bias = 1e-32, 128
	largest := blue // This is not the function max, because it has a different result for values that are not numbers.
	if green > largest || largest != largest {
		largest = green
	}
	if red > green && red > blue {
		largest = red
	}
	if largest < least {
		return pixel
	}
	fraction, exponent := math.Frexp(float64(largest))
	scale := float32(fraction) * 256 / largest
	for i, v := range [3]float32{red, green, blue} {
		pixel[i] = clipFloat(float32(v * scale))
	}
	pixel[3] = byte(min(max(exponent+bias, 0), math.MaxUint8))
	return pixel
}

// clipFloat converts a value to 8 bits. The result is zero if the value is negative or not a number.
//
// Parameters:
//   - v: the value.
func clipFloat(v float32) byte {
	if v >= math.MaxUint8 {
		return math.MaxUint8
	}
	if v > 0 {
		return byte(v)
	}
	return 0
}

// appendHDRRuns compresses the values of a component.
//
// Parameters:
//   - out: the function appends the result to it.
//   - row: the pixels, starting with the component.
//   - width: the number of pixels.
func appendHDRRuns(out, row []byte, width int) []byte {
	const leastRun, longestRun, mostDifferent = 4, 127, 128
	for at := 0; at < width; {
		// Find the next run that is sufficiently long.
		start, run, last := at, 0, 0
		for run < leastRun && start < width {
			start += run
			last, run = run, 1
			for start+run < width && run < longestRun && row[start*4] == row[(start+run)*4] {
				run++
			}
		}
		if last > 1 && last == start-at { // There is only one short run before it.
			out = append(out, byte(mostDifferent+last), row[at*4])
			at = start
		}
		for at < start {
			count := min(mostDifferent, start-at)
			out = append(out, byte(count))
			for ; count > 0; count-- {
				out = append(out, row[at*4])
				at++
			}
		}
		if run >= leastRun {
			out = append(out, byte(mostDifferent+run), row[start*4])
			at += run
		}
	}
	return out
}
