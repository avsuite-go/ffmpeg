// DXV compression of blocks with one component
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
	"math/bits"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

const (
	blockSize = 8    // The number of bytes in a block with one component.
	stateBits = 10   // The number of bits in the state of the entropy decoder.
	states    = 1024 // The number of states.
)

// transition is an entry in the table of the entropy decoder. It is a finite state entropy decoder (tANS).
type transition struct {
	next   uint16
	symbol uint8
	bits   uint8 // The number of bits to add to the next state.
}

// readFrequencies reads the frequency of each symbol. The sum of all frequencies is 1024.
//
// Parameters:
//   - r: the packet.
func readFrequencies(r *bitio.Bytes) (table []uint32, ok bool) {
	table = make([]uint32, 0, 256)
	half, mask, left, size := uint32(states/2), uint32(states-1), uint32(states), stateBits
	window, available := r.Little32()>>2, 30
	for left != 0 {
		if len(table) == cap(table) {
			return nil, false
		}
		value := window & mask
		left -= value
		window >>= size
		available -= size
		table = append(table, value)
		if available < 16 {
			if r.Left() <= 0 {
				return nil, false
			}
			window += uint32(r.Little16()) << available
			available += 16
		}
		if left < half {
			half >>= 1
			mask >>= 1
			size--
		}
	}
	for len(table) > 0 && table[len(table)-1] == 0 {
		table = table[:len(table)-1]
	}
	if available >= 16 {
		r.Skip(-2)
	}
	return table, len(table) > 0
}

// newTransitions makes the table of the entropy decoder.
//
// Parameters:
//   - frequencies: the frequency of each symbol.
func newTransitions(frequencies []uint32) (table [states]transition, ok bool) {
	var ends, next [257]uint32 // The end of the states of each symbol, and the next number of a state.
	sum := uint32(0)
	for i, f := range frequencies {
		sum += f
		ends[i], next[i] = sum, f
	}
	symbol := 0
	for symbol < 256 && ends[symbol] == 0 {
		symbol++
	}
	at := 0
	for i := range states {
		table[at].symbol = uint8(symbol)
		for symbol < 256 && uint32(i+2) > ends[symbol] {
			symbol++
		}
		at = (at - 383) & (states - 1)
	}
	for i := range table {
		t := &table[i]
		number := next[t.symbol]
		next[t.symbol]++
		if number == 0 || number >= 2*states {
			return table, false
		}
		t.bits = uint8(stateBits + 1 - bits.Len32(number))
		t.next = uint16(number<<t.bits - states)
	}
	return table, true
}

// readSymbols decodes symbols with the entropy decoder. It reads the bits from the end to the start.
//
// Parameters:
//   - r: the packet.
//   - dst: the symbols.
func readSymbols(r *bitio.Bytes, dst []byte) bool {
	frequencies, ok := readFrequencies(r)
	if !ok {
		return false
	}
	table, ok := newTransitions(frequencies)
	if !ok {
		return false
	}
	data := r.Rest()
	size := int(r.Little32()) // In bits.
	last := (size+7)>>3 - 4
	if last <= 0 || r.Left() < last {
		return false
	}
	at := last
	window := little16(data[at:]) | little16(data[at+2:])<<16
	shift := 17 - (size-1)&7 // The number of bits that the decoder used from the window.
	state := window >> (32 - shift) & (states - 1)
	for i := range dst {
		t := &table[state]
		dst[i] = t.symbol
		extra := window << shift >> 1 >> (31 - t.bits&31)
		shift += int(t.bits)
		at -= shift >> 3
		if at < 0 {
			return false
		}
		shift &= 7
		state = (uint32(t.next) + extra) & (states - 1)
		window = little16(data[at:]) | little16(data[at+2:])<<16
	}
	r.Skip(last)
	return true
}

// readCommands reads the commands for blocks.
//
// Parameters:
//   - r: the packet.
//   - count, limit: the number of commands, and the largest permitted number.
func readCommands(r *bitio.Bytes, count, limit int) (commands []byte, ok bool) {
	if count > limit {
		return nil, false
	}
	commands = make([]byte, count)
	switch r.PeekByte() & 3 {
	case 0: // The commands have no compression.
		r.Skip(1)
		return commands, r.Read(commands) == count
	case 1: // All commands are equal.
		r.Skip(1)
		value := r.Byte()
		for i := range commands {
			commands[i] = value
		}
		return commands, true
	}
	return commands, readSymbols(r, commands)
}

// component decompresses the blocks of one component. A block has two values at its start and 6 bytes with a code for each pixel. The
// decoder uses parts of earlier blocks: the values, the first half of the codes, and the last half of the codes.
type component struct {
	commands []byte
	step     int // The distance to the last block of the same component.
	repeats  int // The number of next blocks that are the same as the last block.
	// These are the positions of earlier values and codes plus one. The index is a hash of the data. Zero shows an empty entry.
	values, codes [256]int32
}

// hash returns the index of data in a table.
//
// Parameters:
//   - v: the data.
func hash(v uint32) uint32 { return v * 0x9E3779B1 >> 24 }

// remember puts parts of a block into the tables.
//
// Parameters:
//   - data: the texture.
//   - at: the position of the block.
//   - values, codes: tell which parts to remember.
func (c *component) remember(data []byte, at int, values, codes bool) {
	if values {
		c.values[hash(little16(data[at:]))] = int32(at) + 1
	}
	if codes {
		c.codes[hash(little16(data[at+2:])|uint32(data[at+4])<<16)] = int32(at) + 3
	}
}

