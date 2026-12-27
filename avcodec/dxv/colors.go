// DXV compression of blocks with all colors
// Copyright (C) 2015 Vittorio Giovara <vittorio.giovara@gmail.com>
// Copyright (C) 2018 Paul B Mahol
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

// Ported to Go from libavcodec/dxv.c in FFmpeg 9.1.

package dxv

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// wordReader copies words with 32 bits from the packet or from an earlier position in the texture. A code with 2 bits selects this.
type wordReader struct {
	*bitio.Bytes
	words []uint32 // The texture.
	at    int      // The position in the texture.
	unit  int      // The distances are multiples of this number of words.
	codes uint32
	left  int // The number of codes that remain.
}

// code reads a code. It returns false at the end of the packet.
//
// Parameters:
//   - least: the smallest number of bytes that the packet must have for new codes.
func (w *wordReader) code(least int) (code uint32, ok bool) {
	if w.left == 0 {
		if w.Left() < least {
			return 0, false
		}
		w.codes, w.left = w.Little32(), 16
	}
	code = w.codes & 3
	w.codes >>= 2
	w.left--
	return code, true
}

// distance reads the distance to an earlier position. It is zero if the word is in the packet.
func (w *wordReader) distance() (distance int, ok bool) {
	code, ok := w.code(4)
	switch code {
	case 0:
		return 0, ok
	case 1:
		distance = 1
	case 2:
		distance = int(w.Byte()) + 2
	case 3:
		distance = int(w.Little16()) + 0x102
	}
	distance *= w.unit
	return distance, distance <= w.at
}

// copyWords copies words from an earlier position, or from the packet if the distance is zero.
//
// Parameters:
//   - count: the number of words.
//   - distance: the distance to the earlier position.
func (w *wordReader) copyWords(count, distance int) {
	for range count {
		if distance == 0 {
			w.words[w.at] = w.Little32()
		} else {
			w.words[w.at] = w.words[w.at-distance]
		}
		w.at++
	}
}

// copyPair reads two words. They have the same distance, or each word has its own distance.
func (w *wordReader) copyPair() bool {
	distance, ok := w.distance()
	if !ok || distance != 0 {
		if ok {
			w.copyWords(2, distance)
		}
		return ok
	}
	for range 2 {
		if distance, ok = w.distance(); !ok {
			return false
		}
		w.copyWords(1, distance)
	}
	return true
}

// newWordReader starts the decompression. It copies the first block.
//
// Parameters:
//   - d: the decoder.
//   - r: the packet.
//   - unit: the number of words in a block.
func newWordReader(d *decoder, r *bitio.Bytes, unit int) *wordReader {
	w := &wordReader{Bytes: r, words: avutil.View[uint32](d.texture.data[:d.texture.size]), unit: unit}
	w.copyWords(unit, 0)
	return w
}

// decompressDXT1 reads blocks with 8 bytes.
//
// Parameters:
//   - r: the packet.
func (d *decoder) decompressDXT1(r *bitio.Bytes) error {
	w := newWordReader(d, r, 2)
	for w.at+2 <= len(w.words) {
		if !w.copyPair() {
			return errData
		}
	}
	return nil
}

// run reads the number of additional blocks that repeat the block before them. Large numbers continue in the next bytes.
//
// Parameters:
//   - r: the packet.
func run(r *bitio.Bytes) int {
	count := int(r.Byte())
	if count == 0xFF {
		for more := 0xFFFF; more == 0xFFFF; count += more {
			more = int(r.Little16())
		}
	}
	return count
}

// decompressDXT5 reads blocks with 16 bytes. The first half of a block has the alpha values.
//
// Parameters:
//   - r: the packet.
func (d *decoder) decompressDXT5(r *bitio.Bytes) error {
	const unit = 4
	w := newWordReader(d, r, unit)
	repeats := 0 // The number of next blocks with the same alpha values.
	for w.at+2 <= len(w.words) {
		if repeats > 0 {
			repeats--
			w.copyWords(2, unit)
		} else {
			if w.Left() < 1 {
				return errData
			}
			switch code, _ := w.code(1); code {
			case 0: // Complete blocks.
				count := min(run(r)+1, (len(w.words)-w.at)/unit)
				w.copyWords(count*unit, unit)
				continue
			case 1:
				repeats = run(r)
				w.copyWords(2, unit)
			case 2:
				distance := 2*unit + unit*int(w.Little16())
				if distance > w.at {
					return errData
				}
				w.copyWords(2, distance)
			case 3:
				w.copyWords(2, 0)
			}
		}
		if w.at+2 > len(w.words) || !w.copyPair() {
			return errData
		}
	}
	return nil
}

// little16 reads a number with 16 bits.
//
// Parameters:
//   - data: the number.
func little16(data []byte) uint32 { return uint32(binary.LittleEndian.Uint16(data)) }
