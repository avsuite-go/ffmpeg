// The packets of the JPEG 2000 encoder
// Copyright (c) 2007 Kamil Nowosad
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

// Ported to Go from libavcodec/j2kenc.c in FFmpeg 9.1.

package jpeg2000

import (
	"encoding/binary"
	"math/bits"
)

// These are the optional markers in packets.
const (
	markerPacket    = 0xFF91 // Before a packet.
	markerHeaderEnd = 0xFF92 // After the header of a packet.
)

// A treeWriter is a [tagTree] with the state of the encoder.
type treeWriter []struct {
	value  uint8
	low    uint8 // The decoder knows that the value is not less than this number.
	known  bool  // The decoder knows the value.
	parent int32
}

// newTreeWriter makes a tree.
//
// Parameters:
//   - width, height: the size of the table.
func newTreeWriter(width, height int) treeWriter {
	nodes := newTagTree(width, height)
	t := make(treeWriter, len(nodes))
	for i := range t {
		t[i].parent = nodes[i].parent
	}
	return t
}

// clear prepares the tree for new values.
func (t treeWriter) clear() {
	for i := range t {
		t[i].value, t[i].low, t[i].known = 0xFF, 0, false
	}
}

// set changes a value.
//
// Parameters:
//   - leaf: the index of the value.
//   - value: the value.
func (t treeWriter) set(leaf int, value uint8) {
	for at := int32(leaf); at >= 0 && t[at].value > value; at = t[at].parent {
		t[at].value = value
	}
}

// A packetWriter writes the packets of a tile.
type packetWriter struct {
	data       []byte
	used       int  // The number of bits in the last byte of the header.
	isEstimate bool // Do not write the data of the blocks, but only calculate the size.
	omitted    int  // The number of bytes that are not in data because of isEstimate.
}

// size returns the number of bytes after all packets.
func (w *packetWriter) size() int { return len(w.data) + w.omitted }

// bits writes a number to the header.
//
// Parameters:
//   - v: the number.
//   - count: the number of bits.
func (w *packetWriter) bits(v, count int) {
	for i := count - 1; i >= 0; i-- {
		if w.used == 8 {
			w.used = 0
			if w.data[len(w.data)-1] == 0xFF {
				w.used = 1 // The highest bit after a byte with the value 0xFF is always zero.
			}
			w.data = append(w.data, 0)
		}
		w.data[len(w.data)-1] |= byte(v >> i & 1 << (7 - w.used))
		w.used++
	}
}

// endHeader completes the header.
//
// Parameters:
//   - hasMarker: true to write a marker after it.
func (w *packetWriter) endHeader(hasMarker bool) {
	if w.data[len(w.data)-1] == 0xFF {
		w.data = append(w.data, 0)
	}
	if hasMarker {
		w.data = binary.BigEndian.AppendUint16(w.data, markerHeaderEnd)
	}
}

// tagValue writes a value in a tag tree. Refer to [headerBits.tagValue].
//
// Parameters:
//   - t: the tree.
//   - leaf: the index of the value.
//   - limit: the function writes the value only if it is less than this number.
func (w *packetWriter) tagValue(t treeWriter, leaf, limit int) {
	var path [32]int32
	depth := 0
	for at := int32(leaf); at >= 0; at = t[at].parent {
		path[depth] = at
		depth++
	}
	low := 0
	for depth--; depth >= 0; depth-- {
		n := &t[path[depth]]
		low = max(low, int(n.low))
		w.bits(0, min(int(n.value), limit)-low)
		low = min(int(n.value), limit)
		if int(n.value) < limit && !n.known {
			w.bits(1, 1)
			n.known = true
		}
		n.low = uint8(low)
	}
}

// passes writes the number of new coding passes of a code block. Refer to [headerBits.passes].
//
// Parameters:
//   - n: the number.
func (w *packetWriter) passes(n int) {
	switch {
	case n == 1:
		w.bits(0, 1)
	case n == 2:
		w.bits(2, 2)
	case n < 6:
		w.bits(3<<2|(n-3), 4)
	case n < 37:
		w.bits(15<<5|(n-6), 9)
	default:
		w.bits(0x1FF<<7|(n-37), 16)
	}
}

// packetOptions has the properties of all packets.
type packetOptions struct {
	order                     uint8 // Refer to orderLRCP.
	hasMarkers, hasHeaderEnds bool
	guardBits                 int
}