// find reads an index and returns the data at a position in a table.
//
// Parameters:
//   - r: the packet.
//   - data: the texture.
//   - table: the positions.
func find(r *bitio.Bytes, data []byte, table *[256]int32) []byte {
	if position := table[r.Byte()]; position != 0 {
		return data[position-1:]
	}
	return nil
}

// readBlock writes one block.
//
// Parameters:
//   - r: the packet.
//   - data: the texture.
//   - at: the position of the block.
func (c *component) readBlock(r *bitio.Bytes, data []byte, at int) bool {
	block, last := data[at:at+blockSize], data[at-c.step:]
	if c.repeats > 0 {
		c.repeats--
		copy(block, last)
		return true
	}
	if len(c.commands) == 0 {
		return false
	}
	command := int(c.commands[0])
	c.commands = c.commands[1:]
	switch command {
	case 0: // Four blocks and more.
		if command = int(r.Byte()); command == 0xFF {
			for more := 0xFFFF; more == 0xFFFF; command += more {
				if r.Left() <= 0 {
					return false
				}
				more = int(r.Little16())
			}
		}
		c.repeats = command + 3
		copy(block, last)
		return true
	case 1:
		copy(block, last)
		return true
	case 2:
		earlier := c.earlier(r, data, at)
		if earlier == nil {
			return false
		}
		copy(block, earlier)
		c.remember(data, at, true, true)
		return true
	}
	if command > 17 {
		return true // The block keeps the data of the last picture.
	}
	// The command tells where the values are, and where the two halves of the codes are.
	source, kind := (command-3)/5, (command-3)%5
	values := last
	if source == 1 {
		values = find(r, data, &c.values)
	}
	var first, second []byte
	isFound := true
	switch kind {
	case 1:
		first = find(r, data, &c.codes)
		isFound = first != nil
	case 2:
		second = find(r, data, &c.codes)
		isFound = second != nil
	case 3:
		first, second = find(r, data, &c.codes), find(r, data, &c.codes)
		isFound = first != nil && second != nil
	case 4:
		if earlier := c.earlier(r, data, at); earlier != nil {
			first, second = earlier[2:], earlier[5:]
		} else {
			isFound = false
		}
	}
	if values == nil || !isFound {
		return false
	}
	// part copies the data, or reads them from the packet if they are not in an earlier block.
	part := func(dst, src []byte) {
		if src == nil {
			clear(dst)
			r.Read(dst)
		} else {
			copy(dst, src)
		}
	}
	if source == 0 {
		values = nil
	}
	part(block[:2], values)
	part(block[2:5], first)
	part(block[5:], second)
	c.remember(data, at, source == 0, kind != 3 && command != 4)
	return true
}

// earlier reads a distance and returns the data at this distance before a block, or nil if the distance is not correct.
//
// Parameters:
//   - r: the packet.
//   - data: the texture.
//   - at: the position of the block.
func (c *component) earlier(r *bitio.Bytes, data []byte, at int) []byte {
	if distance := c.step * (int(r.Little16()) + 1); distance <= at {
		return data[at-distance:]
	}
	return nil
}

// decompress reads a texture with one or two components.
//
// Parameters:
//   - b: the texture.
//   - r: the packet.
//   - limits: the largest number of commands for each component.
func decompress(b *blocks, r *bitio.Bytes, limits ...int) error {
	start := r.Position()
	offset := int(int32(r.Little32())) // The position of the commands.
	counts := make([]int, len(limits))
	for i := range counts {
		counts[i] = int(r.Little32())
	}
	header := 4 + 4*len(limits)
	if offset < header || offset-header > r.Left() {
		return errData
	}
	data := r.Position()
	r.Seek(start + offset)
	parts := make([]component, len(limits))
	for i := range parts {
		commands, ok := readCommands(r, counts[i], limits[i])
		if !ok {
			return errData
		}
		parts[i].commands, parts[i].step = commands, blockSize*len(limits)
	}
	end := r.Position()
	r.Seek(data)
	at := 0
	for i := range parts {
		block := b.data[at:][:blockSize]
		clear(block)
		r.Read(block)
		parts[i].remember(b.data, at, true, true)
		at += blockSize
	}
	for at < b.size {
		for i := range parts {
			if !parts[i].readBlock(r, b.data, at) {
				return errData
			}
			at += blockSize
		}
	}
	r.Seek(end)
	return nil
}

// decompressYCG6 reads a texture with the brightness and a texture with the two color differences.
//
// Parameters:
//   - r: the packet.
func (d *decoder) decompressYCG6(r *bitio.Bytes) error {
	pixels := d.width * d.height
	if err := decompress(&d.texture, r, pixels/16); err != nil {
		return err
	}
	return decompress(&d.chroma, r, pixels/32, pixels/32)
}

// decompressYG10 reads a texture with the brightness and alpha, and a texture with the two color differences.
//
// Parameters:
//   - r: the packet.
func (d *decoder) decompressYG10(r *bitio.Bytes) error {
	pixels := d.width * d.height
	if err := decompress(&d.texture, r, pixels/16, pixels/16); err != nil {
		return err
	}
	return decompress(&d.chroma, r, pixels/32, pixels/32)
}
