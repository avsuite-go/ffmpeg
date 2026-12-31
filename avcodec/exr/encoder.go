// OpenEXR image encoder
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

// Ported to Go from libavcodec/exrenc.c in FFmpeg 9.1.

package exr

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
	"github.com/avsuite-go/ffmpeg/internal/half"
)

func init() {
	support := picture.Formats(avutil.PixelFormatGRAYF32LE, avutil.PixelFormatGBRPF32LE, avutil.PixelFormatGBRAPF32LE)
	support.Alphas = []avutil.AlphaMode{avutil.AlphaPremultiplied}
	picture.RegisterWriter(avcodec.Descriptor{Name: "exr", LongName: "OpenEXR image", Options: []string{"compression", "format", "gamma"}}, support, openWriter)
}

// writer writes OpenEXR files.
type writer struct {
	stream      avcodec.Parameters
	compression compression
	kind        sample
	gamma       float32
	names       string // The names of the channels, each with one letter.
	planes      []int  // The planes of the frame for the channels.
}

// openWriter makes the function that writes the pictures. Refer to [picture.OpenWriter].
func openWriter(stream *avcodec.Parameters, o *avutil.Options) (picture.Writer, error) {
	w := &writer{
		stream: *stream,
		compression: compression(o.NamedInt("compression", int(compressionRaw), int(compressionRaw), int(compressionZIP16), map[string]int{
			"none": int(compressionRaw), "rle": int(compressionRLE), "zip1": int(compressionZIP1), "zip16": int(compressionZIP16),
		})),
		kind: sample(o.NamedInt("format", int(sampleFloat), int(sampleHalf), int(sampleFloat), map[string]int{
			"half": int(sampleHalf), "float": int(sampleFloat),
		})),
		gamma: float32(o.Float("gamma", 1, 0.001, math.MaxFloat32)),
	}
	// The channels are in alphabetical order.
	switch stream.PixelFormat.Descriptor().Components {
	case 1:
		w.names, w.planes = "Y", []int{0}
	case 3:
		w.names, w.planes = "BGR", []int{1, 0, 2}
	default:
		w.names, w.planes = "ABGR", []int{3, 1, 0, 2}
	}
	return w.write, nil
}

// write writes a file. Refer to [picture.Writer].
func (w *writer) write(out []byte, f *avutil.Frame) ([]byte, error) {
	start := len(out)
	out = w.appendHeader(out)
	rows := blockRows[w.compression]
	table := len(out) // The positions of the blocks.
	out = append(out, make([]byte, (f.Height+rows-1)/rows*8)...)
	var pixels, spread, packed []byte
	for y := 0; y < f.Height; y += rows {
		pixels = pixels[:0]
		for row := y; row < min(y+rows, f.Height); row++ {
			pixels = w.appendRow(pixels, f, row)
		}
		data := pixels
		if w.compression != compressionRaw {
			spread = splitBytes(spread, pixels)
			if packed = w.pack(packed[:0], spread); packed != nil && len(packed) < len(pixels) {
				data = packed
			}
		}
		binary.LittleEndian.PutUint64(out[table+y/rows*8:], uint64(len(out)-start))
		out = append(appendLittle(out, uint32(y), uint32(len(data))), data...)
	}
	return out, nil
}

