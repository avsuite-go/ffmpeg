// OpenEXR pictures: the other methods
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

// Ported to Go from libavcodec/exr.c and libavcodec/exrdsp.c in FFmpeg 9.1.

package exr

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/inflate"
)

// errData is the error for a block with damaged data.
var errData = picture.Invalid("OpenEXR block")

// worker has the memory to decompress one block.
type worker struct {
	*header
	inflate inflate.Decoder
	output  []byte // The values of the block.
	bytes   []byte // The bytes in the sequence that is good for the compression.
	words   []uint16
	huffman huffman
	bitmap  [bitmapSize]byte
	values  []uint16 // Refer to [worker.unpackPIZ].

	coefficients, averages, runs, alpha []byte // The parts of a block with DWA compression.
}

// resize returns memory with a size. The contents are not defined.
//
// Parameters:
//   - memory: the memory from the last block. The function uses it again if possible.
//   - size: the number of elements.
func resize[E byte | uint16](memory *[]E, size int) []E {
	if cap(*memory) < size {
		*memory = make([]E, size)
	}
	*memory = (*memory)[:size]
	return *memory
}

// mostExpansion is the largest sensible relation of the sizes of a block after and before the decompression. It prevents that
// a small damaged file needs much memory.
const mostExpansion = 1 << 14

// unpack returns the values of a block.
//
// Parameters:
//   - b: the block.
//   - rows: the number of rows in a usual block.
func (w *worker) unpack(b *block, rows int) ([]byte, error) {
	size := b.size()
	if len(b.data) >= size {
		return b.data, nil
	}
	if size/mostExpansion > len(b.data)+1024 {
		return nil, errData
	}
	output := resize(&w.output, size)
	var err error
	switch w.compression {
	case compressionZIP1, compressionZIP16:
		if err = w.unzip(resize(&w.bytes, size), b.data); err == nil {
			mergeBytes(output, w.bytes)
		}
	case compressionRLE:
		if err = unpackRuns(resize(&w.bytes, size), b.data); err == nil {
			mergeBytes(output, w.bytes)
		}
	case compressionPIZ:
		err = w.unpackPIZ(output, b)
	case compressionPXR24:
		err = w.unpackPXR24(output, b)
	case compressionB44, compressionB44A:
		err = w.unpackB44(output, b)
	case compressionDWAA, compressionDWAB:
		err = w.unpackDWA(output, b, rows)
	default:
		err = errData
	}
	return output, err
}

// unzip decompresses data in the format of zlib. The output must have the correct size.
//
// Parameters:
//   - dst: the output.
//   - src: the compressed data.
func (w *worker) unzip(dst, src []byte) error {
	if n, err := w.inflate.Whole(dst, src); err != nil || n != len(dst) {
		return errData
	}
	return nil
}

// unpackRuns decompresses data with equal bytes. The output must have the correct size.
//
// Parameters:
//   - dst: the output.
//   - src: the compressed data.
func unpackRuns(dst, src []byte) error {
	for len(src) > 0 {
		count := int(int8(src[0]))
		src = src[1:]
		if count < 0 { // Different bytes.
			if count = -count; count > len(dst) || count > len(src) {
				return errData
			}
			copy(dst, src[:count])
			src = src[count:]
		} else {
			if count++; count > len(dst) || len(src) == 0 {
				return errData
			}
			for i := range dst[:count] {
				dst[i] = src[0]
			}
			src = src[1:]
		}
		dst = dst[count:]
	}
	if len(dst) != 0 {
		return errData
	}
	return nil
}

// mergeBytes calculates bytes from their differences. The first half of the input has the low bytes of all values and the second
// half has the high bytes.
//
// Parameters:
//   - dst: the output.
//   - src: the differences, plus 128.
func mergeBytes(dst, src []byte) {
	last := byte(128) // The first byte is not a difference.
	for i := range 2 {
		half := src[i*len(src)/2:][:len(src)/2]
		out := dst[i:]
		for j, v := range half {
			last += v - 128
			out[j*2] = last
		}
	}
}

