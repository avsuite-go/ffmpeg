// Apple Intermediate Codec decoder
// Copyright (c) 2013 Konstantin Shishkov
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

// Ported to Go from libavcodec/aic.c in FFmpeg 9.1.

// Package aic has the decoder for the Apple Intermediate Codec.
package aic

import (
	"encoding/binary"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// The bands of a slice. The first coefficients of all blocks come before the other coefficients.
const (
	luma = iota
	chroma
	lumaRest
	chromaRest
	bandCount
)

const (
	macroblockSize = 16
	bandValues     = 384 // The number of coefficients in a macroblock.
	headerSize     = 24
	afterEnd       = 8 // The number of bits that a reader can go past the end of a slice.
)

// bandSizes has the number of coefficients of a macroblock in each band.
var bandSizes = [bandCount]int{64, 32, 192, 96}

// decoder decodes the pictures. All pictures are independent.
type decoder struct {
	picture.Base
	columns, rows int // The number of macroblocks.
	sliceWidth    int // The number of macroblocks in a slice. A slice has one row.
	slices        int // The number of slices in a row.
	values        []int16
	scale         int32
	isInterlaced  bool
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "aic", Name: "aic", LongName: "Apple Intermediate Codec"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &decoder{Base: picture.NewBase(stream), sliceWidth: 16}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			d.columns = (stream.Width + macroblockSize - 1) / macroblockSize
			d.rows = (stream.Height + macroblockSize - 1) / macroblockSize
			d.slices = (d.columns + 15) / 16
			for i := 1; i < d.columns; i++ {
				if d.columns%i == 0 && d.columns/i <= 32 {
					d.sliceWidth, d.slices = d.columns/i, i
					break
				}
			}
			d.values = make([]int16, d.sliceWidth*bandValues)
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	data := packet.Data
	at := (headerSize + d.slices*d.rows*2 + 3) &^ 3
	if len(data) < at || !d.readHeader(data) {
		return nil, picture.Invalid("header")
	}
	f, err := d.NewBlockFrame(d.Stream.Width, d.Stream.Height)
	if err != nil {
		return nil, err
	}
	sizes := bitio.NewBytes(data[headerSize:])
	for y := range d.rows {
		for x := 0; x < d.columns; x += d.sliceWidth {
			size := int(sizes.Little16()) * 4
			if size == 0 || at+size > len(data) || !d.readSlice(f, x, y, data[at:], size) {
				f.Release()
				return nil, picture.Invalid("slice")
			}
			at += size
		}
	}
	return f, nil
}

// readHeader reads the header of a picture. It returns false if it is not correct.
//
// Parameters:
//   - data: the packet.
func (d *decoder) readHeader(data []byte) bool {
	const (
		version    = 1
		interlaced = 3
	)
	width, height := int(binary.BigEndian.Uint16(data[6:])), int(binary.BigEndian.Uint16(data[8:]))
	d.scale, d.isInterlaced = int32(data[15]), data[16]>>4 == interlaced
	return data[0] == version && data[1] == headerSize-2 && uint64(binary.BigEndian.Uint32(data[2:])) <= uint64(len(data)) &&
		width == d.Stream.Width && height == d.Stream.Height
}

// sliceReader reads the coefficients of a slice.
type sliceReader struct {
	bitio.Reader
	last int // The last position in bits. A read after it gives the same bits again, as in the C version.
}

// Skip goes to a position after the current one.
//
// Parameters:
//   - n: the number of bits.
func (r *sliceReader) Skip(n int) { r.SetPosition(min(r.Position()+n, r.last)) }

// code is the type of the codes for numbers.
type code struct {
	isGolomb bool // The first part is an Exp-Golomb code. If not, it is a number of zeros.
	bits     int  // The number of bits after the first part.
}

// readCode reads a type of code.
func (r *sliceReader) readCode() code { return code{r.Flag(), int(r.Bits(3))} }

// number reads a number. The result is negative if the code is too long.
//
// Parameters:
//   - c: the type of the code.
func (r *sliceReader) number(c code) int {
	const (
		mostZeros  = 31
		mostGolomb = 12
		tooLarge   = 1 << 16
	)
	window := r.Window()
	zeros := bits.LeadingZeros64(window)
	v, length := zeros, zeros+1
	if c.isGolomb {
		if zeros > mostGolomb {
			return -1
		}
		length += zeros
		v = int(window>>(64-length)) - 1
	} else if zeros >= mostZeros || r.Position()+zeros > r.last {
		v, length = mostZeros, mostZeros
	}
	r.Skip(length)
	v = v<<c.bits | int(r.Window()>>1>>(63-c.bits))
	if r.Skip(c.bits); v >= tooLarge {
		return -1
	}
	return v
}

// readBand reads a band. It returns false if the data is not correct.
//
// Parameters:
//   - values: the coefficients of all macroblocks.
//   - size: the number of coefficients in a macroblock.
//   - order: the order of the coefficients.
func (r *sliceReader) readBand(values []int16, size int, order []uint8) bool {
	const headerBits = 5
	if r.last-afterEnd-r.Position() < headerBits {
		return false
	}
	hasRuns := r.Flag()
	levels, runs := r.readCode(), code{}
	if hasRuns {
		runs = r.readCode()
	}
	for ; len(values) > 0; values = values[size:] {
		for i := 0; i < size; i++ {
			increase := 0
			if hasRuns {
				run := r.number(runs)
				if run < 0 {
					return false
				}
				if i += run; i >= size {
					break
				}
				increase = 1
			}
			v := r.number(levels)
			if v += increase; v < increase || v >= 1<<16 {
				return false
			}
			values[order[i]] = int16(v)
		}
	}
	return true
}

// readSlice reads a slice. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - x, y: the position of the first macroblock.
//   - data: the data of the slice and the data after it.
//   - size: the number of bytes in the slice.
func (d *decoder) readSlice(f *avutil.Frame, x, y int, data []byte, size int) bool {
	width := min(d.sliceWidth, d.columns-x)
	orders := [bandCount][]uint8{order[:], order[:], restOrder[:], restOrder[:]}
	if d.isInterlaced {
		orders[luma], orders[lumaRest] = lumaOrder[:], lumaRestOrder[:]
	}
	r := sliceReader{bitio.NewReader(data), 8*size + afterEnd}
	var bands [bandCount][]int16
	// In a narrow slice, the last bands keep some old values, as in the C version.
	clear(d.values[:bandValues*width])
	at := 0
	for i, size := range bandSizes {
		bands[i] = d.values[at:][:size*width]
		if at += size * d.sliceWidth; !r.readBand(bands[i], size, orders[i]) {
			return false
		}
	}
	// The last row ends at the last row of the picture, and can be above some rows of the macroblocks before it.
	top, chromaTop := y*16, y*8
	if y > 0 && y == d.rows-1 {
		top, chromaTop = f.Height-16, (f.Height+1)/2-8
	}
	for i := range width {
		for n := range 4 {
			var block blocks.Block
			row, stride := n>>1*8, f.Linesize[0]
			if !d.isInterlaced {
				bands[luma], bands[lumaRest] = join(&block, bands[luma], bands[lumaRest], 4)
			} else {
				if n < 2 {
					bands[luma], bands[lumaRest] = join(&block, bands[luma], bands[lumaRest], 8)
				} else {
					copy(block[:], bands[lumaRest])
					bands[lumaRest] = bands[lumaRest][len(block):]
				}
				row = n >> 1
			}
			dst := f.Data[0][(top+row)*stride+(x+i)*16+n&1*8:]
			if d.isInterlaced {
				stride *= 2
			}
			d.write(dst, stride, &block)
		}
		for plane := 1; plane <= 2; plane++ {
			var block blocks.Block
			bands[chroma], bands[chromaRest] = join(&block, bands[chroma], bands[chromaRest], 4)
			stride := f.Linesize[plane]
			d.write(f.Data[plane][chromaTop*stride+(x+i)*8:], stride, &block)
		}
	}
	return true
}

// join takes the coefficients of a block from two bands, and returns the other coefficients of the bands. Four columns come from the
// first band.
//
// Parameters:
//   - block: the block.
//   - first, rest: the bands.
//   - rows: the number of rows that have coefficients in the first band.
func join(block *blocks.Block, first, rest []int16, rows int) (nextFirst, nextRest []int16) {
	for y := range rows {
		row := block[8*y:][:8]
		copy(row[:4], first)
		copy(row[4:], rest)
		first, rest = first[4:], rest[4:]
	}
	n := copy(block[8*rows:], rest)
	return first, rest[n:]
}

// write multiplies the coefficients by their factors, and writes the inverse transform.
//
// Parameters:
//   - dst, stride: the pixels, and the distance between two rows.
//   - block: the coefficients. The lowest bit is the sign.
func (d *decoder) write(dst []byte, stride int, block *blocks.Block) {
	const middle = 128
	for i, v := range block {
		if v != 0 {
			level := int32(uint16(v))
			sign := level & 1
			block[i] = int16((level>>1^-sign)*d.scale*weights[i]>>4 + sign)
		}
	}
	blocks.Inverse.Best(block)
	for i := range block {
		block[i] += middle
	}
	blocks.Write.Best(dst, stride, block)
}

// weights has the weights of the coefficients.
var weights = [64]int32{
	8, 16, 19, 22, 22, 26, 26, 27, 16, 16, 22, 22, 26, 27, 27, 29,
	19, 22, 26, 26, 27, 29, 29, 35, 22, 24, 27, 27, 29, 32, 34, 38,
	26, 27, 29, 29, 32, 35, 38, 46, 27, 29, 34, 34, 35, 40, 46, 56,
	29, 34, 34, 37, 40, 48, 56, 69, 34, 37, 38, 40, 48, 58, 69, 83,
}

// lumaOrder is the order of the first coefficients of the brightness in interlaced pictures.
var lumaOrder = [64]uint8{
	0, 4, 1, 2, 5, 8, 12, 9, 6, 3, 7, 10, 13, 14, 11, 15,
	47, 43, 46, 45, 42, 39, 35, 38, 41, 44, 40, 37, 34, 33, 36, 32,
	16, 20, 17, 18, 21, 24, 28, 25, 22, 19, 23, 26, 29, 30, 27, 31,
	63, 59, 62, 61, 58, 55, 51, 54, 57, 60, 56, 53, 50, 49, 52, 48,
}

// lumaRestOrder is the order of the other coefficients of the brightness in interlaced pictures.
var lumaRestOrder = [192]uint8{
	64, 72, 65, 66, 73, 80, 88, 81, 74, 67, 75, 82, 89, 90, 83, 91,
	0, 4, 1, 2, 5, 8, 12, 9, 6, 3, 7, 10, 13, 14, 11, 15,
	16, 20, 17, 18, 21, 24, 28, 25, 22, 19, 23, 26, 29, 30, 27, 31,
	155, 147, 154, 153, 146, 139, 131, 138, 145, 152, 144, 137, 130, 129, 136, 128,
	47, 43, 46, 45, 42, 39, 35, 38, 41, 44, 40, 37, 34, 33, 36, 32,
	63, 59, 62, 61, 58, 55, 51, 54, 57, 60, 56, 53, 50, 49, 52, 48,
	96, 104, 97, 98, 105, 112, 120, 113, 106, 99, 107, 114, 121, 122, 115, 123,
	68, 76, 69, 70, 77, 84, 92, 85, 78, 71, 79, 86, 93, 94, 87, 95,
	100, 108, 101, 102, 109, 116, 124, 117, 110, 103, 111, 118, 125, 126, 119, 127,
	187, 179, 186, 185, 178, 171, 163, 170, 177, 184, 176, 169, 162, 161, 168, 160,
	159, 151, 158, 157, 150, 143, 135, 142, 149, 156, 148, 141, 134, 133, 140, 132,
	191, 183, 190, 189, 182, 175, 167, 174, 181, 188, 180, 173, 166, 165, 172, 164,
}

// order is the order of the first coefficients in the other blocks.
var order = [64]uint8{
	0, 4, 1, 2, 5, 8, 12, 9, 6, 3, 7, 10, 13, 14, 11, 15,
	31, 27, 30, 29, 26, 23, 19, 22, 25, 28, 24, 21, 18, 17, 20, 16,
	32, 36, 33, 34, 37, 40, 44, 41, 38, 35, 39, 42, 45, 46, 43, 47,
	63, 59, 62, 61, 58, 55, 51, 54, 57, 60, 56, 53, 50, 49, 52, 48,
}

// restOrder is the order of the other coefficients in the other blocks.
var restOrder = [192]uint8{
	16, 24, 17, 18, 25, 32, 40, 33, 26, 19, 27, 34, 41, 42, 35, 43,
	0, 4, 1, 2, 5, 8, 12, 9, 6, 3, 7, 10, 13, 14, 11, 15,
	20, 28, 21, 22, 29, 36, 44, 37, 30, 23, 31, 38, 45, 46, 39, 47,
	95, 87, 94, 93, 86, 79, 71, 78, 85, 92, 84, 77, 70, 69, 76, 68,
	63, 59, 62, 61, 58, 55, 51, 54, 57, 60, 56, 53, 50, 49, 52, 48,
	91, 83, 90, 89, 82, 75, 67, 74, 81, 88, 80, 73, 66, 65, 72, 64,
	112, 120, 113, 114, 121, 128, 136, 129, 122, 115, 123, 130, 137, 138, 131, 139,
	96, 100, 97, 98, 101, 104, 108, 105, 102, 99, 103, 106, 109, 110, 107, 111,
	116, 124, 117, 118, 125, 132, 140, 133, 126, 119, 127, 134, 141, 142, 135, 143,
	191, 183, 190, 189, 182, 175, 167, 174, 181, 188, 180, 173, 166, 165, 172, 164,
	159, 155, 158, 157, 154, 151, 147, 150, 153, 156, 152, 149, 146, 145, 148, 144,
	187, 179, 186, 185, 178, 171, 163, 170, 177, 184, 176, 169, 162, 161, 168, 160,
}