// appendLittle writes numbers with 32 bits.
//
// Parameters:
//   - out: the function appends the numbers to it.
//   - values: the numbers.
func appendLittle(out []byte, values ...uint32) []byte {
	for _, v := range values {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	return out
}

// appendHeader writes the attributes of the file.
//
// Parameters:
//   - out: the function appends the attributes to it.
func (w *writer) appendHeader(out []byte) []byte {
	const signature, version = 20000630, 2
	out = appendLittle(out, signature, version)
	add := func(name, kind string, value ...byte) {
		out = append(append(append(append(out, name...), 0), kind...), 0)
		out = append(appendLittle(out, uint32(len(value))), value...)
	}
	float := func(v float32) []byte { return appendLittle(nil, math.Float32bits(v)) }

	var channels []byte
	for _, name := range []byte(w.names) {
		channels = appendLittle(append(channels, name, 0), uint32(w.kind), 0, 1, 1)
	}
	s := &w.stream
	window := appendLittle(nil, 0, 0, uint32(s.Width-1), uint32(s.Height-1))
	add("channels", "chlist", append(channels, 0)...)
	add("compression", "compression", byte(w.compression))
	add("dataWindow", "box2i", window...)
	add("displayWindow", "box2i", window...)
	add("lineOrder", "lineOrder", 0)
	add("screenWindowCenter", "v2f", make([]byte, 8)...)
	add("screenWindowWidth", "float", float(1)...)
	if s.SampleAspect.Num != 0 && s.SampleAspect.Den != 0 {
		add("pixelAspectRatio", "float", float(float32(s.SampleAspect.Float()))...)
	}
	if s.FrameRate.Num != 0 && s.FrameRate.Den != 0 {
		add("framesPerSecond", "rational", appendLittle(nil, uint32(s.FrameRate.Num), uint32(s.FrameRate.Den))...)
	}
	add("gamma", "float", float(w.gamma)...)
	add("writer", "string", []byte("lavc")...)
	return append(out, 0)
}

// appendRow writes a row of all channels.
//
// Parameters:
//   - out: the function appends the row to it.
//   - f: the frame.
//   - y: the number of the row.
func (w *writer) appendRow(out []byte, f *avutil.Frame, y int) []byte {
	for _, plane := range w.planes {
		row := picture.Row(f, plane, y)[:4*f.Width]
		if w.kind == sampleFloat {
			out = append(out, row...)
			continue
		}
		for _, v := range avutil.View[float32](row) {
			out = binary.LittleEndian.AppendUint16(out, half.Truncate(v))
		}
	}
	return out
}

// splitBytes calculates the differences of the low bytes of all values, and then of the high bytes. It is the opposite of [mergeBytes].
//
// Parameters:
//   - dst: the function uses this memory again if it is sufficiently large.
//   - src: the values, with 16 bits each.
func splitBytes(dst, src []byte) []byte {
	dst = resize(&dst, len(src))
	last := byte(128) // The first byte is not a difference.
	for i := range 2 {
		in := src[i:]
		for j := range dst[i*len(src)/2:][:len(src)/2] {
			v := in[j*2]
			dst[i*len(src)/2+j] = v - last + 128
			last = v
		}
	}
	return dst
}

// pack compresses the bytes of a block. The result is nil if this is not possible.
//
// Parameters:
//   - out: the function appends the result to it.
//   - data: the bytes from [splitBytes].
func (w *writer) pack(out, data []byte) []byte {
	if w.compression == compressionRLE {
		return packBlockRuns(out, data)
	}
	return deflate.Compress(data, deflate.Usual, len(data)*3/2)
}

// packBlockRuns compresses equal bytes. The result is nil if the end of the data has no code: FFmpeg cannot write one or two last bytes that
// are equal to the byte before them.
//
// Parameters:
//   - out: the function appends the result to it.
//   - data: the bytes.
func packBlockRuns(out, data []byte) []byte {
	const leastRun, longestRun, mostDifferent = 3, 128, 127
	for i := 0; i < len(data); {
		run := 1
		for i+run < len(data) && data[i] == data[i+run] && run < longestRun {
			run++
		}
		if run >= leastRun {
			out = append(out, byte(run-1), data[i])
			i += run
			continue
		}
		count := 0
		if i+run < len(data) {
			count = run
		}
		for i+count < len(data) && count < mostDifferent && (i+count == 0 || data[i+count] != data[i+count-1]) {
			count++
		}
		if count == 0 {
			return nil
		}
		out = append(append(out, byte(-count)), data[i:i+count]...)
		i += count
	}
	return out
}
