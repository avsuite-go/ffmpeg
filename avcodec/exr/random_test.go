// Random OpenEXR pictures for the tests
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
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// randomPicture makes pictures with random data in each block.
type randomPicture struct {
	*rand.Rand
	compression compression
	channels    []sample
	noise       int // The number of different values in the data.
}

// little returns the bytes of numbers.
//
// Parameters:
//   - values: numbers with a fixed size, or bytes.
func little(values ...any) (data []byte) {
	for _, v := range values {
		data, _ = binary.Append(data, binary.LittleEndian, v)
	}
	return data
}

// zipBytes compresses data in the format of zlib.
//
// Parameters:
//   - data: the data.
func zipBytes(data []byte) []byte {
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	_, _ = w.Write(data)
	_ = w.Close()
	return out.Bytes()
}

// bytes returns random bytes.
//
// Parameters:
//   - size: the number of bytes.
func (r *randomPicture) bytes(size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(128 + r.IntN(r.noise) - r.noise/2)
	}
	return data
}

// packRuns compresses data with equal bytes.
//
// Parameters:
//   - data: the data.
func packRuns(data []byte) (out []byte) {
	for len(data) > 0 {
		n := 1
		for n < min(len(data), 128) && data[n] == data[0] {
			n++
		}
		if n > 1 {
			out = append(out, byte(n-1), data[0])
		} else {
			for n < min(len(data), 127) && data[n] != data[n-1] {
				n++
			}
			out = append(append(out, byte(-n)), data[:n]...)
		}
		data = data[n:]
	}
	return out
}

// huffman returns random values with Huffman codes.
//
// Parameters:
//   - count: the number of values.
//   - symbols: the possible values.
func (r *randomPicture) huffman(count int, symbols []uint16) []byte {
	symbols = slices.Compact(slices.Sorted(slices.Values(symbols)))
	first, last := int(symbols[0]), int(symbols[len(symbols)-1])+1
	// The last code is for runs.
	lengths := []int{0}
	for len(lengths) <= len(symbols) {
		i := r.IntN(len(lengths))
		if lengths[i] < 30 {
			lengths[i]++
			lengths = append(lengths, lengths[i])
		}
	}
	var next [59]uint32
	for _, l := range lengths {
		next[l]++
	}
	code := uint32(0)
	for l := 58; l > 0; l-- {
		n := next[l]
		next[l] = code
		code = (code + n) >> 1
	}
	codes := make([]uint32, len(lengths))
	for i, l := range lengths {
		codes[i] = next[l]
		next[l]++
	}
	var table, body bitio.Writer
	for i, s := 0, first; s <= last; {
		if i < len(symbols) && int(symbols[i]) == s || s == last {
			table.Bits(6, uint32(lengths[i]))
			i++
			s++
			continue
		}
		n := int(symbols[i]) - s
		switch {
		case n >= 6:
			n = min(n, 261)
			table.Bits(6, 63)
			table.Bits(8, uint32(n-6))
		case n >= 2:
			table.Bits(6, uint32(59+n-2))
		default:
			table.Bits(6, 0)
		}
		s += n
	}
	size := 0
	write := func(symbol int) {
		body.Bits(lengths[symbol], codes[symbol])
		size += lengths[symbol]
	}
	for i := 0; i < count; {
		if n := r.IntN(min(count-i, 255) + 1); i > 0 && r.IntN(4) == 0 {
			write(len(symbols))
			body.Bits(8, uint32(n))
			size += 8
			i += n
			continue
		}
		write(r.IntN(len(symbols)))
		i++
	}
	return little(uint32(first), uint32(last), uint32(0), uint32(size), uint32(0), table.Bytes(), body.Bytes())
}

// block returns the compressed data of a block.
//
// Parameters:
//   - width, height: the size.
//   - size: the number of bytes without compression.
func (r *randomPicture) block(width, height, size int) []byte {
	switch r.compression {
	case compressionRLE:
		return packRuns(r.bytes(size))
	case compressionZIP1, compressionZIP16:
		return zipBytes(r.bytes(size))
	case compressionPXR24:
		size = 0
		for _, c := range r.channels {
			size += width * height * c.packedSize()
		}
		return zipBytes(r.bytes(size))
	case compressionB44, compressionB44A:
		var data []byte
		for _, c := range r.channels {
			if c != sampleHalf {
				data = append(data, r.bytes(width*height*4)...)
				continue
			}
			for range (width + 3) / 4 * ((height + 3) / 4) {
				square := r.bytes(14)
				if r.IntN(4) == 0 {
					square = append(square[:2], 0xFC)
				}
				data = append(data, square...)
			}
		}
		return data
	case compressionPIZ:
		start := r.IntN(bitmapSize / 2)
		bitmap := make([]byte, 1+r.IntN(1<<r.IntN(13)))
		for i := range bitmap {
			bitmap[i] = byte(r.Uint32())
		}
		return little(uint16(start), uint16(start+len(bitmap)-1), bitmap, uint32(0), r.huffman(size/2, r.symbols(1<<16)))
	case compressionDWAA, compressionDWAB:
		return r.cosine(width, height)
	}
	return r.bytes(size)
}

// symbols returns random values.
//
// Parameters:
//   - limit: the largest value plus one.
func (r *randomPicture) symbols(limit int) []uint16 {
	symbols := make([]uint16, 1+r.IntN(min(r.noise*4, limit)))
	for i := range symbols {
		symbols[i] = uint16(r.IntN(limit))
	}
	return symbols
}

