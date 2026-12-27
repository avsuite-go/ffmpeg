// Loop filter of Chinese AVS video
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdsp.c and libavcodec/cavs.c in FFmpeg 9.1.

package cavs

// limits has the parameters of the loop filter for an edge.
type limits struct{ edge, flat, change int32 }

// limits returns the parameters of the loop filter.
//
// Parameters:
//   - quantizer: the mean of the quantizers at the two sides of the edge.
func (d *decoder) limits(quantizer int) limits {
	strength, flat := min(max(quantizer+d.strengthOffset, 0), 63), min(max(quantizer+d.flatOffset, 0), 63)
	return limits{int32(edgeLimits[strength]), int32(flatLimits[flat]), int32(changeLimits[strength])}
}

// strength tells how much the loop filter changes an edge.
type strength uint8

const (
	strengthNone strength = iota
	strengthWeak
	strengthStrong
)

// edgeStrength returns the strength of the filter between two blocks.
//
// Parameters:
//   - a, b: the positions of the blocks. Refer to columns.
//   - both: the picture is a B-picture.
func (m *motionState) edgeStrength(a, b int, both bool) strength {
	if m.vectors[a].reference == isIntra || m.vectors[b].reference == isIntra {
		return strengthStrong
	}
	isFar := func(v, w *vector) bool {
		x, y := int32(v.x)-int32(w.x), int32(v.y)-int32(w.y)
		return max(x, -x, y, -y) >= 4 || v.reference != w.reference
	}
	if isFar(&m.vectors[a], &m.vectors[b]) || both && isFar(&m.vectors[a+backward], &m.vectors[b+backward]) {
		return strengthWeak
	}
	return strengthNone
}

// keepBorders keeps the last row and the last column of the macroblock before the loop filter changes them.
func (d *decoder) keepBorders() {
	for i := range d.corners {
		pix, stride := d.target(i)
		size, start := 8, d.x*chromaPitch+1
		if i == 0 {
			size, start = macroblockSize, d.x*macroblockSize
		}
		row := d.intraState.above[i][start:][:size]
		d.corners[i] = row[size-1]
		copy(row, pix[(size-1)*stride:])
		for y := range size {
			d.left[i][y+1] = pix[size-1+y*stride]
		}
	}
}

// filter applies the loop filter to the edges of the macroblock.
//
// Parameters:
//   - k: the type of the macroblock.
func (d *decoder) filter(k kind) {
	d.keepBorders()
	leftQuantizer, aboveQuantizer := d.leftQuantizer, int(d.aboveQuantizer[d.x])
	d.leftQuantizer, d.aboveQuantizer[d.x] = d.quantizer, uint8(d.quantizer)
	if d.isFilterOff {
		return
	}
	// Each edge has two parts. The edges are the left one, the vertical one in the middle, the top and the horizontal one in the middle.
	var edges [4][2]strength
	if k == kindIntra {
		edges = [4][2]strength{{strengthStrong, 0}, {strengthStrong, 0}, {strengthStrong, 0}, {strengthStrong, 0}}
	} else {
		both := k > kindQuarters
		division := k.divisions()
		if division.hasColumns {
			edges[1] = [2]strength{d.edgeStrength(first, right, both), d.edgeStrength(below, last, both)}
		}
		if division.hasRows {
			edges[3] = [2]strength{d.edgeStrength(first, below, both), d.edgeStrength(right, last, both)}
		}
		edges[0] = [2]strength{d.edgeStrength(left, first, both), d.edgeStrength(left+columns, below, both)}
		edges[2] = [2]strength{d.edgeStrength(above, first, both), d.edgeStrength(above+1, right, both)}
		if edges == ([4][2]strength{}) {
			return
		}
	}
	d.filterOuter(edges[0], hasLeft, leftQuantizer)
	pix, stride := d.target(0)
	l := d.limits(d.quantizer)
	filterLuma(pix, 8, 1, stride, &l, edges[1])
	filterLuma(pix, 8*stride, stride, 1, &l, edges[3])
	d.filterOuter(edges[2], hasAbove, aboveQuantizer)
}

// filterOuter filters the left edge or the top edge in all planes.
//
// Parameters:
//   - edge: the strengths of the two parts.
//   - side: hasLeft or hasAbove.
//   - quantizer: the quantizer of the macroblock at the other side.
func (d *decoder) filterOuter(edge [2]strength, side neighbor, quantizer int) {
	if d.neighbors&side == 0 {
		return
	}
	l := d.limits((d.quantizer + quantizer + 1) >> 1)
	for i := range 3 {
		plane, at := &d.current.planes[i], d.pixels[i]
		across, along := 1, plane.Stride
		if side == hasAbove {
			across, along = plane.Stride, 1
		}
		if i == 0 {
			filterLuma(plane.Pix, at, across, along, &l, edge)
			l = d.limits((int(chromaQuantizers[d.quantizer]) + int(chromaQuantizers[quantizer]) + 1) >> 1)
			continue
		}
		filterChroma(plane.Pix, at, across, along, &l, edge)
	}
}

