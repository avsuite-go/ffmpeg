// OpenEXR pictures: the method PIZ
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

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	bitmapSize = 1 << 13 // The number of bytes with one bit for each possible value.
	allValues  = 1 << 16
	codeCount  = allValues + 1 // The number of Huffman codes. The last one is for runs.
	vlcBits    = 12
)

// huffman decodes values with 16 bits.
type huffman struct {
	lengths [codeCount]uint8
	codes   []bitio.Code
	table   *bitio.VLC
	run     int32 // The symbol before a number of equal values.
}

// decode decompresses values.
//
// Parameters:
//   - dst: the output. If there are not sufficient values, the end becomes zero.
//   - data: the compressed data.
func (h *huffman) decode(dst []uint16, data *bitio.Bytes) error {
	first, last := int(int32(data.Little32())), int(int32(data.Little32()))
	data.Skip(4)
	size := int(data.Little32())
	data.Skip(4)
	if first < 0 || first >= codeCount || last < 0 || last >= codeCount {
		return errData
	}
	if err := h.readLengths(data, first, last); err != nil {
		return err
	}
	if size > 8*data.Left() {
		return errData
	}
	if err := h.makeTable(first, last); err != nil {
		return err
	}
	bits := bitio.NewReader(data.Rest())
	i := 0
	for bits.Position() < size && i < len(dst) {
		symbol, length := h.table.Find(bits.Window())
		bits.Skip(length)
		symbol &= allValues - 1 // An unknown code has the last value.
		if symbol != h.run {
			dst[i] = uint16(symbol)
			i++
			continue
		}
		count := int(bits.Bits(8))
		if i == 0 || count > len(dst)-i {
			return errData
		}
		value := dst[i-1]
		for range count {
			dst[i] = value
			i++
		}
	}
	clear(dst[i:])
	return nil
}

// readLengths reads the numbers of bits of the codes.
//
// Parameters:
//   - data: the compressed data.
//   - first, last: the first and the last code.
func (h *huffman) readLengths(data *bitio.Bytes, first, last int) error {
	const (
		shortRun = 59 // The first number for two or more codes that do not exist.
		longRun  = 63 // The number before a byte with the number of codes that do not exist.
	)
	clear(h.lengths[:])
	bits := bitio.NewReader(data.Rest())
	for i := first; i <= last; {
		if bits.Left() < 6 {
			return errData
		}
		length := int(bits.Bits(6))
		if length < shortRun {
			h.lengths[i] = uint8(length)
			i++
			continue
		}
		count := length - shortRun + 2
		if length == longRun {
			count = int(bits.Bits(8)) + longRun - shortRun + 2
		}
		if i += count; i > last+1 {
			return errData
		}
	}
	data.Skip((bits.Position() + 7) / 8)
	return nil
}

// makeTable calculates the codes from their lengths. The longest code is the smallest one.
//
// Parameters:
//   - first, last: the first and the last code.
func (h *huffman) makeTable(first, last int) error {
	const most = 32 // The most bits that this decoder can use.
	var next [59]uint64
	for _, length := range h.lengths {
		next[length]++
	}
	var code uint64
	for i := len(next) - 1; i > 0; i-- {
		count := next[i]
		next[i] = code
		code = (code + count) >> 1
	}
	h.run = -1
	h.codes = h.codes[:0]
	add := func(length uint8, symbol int32) error {
		if length > most {
			return picture.Unsupported("OpenEXR code length")
		}
		if length > 0 {
			h.codes = append(h.codes, bitio.Code{Bits: uint32(next[length]), Length: int(length), Symbol: symbol})
			next[length]++
		}
		return nil
	}
	for i := first; i < last; i++ {
		if err := add(h.lengths[i], int32(i)); err != nil {
			return err
		}
		if h.lengths[i] == 0 {
			h.run = int32(i)
		}
	}
	// The symbol for runs must be different from the symbols with a code.
	if first > 0 {
		h.run = 0
	} else if last < allValues-1 {
		h.run = allValues - 1
	}
	if h.run < 0 {
		return picture.Unsupported("OpenEXR code for runs")
	}
	err := add(h.lengths[last], h.run)
	if err != nil {
		return err
	}
	h.table, err = bitio.NewVLC(vlcBits, h.codes)
	return err
}