// cosine returns a block with DWA compression.
//
// Parameters:
//   - width, height: the size.
func (r *randomPicture) cosine(width, height int) []byte {
	squares := (width + 7) / 8 * ((height + 7) / 8)
	// The coefficients are small numbers with 16 bits, with marks for groups of zeros.
	symbols := make([]uint16, 1+r.IntN(200))
	for i := range symbols {
		symbols[i] = uint16(r.IntN(2)<<15 | r.IntN(0x3C00))
		if r.IntN(3) == 0 {
			symbols[i] = 0xFF00 | uint16(r.IntN(64))
		}
	}
	count, method := 1+r.IntN(squares*30), r.IntN(2)
	var ac []byte
	if method == 0 {
		ac = r.huffman(count, symbols)
	} else {
		for range count {
			ac = little(ac, symbols[r.IntN(len(symbols))])
		}
		ac = zipBytes(ac)
	}
	// The first coefficients are also small, because the result must not depend on the type of an infinite or undefined number.
	low, high := make([]byte, squares*3), make([]byte, squares*3)
	for i := range low {
		v := r.IntN(2)<<15 | r.IntN(0x4800)
		low[i], high[i] = byte(v), byte(v>>8)
	}
	averages := append(low, high...)
	for i := len(averages) - 1; i > 0; i-- {
		averages[i] += 128 - averages[i-1]
	}
	dc := zipBytes(averages)
	var runs []byte
	runsSize, alphaSize := 0, 0
	if len(r.channels) > 3 {
		alphaSize = width * height * 2
		runs = packRuns(r.bytes(alphaSize))
		runsSize = len(runs)
		runs = zipBytes(runs)
	}
	other := r.bytes(r.IntN(5))
	return little([]uint64{2, uint64(len(other)), uint64(len(other)), uint64(len(ac)), uint64(len(dc)), uint64(len(runs)),
		uint64(runsSize), uint64(alphaSize), uint64(count), uint64(squares * 3), uint64(method)}, uint16(2), other, ac, dc, runs)
}

// appendAttribute adds an attribute to a header.
//
// Parameters:
//   - data: the header.
//   - name, kind: the name and the type.
//   - values: the value.
func appendAttribute(data []byte, name, kind string, values ...any) []byte {
	value := little(values...)
	return little(data, []byte(name), byte(0), []byte(kind), byte(0), uint32(len(value)), value)
}

// newRandomClip returns a clip with one picture.
//
// Parameters:
//   - seed: selects the picture.
//   - size: the largest width and height.
func newRandomClip(seed uint64, size int) *codectest.Clip {
	r := &randomPicture{Rand: rand.New(rand.NewPCG(seed, 0)), compression: compression(seed % 10)}
	r.noise = 2 << r.IntN(8)
	names := [...]string{"ABGR", "BGR", "Y", "AY", "XYZ", "ABCGR"}[r.IntN(6)]
	kind := sample(r.IntN(int(samples)))
	if r.compression >= compressionDWAA && len(names) != 3 {
		names = "ABGR"
	}
	var list []byte
	r.channels = nil
	rowSize := 0
	for _, name := range names {
		c := kind
		if name == 'C' && r.compression < compressionDWAA {
			c = sample(r.IntN(int(samples))) // The decoder does not show this channel.
		}
		r.channels = append(r.channels, c)
		rowSize += c.size()
		list = little(list, byte(name), byte(0), uint32(c), uint32(0), uint32(1), uint32(1))
	}
	width, height := 1+r.IntN(size), 1+r.IntN(size)
	columns, rows, x, y := width, height, 0, 0
	if r.IntN(2) == 0 { // The file does not contain the same part as the picture.
		x, y = r.IntN(20)-10, r.IntN(20)-10
		columns, rows = 1+r.IntN(size), 1+r.IntN(size)
	}
	tileWidth, tileHeight := columns, blockRows[r.compression]
	isTiled := r.IntN(3) == 0
	flags := uint32(2)
	if isTiled {
		flags |= 0x200
		tileWidth, tileHeight = 8+r.IntN(size), 8+r.IntN(size)
	}
	file := little(uint32(20000630), flags)
	file = appendAttribute(file, "channels", "chlist", list, byte(0))
	file = appendAttribute(file, "compression", "compression", byte(r.compression))
	file = appendAttribute(file, "dataWindow", "box2i", []int32{int32(x), int32(y), int32(x + columns - 1), int32(y + rows - 1)})
	file = appendAttribute(file, "displayWindow", "box2i", []int32{0, 0, int32(width - 1), int32(height - 1)})
	file = appendAttribute(file, "lineOrder", "lineOrder", byte(0))
	file = appendAttribute(file, "pixelAspectRatio", "float", math.Float32bits(float32(1+r.IntN(3))/2))
	if isTiled {
		file = appendAttribute(file, "tiles", "tiledesc", uint32(tileWidth), uint32(tileHeight), byte(0))
	}
	file = append(appendAttribute(file, "screenWindowWidth", "float", uint32(0)), 0)

	blocks := (columns + tileWidth - 1) / tileWidth * ((rows + tileHeight - 1) / tileHeight)
	var table, body []byte
	for top := 0; top < rows; top += tileHeight {
		for left := 0; left < columns; left += tileWidth {
			table = little(table, uint64(len(file)+blocks*8+len(body)))
			w, h := min(tileWidth, columns-left), min(tileHeight, rows-top)
			data := r.block(w, h, w*h*rowSize)
			if len(data) >= w*h*rowSize {
				data = r.bytes(w * h * rowSize)
			}
			if isTiled {
				body = little(body, uint32(left/tileWidth), uint32(top/tileHeight), uint64(0))
			} else {
				body = little(body, int32(y+top))
			}
			body = little(body, uint32(len(data)), data)
		}
	}
	clip := codectest.NewClip("exr", "exr ", width, height)
	clip.Packets = [][]byte{little(file, table, body)}
	return clip
}
