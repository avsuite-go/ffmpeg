// MagicYUV encoder
// Copyright (c) 2017 Paul B Mahol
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

// Ported to Go from libavcodec/magicyuvenc.c in FFmpeg 9.1.

package magicyuv

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/avsort"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// tags has the codec tags of the pixel formats that the encoder supports.
var tags = map[avutil.PixelFormat]string{
	avutil.PixelFormatGBRP:     "M8RG",
	avutil.PixelFormatGBRAP:    "M8RA",
	avutil.PixelFormatYUV420P:  "M8Y0",
	avutil.PixelFormatYUV422P:  "M8Y2",
	avutil.PixelFormatYUV444P:  "M8Y4",
	avutil.PixelFormatYUVA444P: "M8YA",
	avutil.PixelFormatGRAY8:    "M8G0",
}

func init() {
	picture.RegisterEncoder(
		avcodec.Descriptor{Name: "magicyuv", LongName: "MagicYUV video", Options: []string{"pred", "slices", "threads"}},
		avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{
				avutil.PixelFormatGBRP, avutil.PixelFormatGBRAP, avutil.PixelFormatYUV422P, avutil.PixelFormatYUV420P,
				avutil.PixelFormatYUV444P, avutil.PixelFormatYUVA444P, avutil.PixelFormatGRAY8,
			},
			Ranges: []avutil.ColorRange{avutil.RangeLimited},
		}, openEncoder)
}

// These are the sizes of the parts of a packet, in bytes.
const (
	headerSize  = 32
	symbols     = 256 // The size of the description of the codes for one plane.
	sliceHeader = 2
)

// longestCode is the largest number of bits of a code.
const longestCode = 12

// coder makes MagicYUV packets.
type coder struct {
	header
	format    byte // The value for the pixel format in the header.
	predictor int
	planes    []codedPlane
	w         bitio.Writer
}

// codedPlane is one component of a picture for the encoder.
type codedPlane struct {
	index          int // Refer to [plane].
	shiftX, shiftY int
	width          int
	slices         []codedSlice
	diffs          []byte
	rows           [2][]byte // The memory for two rows of differences between two colors.
}

// codedSlice is one slice of a plane.
type codedSlice struct {
	top, height int // The rows of the plane.
	counts      [symbols]uint64
}

// openEncoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const mostSlices = 256 // The largest number of slices of all planes.
	e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(o)}
	predictor := o.NamedInt("pred", predictLeft, predictLeft, predictMedian,
		map[string]int{"left": predictLeft, "gradient": predictGradient, "median": predictMedian})
	slices := o.Int("slices", 0, math.MinInt32, math.MaxInt32)
	if o.Err() != nil {
		return e, o.Err()
	}
	info := frames.PixelFormat.Descriptor()
	height, unit := frames.Height, 1<<info.ChromaShiftY
	h := header{isRGB: info.Flags&avutil.PixelRGB != 0, depth: 8}
	h.slices = max(min(slices, height>>info.ChromaShiftY), 1)
	h.sliceHeight = ((height+h.slices-1)/h.slices + unit - 1) &^ (unit - 1)
	h.slices = (height + h.sliceHeight - 1) / h.sliceHeight
	if h.slices > mostSlices/info.Planes() {
		return e, picture.Unsupported("number of slices")
	}
	format := byte(0)
	for value, f := range formats {
		if f == frames.PixelFormat {
			format = value
		}
	}
	e.New = func() picture.Coder {
		return &coder{header: h, format: format, predictor: predictor, planes: newCodedPlanes(frames, h)}
	}
	e.Parameters.Tag = binary.LittleEndian.Uint32([]byte(tags[frames.PixelFormat]))
	e.Parameters.Extradata = appendHeader(nil, format, frames.Width, height, height)
	return e, nil
}

// newCodedPlanes makes the planes of a coder.
//
// Parameters:
//   - frames: the format of the frames.
//   - h: the properties of a frame.
func newCodedPlanes(frames *avcodec.Parameters, h header) []codedPlane {
	info := frames.PixelFormat.Descriptor()
	planes := make([]codedPlane, info.Planes())
	for i := range planes {
		p := &planes[i]
		p.index, p.shiftX, p.shiftY = planePosition(info, i)
		p.width = (frames.Width + 1<<p.shiftX - 1) >> p.shiftX
		p.slices = make([]codedSlice, h.slices)
		for n := range p.slices {
			s := &p.slices[n]
			s.top = n * h.sliceHeight >> p.shiftY
			s.height = (min(h.sliceHeight, frames.Height-n*h.sliceHeight) + 1<<p.shiftY - 1) >> p.shiftY
		}
		last := &p.slices[h.slices-1]
		p.diffs = make([]byte, p.width*(last.top+last.height))
		if h.isRGB && (p.index == 1 || p.index == 2) {
			p.rows = [2][]byte{make([]byte, p.width), make([]byte, p.width)}
		}
	}
	return planes
}

