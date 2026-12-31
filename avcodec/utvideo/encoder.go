// Ut Video encoder
// Copyright (c) 2012 Jan Ekström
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

// Ported to Go from libavcodec/utvideoenc.c in FFmpeg 9.1.

package utvideo

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.RegisterEncoder(
		avcodec.Descriptor{Name: "utvideo", LongName: "Ut Video", Options: []string{"pred", "slices", "threads"}},
		avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{
				avutil.PixelFormatGBRP, avutil.PixelFormatGBRAP, avutil.PixelFormatYUV422P, avutil.PixelFormatYUV420P, avutil.PixelFormatYUV444P,
			},
			Ranges: []avutil.ColorRange{avutil.RangeLimited},
		}, openEncoder)
}

// original has the codec tag of the usual uncompressed video for a pixel format. A decoder does not use it.
var original = map[avutil.PixelFormat]string{
	avutil.PixelFormatGBRP:    "\x00\x00\x01\x18",
	avutil.PixelFormatGBRAP:   "\x00\x00\x02\x18",
	avutil.PixelFormatYUV420P: "YV12",
	avutil.PixelFormatYUV422P: "YUY2",
	avutil.PixelFormatYUV444P: "YV24",
}

// findTag returns the codec tag for a pixel format.
//
// Parameters:
//   - format: the pixel format.
//   - space: the color space. Only BT.709 has an effect.
func findTag(format avutil.PixelFormat, space avutil.ColorSpace) uint32 {
	for tag, v := range variants {
		isRight := v.space == avutil.SpaceUnspecified || (v.space == avutil.SpaceBT709) == (space == avutil.SpaceBT709)
		if v.format == format && v.family == familyHuffman && isRight {
			return binary.LittleEndian.Uint32([]byte(tag))
		}
	}
	return 0
}

// openEncoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const (
		mostSlices  = 256
		usualHeight = 120 // The usual height of a slice of the chroma.
		infoSize    = 4
	)
	e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(o)}
	predictor := o.NamedInt("pred", predictLeft, predictNone, predictMedian,
		map[string]int{"none": predictNone, "left": predictLeft, "median": predictMedian})
	slices := o.Int("slices", 0, math.MinInt32, math.MaxInt32)
	if o.Err() != nil {
		return e, o.Err()
	}
	d := frames.PixelFormat.Descriptor()
	if frames.Width&(1<<d.ChromaShiftX-1) != 0 || frames.Height&(1<<d.ChromaShiftY-1) != 0 {
		return e, picture.Invalid("size of the picture, which must be even if the chroma has fewer samples")
	}
	if predictor == predictGradient {
		return e, picture.Unsupported("gradient prediction")
	}
	chromaHeight := frames.Height >> d.ChromaShiftY
	if slices < 0 || slices > mostSlices || slices > chromaHeight {
		return e, picture.Unsupported("number of slices")
	}
	if slices == 0 {
		slices = min(max(chromaHeight/usualHeight, 1), mostSlices)
	}
	stream := &e.Parameters
	stream.Tag = findTag(frames.PixelFormat, frames.Color.Space)
	if frames.PixelFormat == avutil.PixelFormatGBRAP {
		stream.BitsPerCodedSample = 32
	}
	stream.Extradata = append([]byte("\xF0\x00\x00\x01"), original[frames.PixelFormat]...) // The number 0xF0 is for FFmpeg.
	stream.Extradata = binary.LittleEndian.AppendUint32(stream.Extradata, infoSize)
	stream.Extradata = binary.LittleEndian.AppendUint32(stream.Extradata, uint32(slices-1)<<24|1)

	components := newComponents(frames.PixelFormat, frames.Width, frames.Height, false)
	e.New = func() picture.Coder { return &coder{components: components, slices: slices, predictor: predictor} }
	return e, nil
}