// size returns the absolute value of a number.
//
// Parameters:
//   - v: the number.
func size(v int32) int32 { return max(v, -v) }

// line has three pixels at each side of an edge. The names p0 and q0 are for the pixels next to the edge.
type line struct{ p2, p1, p0, q0, q1, q2 int32 }

// read reads the pixels. The result is false if the filter does not change the edge.
//
// Parameters:
//   - pix: the pixels.
//   - at: the position of q0.
//   - across: the distance between two pixels of the line.
//   - l: the parameters.
func (n *line) read(pix []byte, at, across int, l *limits) bool {
	n.p0, n.q0 = int32(pix[at-across]), int32(pix[at])
	if size(n.p0-n.q0) >= l.edge {
		return false
	}
	n.p1, n.q1 = int32(pix[at-2*across]), int32(pix[at+across])
	if size(n.p1-n.p0) >= l.flat || size(n.q1-n.q0) >= l.flat {
		return false
	}
	n.p2, n.q2 = int32(pix[at-3*across]), int32(pix[at+2*across])
	return true
}

// filterLuma filters an edge of the luma with 16 pixels.
//
// Parameters:
//   - pix: the pixels.
//   - at: the position of the first pixel after the edge.
//   - across: the distance between two pixels in the direction across the edge.
//   - along: the distance between two pixels in the direction of the edge.
//   - l: the parameters.
//   - edge: the strengths of the two parts. If the first one is strong, it is for all pixels.
func filterLuma(pix []byte, at, across, along int, l *limits, edge [2]strength) {
	var n line
	if edge[0] == strengthStrong {
		for range macroblockSize {
			if n.read(pix, at, across, l) {
				smoothSide(pix, at-across, -across, n.p0, n.p1, n.p2, n.q0, l, true)
				smoothSide(pix, at, across, n.q0, n.q1, n.q2, n.p0, l, true)
			}
			at += along
		}
		return
	}
	for _, s := range edge {
		for i := range 8 {
			if at := at + i*along; s != strengthNone && n.read(pix, at, across, l) {
				p0, q0 := n.moveCloser(l)
				pix[at-across], pix[at] = byte(p0), byte(q0)
				if size(n.p2-n.p0) < l.flat {
					change := min(max(((p0-n.p1)*3+n.p2-q0+4)>>3, -l.change), l.change)
					pix[at-2*across] = clipByte(n.p1 + change)
				}
				if size(n.q2-n.q0) < l.flat {
					change := min(max(((n.q1-q0)*3+p0-n.q2+4)>>3, -l.change), l.change)
					pix[at+across] = clipByte(n.q1 - change)
				}
			}
		}
		at += 8 * along
	}
}

// moveCloser returns the new pixels next to the edge for the weak filter.
//
// Parameters:
//   - l: the parameters.
func (n *line) moveCloser(l *limits) (p0, q0 int32) {
	change := min(max(((n.q0-n.p0)*3+n.p1-n.q1+4)>>3, -l.change), l.change)
	return int32(clipByte(n.p0 + change)), int32(clipByte(n.q0 - change))
}

// smoothSide applies the strong filter to the pixels at one side of an edge.
//
// Parameters:
//   - pix: the pixels.
//   - at: the position of the pixel next to the edge.
//   - step: the distance to the next pixel away from the edge.
//   - v0, v1, v2: the pixels at this side. The first one is next to the edge.
//   - other: the pixel at the other side of the edge.
//   - l: the parameters.
//   - isLuma: change two pixels. If not, change one.
func smoothSide(pix []byte, at, step int, v0, v1, v2, other int32, l *limits, isLuma bool) {
	sum := v0 + other + 2
	if size(v2-v0) >= l.flat || size(v0-other) >= l.edge>>2+2 {
		pix[at] = byte((2*v1 + sum) >> 2)
		return
	}
	pix[at] = byte((v1 + v0 + sum) >> 2)
	if isLuma {
		pix[at+step] = byte((2*v1 + sum) >> 2)
	}
}

// filterChroma filters an edge of the chroma with 8 pixels.
//
// Parameters: refer to [filterLuma].
func filterChroma(pix []byte, at, across, along int, l *limits, edge [2]strength) {
	var n line
	if edge[0] == strengthStrong {
		for range 8 {
			if n.read(pix, at, across, l) {
				smoothSide(pix, at-across, -across, n.p0, n.p1, n.p2, n.q0, l, false)
				smoothSide(pix, at, across, n.q0, n.q1, n.q2, n.p0, l, false)
			}
			at += along
		}
		return
	}
	for _, s := range edge {
		for i := range 4 {
			if at := at + i*along; s != strengthNone && n.read(pix, at, across, l) {
				p0, q0 := n.moveCloser(l)
				pix[at-across], pix[at] = byte(p0), byte(q0)
			}
		}
		at += 4 * along
	}
}
