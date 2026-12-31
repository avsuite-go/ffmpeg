// LZW encoder
// Copyright (c) 2007 Bartlomiej Wolowiec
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

// Ported to Go from libavcodec/lzwenc.c in FFmpeg 9.1.

package lzw

import "github.com/avsuite-go/ffmpeg/internal/bitio"

const (
	clearCode = 256 // Removes all codes from the table.
	endCode   = 257
	firstCode = 258 // The first code for more than one byte.
	firstBits = 9

	slotCount = 1 << 14 // There are four slots for each code. Thus, the encoder usually finds a code in the first slot.
)

// Encoder compresses streams of bytes. Call [Encoder.Reset] before the first use.
type Encoder struct {
	little bitio.LittleWriter // Gets the codes of a GIF file.
	big    bitio.Writer       // Gets the codes of a TIFF file.
	tiff   bool

	last int // The code for the bytes that are not in the output, or none.
	size int // The number of bits of a code.
	next int // The number of the next new code.

	// slots contains the codes for more than one byte. The low 12 bits of a slot are the code. The other bits are the code for
	// the bytes before the last one, and the last byte. An empty slot is zero.
	slots [slotCount]uint32
}

// Reset prepares the encoder for a new stream.
//
// Parameters:
//   - tiff: true for a TIFF file, false for a GIF file. The encoder does not divide the stream into the blocks of a GIF file.
//   - buffer: the memory for the output. The encoder makes it larger if this is necessary.
func (e *Encoder) Reset(tiff bool, buffer []byte) {
	if e.tiff = tiff; tiff {
		e.big = bitio.NewWriter(buffer)
	} else {
		e.little = bitio.NewLittleWriter(buffer)
	}
	e.last, e.size = none, firstBits
}

// writeCode writes a code.
//
// Parameters:
//   - code: the code.
func (e *Encoder) writeCode(code int) {
	if e.tiff {
		e.big.Bits(e.size, uint32(code))
	} else {
		e.little.Bits(e.size, uint32(code))
	}
}

// restart removes all codes from the table.
func (e *Encoder) restart() {
	e.writeCode(clearCode)
	e.size, e.next = firstBits, firstCode
	clear(e.slots[:])
}

// Write compresses data.
//
// Parameters:
//   - data: the data.
func (e *Encoder) Write(data []byte) {
	if len(data) == 0 {
		return
	}
	if e.last == none {
		e.restart()
		e.last, data = int(data[0]), data[1:]
	}
	last := e.last
	for _, v := range data {
		key := uint32(last)<<8 | uint32(v)
		at := key * 0x9E3779B1 >> 18 // The product puts similar keys in different slots.
		for e.slots[at] != 0 && e.slots[at]>>mostBits != key {
			at = (at + 1) % slotCount
		}
		if e.slots[at] != 0 {
			last = int(e.slots[at] % tableSize)
			continue
		}
		e.writeCode(last)
		last = int(v)
		e.slots[at] = key<<mostBits | uint32(e.next)
		e.next++
		limit := 1 << e.size
		if !e.tiff {
			limit++
		}
		if e.next >= limit {
			e.size++
		}
		if e.next >= tableSize-1 {
			e.restart()
		}
	}
	e.last = last
}

// Finish writes the end of the stream and returns the compressed data. The data is valid until the next call of [Encoder.Reset].
func (e *Encoder) Finish() []byte {
	if e.last != none {
		e.writeCode(e.last)
	}
	e.writeCode(endCode)
	if e.tiff {
		return e.big.Bytes()
	}
	e.little.Bits(1, 0) // As in FFmpeg. It can add a byte.
	return e.little.Bytes()
}