// coder makes Ut Video packets.
type coder struct {
	components []component // The coder uses only the sizes.
	slices     int
	predictor  int

	colors [2][]byte // The differences between two colors and green, for RGB.
	diffs  []byte
	w      bitio.Writer
	words  []byte // The codes of a slice in the correct order.
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isRGB := !f.PixelFormat.Descriptor().IsYUV()
	if isRGB {
		c.separateColors(f)
	}
	for i := range c.components {
		p := &c.components[i]
		row := func(y int) []byte { return picture.Row(f, i, y)[:p.width] }
		if isRGB && (i == 1 || i == 2) {
			row = func(y int) []byte { return c.colors[i-1][y*p.width:][:p.width] }
		}
		var err error
		if out.Data, err = c.appendPlane(out.Data, p, row); err != nil {
			return err
		}
	}
	out.Data = binary.LittleEndian.AppendUint32(out.Data, uint32(c.predictor)<<8)
	return nil
}

// separateColors subtracts the green samples from the blue and the red ones. The value 128 is a difference of zero.
//
// Parameters:
//   - f: the frame.
func (c *coder) separateColors(f *avutil.Frame) {
	const middle = 0x80
	for i := range c.colors {
		if c.colors[i] == nil {
			c.colors[i] = make([]byte, f.Width*f.Height)
		}
		for y := range f.Height {
			row := c.colors[i][y*f.Width:][:f.Width]
			losslessvideo.SubtractRow(row, picture.Row(f, i+1, y)[:f.Width], picture.Row(f, 0, y), 0xff)
			for x := range row {
				row[x] ^= middle
			}
		}
	}
}

// predict finds the differences for a slice.
//
// Parameters:
//   - diffs: gets the differences of all rows.
//   - width: the number of samples in a row.
//   - row: returns a row of the slice.
func (c *coder) predict(diffs []byte, width int, row func(y int) []byte) {
	const all = 0xff
	left := uint8(0x80)
	var n losslessvideo.Neighbors[uint8]
	for y := 0; len(diffs) > 0; y, diffs = y+1, diffs[width:] {
		switch {
		case c.predictor == predictNone:
			copy(diffs, row(y))
		case y == 0 || c.predictor == predictLeft:
			left = losslessvideo.SubtractLeft(diffs, row(y), left, all)
		default:
			losslessvideo.SubtractMedian(diffs, row(y-1), row(y), &n, all)
		}
	}
}

// appendPlane writes a plane: the lengths of the codes, the positions of the slices and the codes.
//
// Parameters:
//   - out: the function appends the plane to it.
//   - p: the size of the plane.
//   - row: returns a row of the plane.
func (c *coder) appendPlane(out []byte, p *component, row func(y int) []byte) ([]byte, error) {
	const symbols, unused, endSize = 256, 0xFF, 4
	if len(c.diffs) == 0 {
		c.diffs = make([]byte, p.width*p.height) // The first plane is the largest one.
	}
	diffs := c.diffs[:p.width*p.height]
	for i := range c.slices {
		start, end := p.start(i, c.slices), p.start(i+1, c.slices)
		c.predict(diffs[start*p.width:end*p.width], p.width, func(y int) []byte { return row(start + y) })
	}
	var counts [symbols]uint64
	losslessvideo.Count(counts[:], diffs)
	if only := diffs[0]; counts[only] == uint64(len(diffs)) {
		// All differences are the same, and the slices are empty.
		for i := range symbols {
			length := byte(unused)
			if i == int(only) {
				length = 0
			}
			out = append(out, length)
		}
		return append(out, make([]byte, c.slices*endSize)...), nil
	}
	lengths := losslessvideo.CodeLengths(counts[:], false)
	words, err := losslessvideo.NewWords(lengths, true)
	if err != nil {
		return nil, err
	}
	for _, length := range lengths {
		if length == 0 {
			length = unused
		}
		out = append(out, length)
	}
	ends := len(out)
	out = append(out, make([]byte, c.slices*endSize)...)
	data := len(out)
	for i := range c.slices {
		c.w = bitio.NewWriter(c.w.Bytes())
		losslessvideo.WriteRow(&c.w, words, diffs[p.start(i, c.slices)*p.width:p.start(i+1, c.slices)*p.width])
		c.w.Bits(-c.w.Len()&31, 0)
		c.words = losslessvideo.SwapWords(c.words, c.w.Bytes())
		out = append(out, c.words...)
		binary.LittleEndian.PutUint32(out[ends+i*endSize:], uint32(len(out)-data))
	}
	return out, nil
}