// appendHeader writes the first part of a packet. The extradata has the same form.
//
// Parameters:
//   - out: the function appends the bytes to it.
//   - format: the value for the pixel format.
//   - width, height: the size of the picture.
//   - sliceHeight: the height of a slice.
func appendHeader(out []byte, format byte, width, height, sliceHeight int) []byte {
	const version, coder = 7, 32
	out = append(out, 'M', 'A', 'G', 'Y', headerSize, 0, 0, 0, version, format, longestCode, 0, 0, 0, coder, 0)
	for _, v := range []int{width, height, width, sliceHeight} {
		out = binary.LittleEndian.AppendUint32(out, uint32(v))
	}
	return out
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const positionSize = 4
	positions := headerSize + positionSize // The position of the table with the positions of the slices.
	count := len(c.planes) * c.slices
	data := append(out.Data, make([]byte, positions+(positionSize+1)*count+1)...)
	appendHeader(data[:0], c.format, f.Width, f.Height, c.sliceHeight)
	data[positions+positionSize*count] = byte(len(c.planes))
	words := make([]losslessvideo.Words, len(c.planes))
	for i := range c.planes {
		p := &c.planes[i]
		for n := range p.slices {
			data[positions+positionSize*count+1+i*c.slices+n] = byte(n*len(c.planes) + i)
		}
		lengths := limitedLengths(c.predictPlane(f, p))
		data = append(data, lengths...)
		var err error
		if words[i], err = losslessvideo.NewWords(lengths, false); err != nil {
			return err
		}
	}
	binary.LittleEndian.PutUint32(data[headerSize:], uint32(len(data)-headerSize))
	for n := range c.slices {
		for i := range c.planes {
			binary.LittleEndian.PutUint32(data[positions+positionSize*(i*c.slices+n):], uint32(len(data)-headerSize))
			data = c.appendSlice(data, &c.planes[i], n, words[i])
		}
	}
	out.Data = data
	return nil
}

// predictPlane finds the differences for a plane and returns the numbers of the symbols. Each symbol occurs one time or more. Thus it gets a code.
//
// Parameters:
//   - f: the frame.
//   - p: the plane.
func (c *coder) predictPlane(f *avutil.Frame, p *codedPlane) (counts [symbols]uint64) {
	const all = 0xff
	row := func(y int) []byte { return picture.Row(f, p.index, y)[:p.width] }
	if p.rows[0] != nil {
		row = func(y int) []byte { return p.rows[y%2] } // The two rows are the previous row and the current row.
	}
	for i := range counts {
		counts[i] = 1
	}
	for n := range p.slices {
		s := &p.slices[n]
		s.counts = [symbols]uint64{}
		for y := s.top; y < s.top+s.height; y++ {
			if p.rows[0] != nil {
				losslessvideo.SubtractRow(row(y), picture.Row(f, p.index, y)[:p.width], picture.Row(f, 0, y), all)
			}
			diffs := p.diffs[y*p.width:][:p.width]
			switch {
			case y == s.top:
				losslessvideo.SubtractLeft(diffs, row(y), 0, all)
			case c.predictor == predictLeft:
				losslessvideo.SubtractLeft(diffs, row(y), row(y - 1)[0], all)
			case c.predictor == predictGradient:
				losslessvideo.SubtractGradient(diffs, row(y-1), row(y), 0, all)
			default:
				corner := row(y - 1)[0]
				losslessvideo.SubtractMedian(diffs, row(y-1), row(y), &losslessvideo.Neighbors[uint8]{Left: corner, Corner: corner}, all)
			}
			losslessvideo.Count(s.counts[:], diffs)
		}
		for i, count := range s.counts {
			counts[i] += count
		}
	}
	return counts
}

// appendSlice writes a slice of a plane. If the codes do not make it smaller, the slice has the differences without codes.
//
// Parameters:
//   - out: the function appends the slice to it.
//   - p: the plane.
//   - n: the number of the slice.
//   - words: the codes.
func (c *coder) appendSlice(out []byte, p *codedPlane, n int, words losslessvideo.Words) []byte {
	const isStored, unit = 1, 4 // The size is a multiple of the unit.
	s := &p.slices[n]
	diffs := p.diffs[s.top*p.width:][:s.height*p.width]
	start := len(out)
	if (words.Size(s.counts[:])+7)/8 >= uint64(len(diffs)) {
		out = append(append(out, isStored, byte(c.predictor)), diffs...)
	} else {
		c.w = bitio.NewWriter(c.w.Bytes())
		losslessvideo.WriteRow(&c.w, words, diffs)
		out = append(append(out, 0, byte(c.predictor)), c.w.Bytes()...)
	}
	return append(out, make([]byte, (start-len(out))&(unit-1))...)
}

// weighted is a symbol and its number.
type weighted struct {
	symbol int
	count  uint64
}

// limitedLengths returns the best lengths of the codes with the largest length [longestCode]. It uses the package-merge algorithm.
//
// Parameters:
//   - counts: tells how frequent each symbol is.
func limitedLengths(counts [symbols]uint64) []byte {
	var table [symbols]weighted
	for i, count := range counts {
		table[i] = weighted{i, count}
	}
	avsort.Quick(table[:], func(a, b weighted) int { return int(int32(a.count - b.count)) })

	// Each level has all symbols and the pairs of the previous level, in the order of their numbers. The list isSymbol tells
	// which of the two an item is.
	var levels [longestCode][]bool
	var previous []uint64
	for level := range levels {
		var current []uint64
		for i, pair := 0, 0; i < symbols || pair+1 < len(previous); {
			hasPair := pair+1 < len(previous)
			isSymbol := i < symbols && (!hasPair || table[i].count < previous[pair]+previous[pair+1])
			if isSymbol {
				current = append(current, table[i].count)
				i++
			} else {
				current = append(current, previous[pair]+previous[pair+1])
				pair += 2
			}
			levels[level] = append(levels[level], isSymbol)
		}
		previous = current
	}

	// The first items of the last level give the codes. Each pair selects two items of the level before it.
	lengths := make([]byte, symbols)
	items := 2 * (symbols - 1)
	for level := longestCode - 1; level >= 0; level-- {
		used := 0
		for _, isSymbol := range levels[level][:items] {
			if isSymbol {
				lengths[table[used].symbol]++
				used++
			}
		}
		items = 2 * (items - used)
	}
	return lengths
}