// writePackets writes the packets of a tile.
//
// Parameters:
//   - t: the tile.
//   - layers: the number of layers.
//   - o: the properties.
func (w *packetWriter) writePackets(t *encodedTile, layers int, o *packetOptions) {
	number := 0
	write := func(component, level, layer int) {
		l := &t.components[component].levels[level]
		if l.isEmpty() {
			return
		}
		if o.hasMarkers {
			w.data = binary.BigEndian.AppendUint16(w.data, markerPacket)
			w.data = append(w.data, 0, 4, byte(number>>8), byte(number))
		}
		w.writePacket(l, layer, layers, o)
		number++
	}
	components, levels := len(t.components), len(t.components[0].levels)
	switch o.order {
	case orderLRCP:
		each(layers, levels, components, func(layer, level, component int) { write(component, level, layer) })
	case orderRLCP:
		each(levels, layers, components, func(level, layer, component int) { write(component, level, layer) })
	case orderRPCL:
		each(levels, components, layers, func(level, component, layer int) { write(component, level, layer) })
	default: // Each level has only one position, and thus orderPCRL and orderCPRL are equal.
		each(components, levels, layers, write)
	}
}

// each calls a function for all combinations of three numbers. The last number changes first.
//
// Parameters:
//   - a, b, c: the limits of the numbers.
//   - do: the function.
func each(a, b, c int, do func(i, j, k int)) {
	for i := range a {
		for j := range b {
			for k := range c {
				do(i, j, k)
			}
		}
	}
}

// writePacket writes the packet of a resolution level.
//
// Parameters:
//   - l: the level.
//   - layer: the number of the layer.
//   - layers: the number of layers.
//   - o: the properties of the packets.
func (w *packetWriter) writePacket(l *encodedLevel, layer, layers int, o *packetOptions) {
	isEmpty := true
	for i := range l.bands {
		b := &l.bands[i]
		if layer == 0 {
			b.startHeaders(layers, o.guardBits)
		}
		for j := range b.blocks {
			isEmpty = isEmpty && b.blocks[j].layers[layer].passes == 0
		}
	}
	w.data, w.used = append(w.data, 0), 0
	if isEmpty {
		w.bits(0, 1)
		w.endHeader(o.hasHeaderEnds)
		return
	}
	w.bits(1, 1)
	isLast := layer == layers-1
	for i := range l.bands {
		b := &l.bands[i]
		for j := range b.blocks {
			w.writeBlockHeader(b, j, layer, isLast)
		}
	}
	w.endHeader(o.hasHeaderEnds)
	for i := range l.bands {
		for j := range l.bands[i].blocks {
			b := &l.bands[i].blocks[j]
			part := &b.layers[layer]
			if part.passes == 0 {
				continue
			}
			if w.isEstimate {
				w.omitted += b.size(layer, isLast)
				continue
			}
			w.data = append(w.data, b.data[part.start:part.end]...)
			if isLast {
				tail := &b.passes[part.total-1].tail
				w.data = append(w.data, tail.bytes[:tail.size]...)
			}
		}
	}
}

// startHeaders prepares the values for the headers of all layers.
//
// Parameters:
//   - layers: the number of layers.
//   - guardBits: the number of guard bits.
func (b *encodedBand) startHeaders(layers, guardBits int) {
	b.included.clear()
	b.zeros.clear()
	for i := range b.blocks {
		block := &b.blocks[i]
		block.isIncluded, block.lengthBits = false, 3
		first := 0
		for first < layers && block.layers[first].passes == 0 {
			first++
		}
		b.included.set(i, uint8(first))
		b.zeros.set(i, uint8(b.exponent+guardBits-1-block.planes))
	}
}

// size returns the number of bytes of a layer.
//
// Parameters:
//   - layer: the number of the layer. It has one or more passes.
//   - isLast: true if there is no other layer. Then the tail of the arithmetic code follows.
func (b *encodedBlock) size(layer int, isLast bool) int {
	part := &b.layers[layer]
	size := part.end - part.start
	if isLast {
		size += b.passes[part.total-1].tail.size
	}
	return size
}

// writeBlockHeader writes the properties of a code block.
//
// Parameters:
//   - b: the band.
//   - index: the number of the code block.
//   - layer: the number of the layer.
//   - isLast: refer to [encodedBlock.size].
func (w *packetWriter) writeBlockHeader(b *encodedBand, index, layer int, isLast bool) {
	block := &b.blocks[index]
	passes := block.layers[layer].passes
	if block.isIncluded {
		w.bits(min(passes, 1), 1)
	} else {
		w.tagValue(b.included, index, layer+1)
	}
	if passes == 0 {
		return
	}
	if !block.isIncluded {
		const more = 100 // This is more than all values.
		w.tagValue(b.zeros, index, more)
		block.isIncluded = true
	}
	w.passes(passes)
	size := block.size(layer, isLast)
	passBits := bits.Len(uint(passes)) - 1
	more := max(0, max(1, bits.Len(uint(size)))-block.lengthBits-passBits)
	block.lengthBits += more
	w.bits(1<<(more+1)-2, more+1)
	w.bits(size, block.lengthBits+passBits)
}
