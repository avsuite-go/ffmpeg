// OpenEXR pictures: the methods DWAA and DWAB
// Copyright (c) 2006 Industrial Light & Magic, a division of Lucas Digital Ltd. LLC
// Copyright (c) 2009 Jimmy Christensen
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

// Ported to Go from libavcodec/exr.c in FFmpeg 9.1.

package exr

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/half"
	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// unpackDWA decompresses a block with a cosine transform of the color channels. The last three channels are blue, green and red.
// The channel before them, if there is one, is alpha and has no loss.
//
// Parameters:
//   - dst: the output.
//   - b: the block.
//   - rows: the number of rows in a usual block.
func (w *worker) unpackDWA(dst []byte, b *block, rows int) error {
	const headSize = 88
	if len(b.data) <= headSize {
		return errData
	}
	data := bitio.NewBytes(b.data)
	if data.Little64() != 2 {
		return errData
	}
	if len(w.channels) < 3 {
		return picture.Unsupported("OpenEXR DWA compression without colors")
	}
	var fields [10]uint64
	for i := range fields {
		fields[i] = data.Little64()
	}
	otherUnpacked, otherSize := int64(fields[0]), fields[1]
	acSize, dcSize := fields[2], fields[3]
	runsSize, runsUnpacked, alphaSize := fields[4], int64(fields[5]), fields[6]
	acCount, dcCount, acMethod := fields[7], fields[8], fields[9]
	total := uint64(len(b.data))
	if otherSize|acSize|dcSize|runsSize > total || acSize == 0 || alphaSize > math.MaxInt32 {
		return errData
	}
	skip := uint64(data.Little16())
	if skip < 2 || headSize+skip+otherSize+acSize+dcSize+runsSize > total || otherSize > 0 && otherUnpacked > int64(b.size()) {
		return errData
	}
	data.Skip(int(skip - 2 + otherSize))
	if acCount > uint64(3*b.width*rows) {
		return errData
	}

	ac := resize(&w.words, int(acCount))
	switch acMethod {
	case 0:
		part := data
		if err := w.huffman.decode(ac, &part); err != nil {
			return err
		}
	case 1:
		packed := resize(&w.coefficients, int(acCount*2))
		if err := w.unzip(packed, data.Rest()[:acSize]); err != nil {
			return err
		}
		for i := range ac {
			ac[i] = binary.LittleEndian.Uint16(packed[i*2:])
		}
	default:
		return errData
	}
	data.Skip(int(acSize))

	count := ((b.width + 7) / 8) * ((b.height + 7) / 8)
	if dcCount != uint64(count*3) {
		return errData
	}
	differences, dc := resize(&w.bytes, count*6), resize(&w.averages, count*6)
	if err := w.unzip(differences, data.Rest()[:dcSize]); err != nil {
		return err
	}
	mergeBytes(dc, differences)
	data.Skip(int(dcSize))

	hasAlpha := alphaSize > 0 && runsSize > 0 && runsUnpacked > 0
	if hasAlpha {
		// The numbers must be possible for the two methods of compression.
		if uint64(2*b.width*b.height) > alphaSize || uint64(runsUnpacked)/2048 > runsSize || alphaSize/64 > uint64(runsUnpacked) {
			return errData
		}
		runs := resize(&w.runs, int(runsUnpacked))
		if err := w.unzip(runs, data.Next(int(runsSize))); err != nil {
			return err
		}
		if err := unpackRuns(resize(&w.alpha, int(alphaSize)), runs); err != nil {
			return err
		}
	}
	clear(dst) // The channels that are not colors can have no data.
	w.transformColors(dst, b, ac, dc)
	if hasAlpha && len(w.channels) >= 4 {
		low, high := w.alpha, w.alpha[alphaSize/2:]
		for y := range b.height {
			row := dst[y*b.rowSize:]
			for x := range b.width {
				w.put(row, x, uint16(low[y*b.width+x])|uint16(high[y*b.width+x])<<8)
			}
		}
	}
	return nil
}

// put writes a value with 16 bits. If the picture has 32 bits, the function converts it.
//
// Parameters:
//   - row: the values of a channel.
//   - x: the index.
//   - v: the value.
func (w *worker) put(row []byte, x int, v uint16) {
	if w.kind == sampleHalf {
		binary.LittleEndian.PutUint16(row[x*2:], v)
	} else {
		binary.LittleEndian.PutUint32(row[x*4:], math.Float32bits(half.Float32(v)))
	}
}