// unpackPIZ decompresses a block with a wavelet transform. The values are indexes into a table with the values that the block uses.
//
// Parameters:
//   - dst: the output.
//   - b: the block.
func (w *worker) unpackPIZ(dst []byte, b *block) error {
	data := bitio.NewBytes(b.data)
	first, last := int(data.Little16()), int(data.Little16())
	if last >= bitmapSize {
		return errData
	}
	clear(w.bitmap[:])
	if first <= last {
		data.Read(w.bitmap[first : last+1])
	}
	if data.Left() < 4 {
		return errData
	}
	w.values = w.values[:0]
	for i := range allValues {
		if i == 0 || w.bitmap[i>>3]>>(i&7)&1 != 0 {
			w.values = append(w.values, uint16(i))
		}
	}
	largest := len(w.values) - 1
	w.values = append(w.values, make([]uint16, allValues-len(w.values))...)
	data.Skip(4)
	words := resize(&w.words, len(dst)/2)
	if err := w.huffman.decode(words, &data); err != nil {
		return err
	}
	start := 0
	for _, c := range w.channels {
		step := c.size() / 2 // The high and the low bits of a large value have a different transform.
		for i := range step {
			restoreWavelet(words[start+i:], b.width, step, b.height, b.width*step, largest < 1<<14)
		}
		start += b.width * b.height * step
	}
	// The input has all rows of the first channel, then those of the next one.
	start, offset := 0, 0
	for _, c := range w.channels {
		count := b.width * c.size() / 2
		for y := range b.height {
			row := dst[y*b.rowSize+offset:]
			for x, v := range words[start+y*count:][:count] {
				binary.LittleEndian.PutUint16(row[x*2:], w.values[v])
			}
		}
		start += count * b.height
		offset += count * 2
	}
	return nil
}

// restoreWavelet reverses the wavelet transform of one channel.
//
// Parameters:
//   - data: the values.
//   - width, step: the number of columns, and the distance between them.
//   - height, stride: the number of rows, and the distance between them.
//   - isSmall: all values have 14 bits or less.
func restoreWavelet(data []uint16, width, step, height, stride int, isSmall bool) {
	pair := restorePair16
	if isSmall {
		pair = restorePair14
	}
	size := 1
	for size <= min(width, height) {
		size *= 2
	}
	for size /= 2; size > 1; size /= 2 {
		half := size / 2
		right, down := step*half, stride*half
		y := 0
		for ; y+size <= height; y += size {
			i := y * stride
			x := 0
			if isSmall {
				for ; x+size <= width; x += size {
					a, c := restorePair14(data[i], data[i+down])
					b, d := restorePair14(data[i+right], data[i+down+right])
					data[i], data[i+right] = restorePair14(a, b)
					data[i+down], data[i+down+right] = restorePair14(c, d)
					i += step * size
				}
			} else {
				for ; x+size <= width; x += size {
					a, c := restorePair16(data[i], data[i+down])
					b, d := restorePair16(data[i+right], data[i+down+right])
					data[i], data[i+right] = restorePair16(a, b)
					data[i+down], data[i+down+right] = restorePair16(c, d)
					i += step * size
				}
			}
			if width&half != 0 {
				data[i], data[i+down] = pair(data[i], data[i+down])
			}
		}
		if height&half != 0 {
			i := y * stride
			for x := 0; x+size <= width; x += size {
				data[i], data[i+right] = pair(data[i], data[i+right])
				i += step * size
			}
		}
	}
}

// restorePair14 calculates two values with 14 bits.
//
// Parameters:
//   - low, high: the average and the difference.
func restorePair14(low, high uint16) (a, b uint16) {
	difference := int32(int16(high))
	first := int32(int16(low)) + difference&1 + difference>>1
	return uint16(first), uint16(first - difference)
}

// restorePair16 calculates two values with 16 bits.
//
// Parameters:
//   - low, high: the average and the difference.
func restorePair16(low, high uint16) (a, b uint16) {
	b = low - high>>1
	return high + b - 1<<15, b
}