// unpackPXR24 decompresses a block in which each channel has the differences between the values of a row. The bytes with the same
// weight are together. Floating-point values with 32 bits do not have the lowest byte.
//
// Parameters:
//   - dst: the output.
//   - b: the block.
func (w *worker) unpackPXR24(dst []byte, b *block) error {
	size := 0
	for _, c := range w.channels {
		size += b.width * b.height * c.packedSize()
	}
	src := resize(&w.bytes, size)
	if err := w.unzip(src, b.data); err != nil {
		return err
	}
	for range b.height {
		for _, c := range w.channels {
			planes := c.packedSize()
			row := src[:b.width*planes]
			src = src[b.width*planes:]
			var value uint32
			switch planes {
			case 2:
				high, low := row[:b.width], row[b.width:]
				for x, v := range high {
					value += uint32(v)<<8 | uint32(low[x])
					binary.LittleEndian.PutUint16(dst[x*2:], uint16(value))
				}
			case 3, 4:
				first, second, third := row[:b.width], row[b.width:][:b.width], row[b.width*2:][:b.width]
				for x, v := range first {
					value += uint32(v)<<24 | uint32(second[x])<<16 | uint32(third[x])<<8
					if planes == 4 {
						value += uint32(row[b.width*3+x])
					}
					binary.LittleEndian.PutUint32(dst[x*4:], value)
				}
			}
			dst = dst[b.width*c.size():]
		}
	}
	return nil
}

// packedSize returns the number of bytes that the PXR24 compression keeps for each value.
func (s sample) packedSize() int { return [...]int{sampleUint: 4, sampleHalf: 2, sampleFloat: 3}[s] }

// unpackB44 decompresses a block in which squares of 16 values with 16 bits have a fixed size. The other types have no compression.
//
// Parameters:
//   - dst: the output.
//   - b: the block.
func (w *worker) unpackB44(dst []byte, b *block) error {
	const (
		flatSize   = 3 // The size of a square with only one value.
		squareSize = 14
		flatMark   = 0xFC
	)
	src := b.data
	for _, c := range w.channels {
		rowSize := b.width * c.size()
		if c != sampleHalf {
			if len(src) < rowSize*b.height {
				return errData
			}
			for y := range b.height {
				copy(dst[y*b.rowSize:], src[:rowSize])
				src = src[rowSize:]
			}
			dst = dst[rowSize:]
			continue
		}
		for top := 0; top < b.height; top += 4 {
			for left := 0; left < b.width; left += 4 {
				if len(src) < flatSize {
					return errData
				}
				var square [16]uint16
				if src[2] == flatMark {
					first := fromOrdered(binary.BigEndian.Uint16(src))
					for i := range square {
						square[i] = first
					}
					src = src[flatSize:]
				} else {
					if len(src) < squareSize {
						return errData
					}
					unpackSquare(&square, (*[squareSize]byte)(src))
					src = src[squareSize:]
				}
				for y := range min(4, b.height-top) {
					row := dst[(top+y)*b.rowSize+left*2:]
					for x := range min(4, b.width-left) {
						binary.LittleEndian.PutUint16(row[x*2:], square[y*4+x])
					}
				}
			}
		}
		dst = dst[rowSize:]
	}
	return nil
}

// fromOrdered converts an integer to the bits of a floating-point number. The integers are in the sequence of the numbers.
//
// Parameters:
//   - v: the integer.
func fromOrdered(v uint16) uint16 {
	if v&0x8000 != 0 {
		return v & 0x7FFF
	}
	return ^v
}

// unpackSquare decodes 16 values. Most values are the sum of a different value and a difference with 6 bits.
//
// Parameters:
//   - dst: the values.
//   - src: the compressed data.
func unpackSquare(dst *[16]uint16, src *[14]byte) {
	shift := src[2] >> 2 & 15
	// The differences are in groups of four, in three bytes. The last group in the first column has only three.
	next := func(from uint16, position int) uint16 {
		at := position / 8
		bits := (uint(src[at])<<8 | uint(src[min(at+1, 13)])) >> (10 - uint(position%8)) & 63
		return from + uint16((bits-32)<<shift)
	}
	const start = 22 // The position of the first difference, in bits.
	dst[0] = binary.BigEndian.Uint16(src[:])
	for y := 1; y < 4; y++ {
		dst[y*4] = next(dst[y*4-4], start+(y-1)*6)
	}
	for x := 1; x < 4; x++ {
		for y := range 4 {
			dst[y*4+x] = next(dst[y*4+x-1], start+18+((x-1)*4+y)*6)
		}
	}
	for i, v := range dst {
		dst[i] = fromOrdered(v)
	}
}