// transformColors calculates the colors of a block from the coefficients.
//
// Parameters:
//   - dst: the output.
//   - b: the block.
//   - ac: the coefficients of all squares, without the first one of each square.
//   - dc: the first coefficients of all squares. The squares of each component are together.
func (w *worker) transformColors(dst []byte, b *block, ac []uint16, dc []byte) {
	first := 0 // The number of channels before the colors.
	if len(w.channels) == 4 {
		first = 1
	}
	size := w.kind.size()
	squares, square := len(dc)/6, 0
	for top := 0; top < b.height; top += 8 {
		for left := 0; left < b.width; left += 8 {
			var components [3][64]float32
			for i := range components {
				c := &components[i]
				c[0] = half.Float32(binary.LittleEndian.Uint16(dc[(squares*i+square)*2:]))
				ac = readCoefficients(c, ac)
				inverseCosine(c)
			}
			square++
			for y := range min(8, b.height-top) {
				row := dst[(top+y)*b.rowSize+(b.width*first+left)*size:]
				for x := range min(8, b.width-left) {
					luma, u, v := components[0][y*8+x], components[1][y*8+x], components[2][y*8+x]
					colors := [3]float32{
						luma + float32(1.8556*u),
						luma - float32(0.1873*u) - float32(0.4682*v),
						luma + float32(1.5747*v),
					}
					for i, c := range colors {
						if w.kind == sampleHalf {
							binary.LittleEndian.PutUint16(row[(i*b.width+x)*2:], half.Truncate(toLinear(c)))
						} else {
							binary.LittleEndian.PutUint32(row[(i*b.width+x)*4:], math.Float32bits(toLinear(c)))
						}
					}
				}
			}
		}
	}
}

// readCoefficients reads the coefficients of a square after the first one, and returns the remaining data.
//
// Parameters:
//   - c: the coefficients.
//   - data: the values.
func readCoefficients(c *[64]float32, data []uint16) []uint16 {
	const (
		skipMark = 0xFF // The high byte of a number of coefficients that are zero.
		endMark  = 0xFF00
	)
	for n := 1; n < 64; {
		var v uint16
		if len(data) > 0 {
			v, data = data[0], data[1:]
		}
		switch {
		case v == endMark:
			return data
		case v>>8 == skipMark:
			n += int(v & 0xFF)
		default:
			c[blocks.Zigzag[n]] = half.Float32(v)
			n++
		}
	}
	return data
}

// cosines has half of the cosine of i*pi/16.
var cosines = func() (c [8]float32) {
	for i := range c {
		c[i] = 0.5 * libm.Cos32(float32(float64(i)*math.Pi/16))
	}
	return c
}()

// inverseCosine calculates the inverse transform of the columns and then of the rows.
//
// Parameters:
//   - c: the coefficients.
func inverseCosine(c *[64]float32) {
	for i := range 8 {
		inverseLine(c[i:], 8)
	}
	for i := range 8 {
		inverseLine(c[i*8:], 1)
	}
}

// inverseLine calculates the inverse transform of eight values.
//
// Parameters:
//   - c: the values.
//   - step: the distance between the values.
func inverseLine(c []float32, step int) {
	c0, c1, c2, c3 := c[0], c[step], c[2*step], c[3*step]
	c4, c5, c6, c7 := c[4*step], c[5*step], c[6*step], c[7*step]
	k := &cosines

	odd0 := float32(k[1]*c1) + float32(k[3]*c3) + float32(k[5]*c5) + float32(k[7]*c7)
	odd1 := float32(k[3]*c1) - float32(k[7]*c3) - float32(k[1]*c5) - float32(k[5]*c7)
	odd2 := float32(k[5]*c1) - float32(k[1]*c3) + float32(k[7]*c5) + float32(k[3]*c7)
	odd3 := float32(k[7]*c1) - float32(k[5]*c3) + float32(k[3]*c5) - float32(k[1]*c7)

	sum, difference := float32(k[4]*(c0+c4)), float32(k[4]*(c0-c4))
	outer := float32(k[2]*c2) + float32(k[6]*c6)
	inner := float32(k[6]*c2) - float32(k[2]*c6)
	even0, even1, even2, even3 := sum+outer, difference+inner, difference-inner, sum-outer

	c[0], c[7*step] = even0+odd0, even0-odd0
	c[step], c[6*step] = even1+odd1, even1-odd1
	c[2*step], c[5*step] = even2+odd2, even2-odd2
	c[3*step], c[4*step] = even3+odd3, even3-odd3
}

// brightBase is the base of the curve for colors that are brighter than 1.
var brightBase = libm.Exp32(2.2)

// toLinear removes the curve that makes the compression better for the eye.
//
// Parameters:
//   - v: the color.
func toLinear(v float32) float32 {
	size := max(v, -v)
	if size <= 1 {
		size = libm.Pow32(size, 2.2)
	} else {
		size = libm.Pow32(brightBase, size-1)
	}
	if v > 0 {
		return size
	}
	return -size
}
