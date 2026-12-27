// Motion vectors of Chinese AVS video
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

// Ported to Go from libavcodec/cavsdec.c and libavcodec/cavs.c in FFmpeg 9.1.

package cavs

import (
	"github.com/avsuite-go/ffmpeg/avcodec/blocks"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// kind is the type of a macroblock.
type kind int

const (
	kindIntra kind = iota
	// These types are for P-pictures.
	kindSkipped
	kindWhole
	kindRows
	kindColumns
	kindQuarters
	// These types are for B-pictures.
	kindBothSkipped
	kindDirect
	kindForward
	kindBackward
	kindSymmetric
	kindBothParts         // This is the first one of 18 types with two parts. Refer to twoParts.
	kindBothQuarters = 29 // Each quarter has its own direction.
)

// direction tells which references predict a part of a macroblock in a B-picture.
type direction uint8

const (
	direct    direction = iota // The vectors come from the last reference.
	forward                    // From the picture before.
	backwards                  // From the picture after.
	symmetric                  // From the two pictures. The second vector is the opposite of the first one.
)

// twoParts gives the directions of the two parts of a macroblock. Each entry is for two types: the first one has two rows, and the
// second one has two columns.
var twoParts = [9][2]direction{
	{forward, forward}, {backwards, backwards}, {forward, backwards}, {backwards, forward}, {forward, symmetric},
	{backwards, symmetric}, {symmetric, forward}, {symmetric, backwards}, {symmetric, symmetric},
}

// divisions tells how a macroblock is divided.
type divisions struct{ hasRows, hasColumns bool }

// divisions returns the division of the macroblock.
func (k kind) divisions() divisions {
	switch {
	case k == kindRows:
		return divisions{true, false}
	case k == kindColumns:
		return divisions{false, true}
	case k == kindQuarters || k == kindBothSkipped || k == kindDirect || k == kindBothQuarters:
		return divisions{true, true}
	case k >= kindBothParts:
		return divisions{k&1 != 0, k&1 == 0}
	}
	return divisions{}
}

// vector is a motion vector. The unit is a quarter of a pixel.
type vector struct {
	x, y      int16
	distance  int16 // The distance to the reference in the display order.
	reference int16 // The number of the reference, or one of the constants below.
}

// These values replace the number of the reference.
const (
	unavailable = -1 // The block is outside of the slice, or it is not decoded yet.
	isIntra     = -2
	noDirection = -3 // The block does not use the pictures of this direction.
)

// noVector is the vector of a block that is not available.
var noVector = vector{distance: 1, reference: unavailable}

// The decoder keeps the vectors of a macroblock and of its neighbors in a list with four columns. There are three rows for the
// forward direction, and after them three rows for the backward direction. The first row is above the macroblock, and the first
// column is to the left.
const (
	columns  = 4
	above    = 1 // The first block above the macroblock.
	left     = 4 // The first block to the left.
	first    = 5 // The first block of the macroblock.
	right    = first + 1
	below    = first + columns
	last     = below + 1
	backward = 3 * columns
)

// quarters gives the position of the four blocks of a macroblock.
var quarters = [4]int{first, right, below, last}

// motionState has the motion vectors.
type motionState struct {
	vectors      [2 * backward]vector
	aboveVectors [2][]vector // The vectors of the row above for each direction. There are two for each macroblock.

	// The vectors and the types of the macroblocks in the last reference.
	lastVectors [][4]vector
	lastKinds   []kind

	// These factors change a vector to a different distance.
	scales       [2]int64  // The unit is 1/512.
	directScales [2]uint32 // The unit is 1/16384.
	opposite     int       // The factor from a forward vector to a backward vector. The unit is 1/512.
}

// setSize makes the lists.
//
// Parameters:
//   - width, height: the size of the picture in macroblocks.
func (m *motionState) setSize(width, height int) {
	m.aboveVectors = [2][]vector{make([]vector, 2*width+1), make([]vector, 2*width+1)}
	m.lastVectors, m.lastKinds = make([][4]vector, width*height), make([]kind, width*height)
}

// setDistances calculates the distances to the references and the factors for the vectors.
//
// Parameters:
//   - kind: the type of the picture.
func (d *decoder) setDistances(kind avutil.PictureType) error {
	const mask = 511
	next, previous := d.references[0].order, d.references[1].order
	isBoth := kind == avutil.PictureB
	d.distances = [2]int{(d.current.order - next) & mask, (d.current.order - previous) & mask}
	if isBoth {
		d.distances[0] = (next - d.current.order) & mask
	}
	for i, distance := range d.distances {
		if d.scales[i] = 0; distance != 0 {
			d.scales[i] = int64(512 / distance)
		}
		if !isBoth {
			if d.directScales[i] = 0; distance != 0 {
				d.directScales[i] = uint32(16384 / distance)
			}
		}
	}
	if isBoth {
		if d.opposite = d.distances[0] * int(d.scales[1]); d.opposite > 1<<15 {
			return picture.Invalid("distance of the references")
		}
	}
	return nil
}

// startMotion prepares the vectors for a new picture.
func (d *decoder) startMotion() {
	d.clearLeftVectors()
	d.setBothDirections(noDirection)
}

// clearLeftVectors sets the vectors of the blocks to the left to unavailable.
func (m *motionState) clearLeftVectors() {
	for i := 0; i < len(m.vectors); i += columns {
		m.vectors[i] = noVector
	}
}

// setBothDirections removes the vectors of the macroblock.
//
// Parameters:
//   - reason: isIntra or noDirection.
func (m *motionState) setBothDirections(reason int16) {
	v := vector{distance: 1, reference: reason}
	for _, at := range quarters {
		m.vectors[at], m.vectors[at+backward] = v, v
	}
}

// keepVectors keeps the vectors of the macroblock for the macroblocks to the right and below.
//
// Parameters:
//   - x: the column of the macroblock.
func (m *motionState) keepVectors(x int) {
	for i := 0; i < len(m.vectors); i += columns {
		m.vectors[i] = m.vectors[i+2]
	}
	for i := range m.aboveVectors {
		copy(m.aboveVectors[i][2*x:][:2], m.vectors[below+i*backward:])
	}
}

// startMacroblock gets the vectors and the prediction modes of the blocks above the macroblock.
func (d *decoder) startMacroblock() {
	d.aboveModes = [2]int8(d.modes[2*d.x:])
	switch {
	case d.neighbors&hasAbove == 0:
		d.aboveModes = [2]int8{unavailable, unavailable}
		d.neighbors &^= hasAboveRight | hasAboveLeft
	case d.x > 0:
		d.neighbors |= hasAboveLeft
	}
	if d.x == d.mbWidth-1 {
		d.neighbors &^= hasAboveRight
	}
	for i := range d.aboveVectors {
		row := d.vectors[i*backward:]
		copy(row[above:][:3], d.aboveVectors[i][2*d.x:])
		if d.neighbors&hasAbove == 0 {
			row[above], row[above+1] = noVector, noVector
		}
		if d.neighbors&hasAboveRight == 0 {
			row[above+2] = noVector
		}
		if d.neighbors&hasAboveLeft == 0 {
			row[0] = noVector
		}
	}
}

// preference is a neighbor that a vector comes from if it has the same reference.
type preference int

const (
	preferNone preference = iota
	preferLeft
	preferAbove
	preferAboveRight
	preferStill // The macroblock has no vector in the stream. It does not move if a neighbor does not move.
	preferCopy  // The macroblock has no vector in the stream.
)

// area is a part of a macroblock: the number of columns and rows in units of 8 pixels.
type area struct{ width, height int }

// These are the sizes of the parts.
var (
	areaWhole   = area{2, 2}
	areaRow     = area{2, 1}
	areaColumn  = area{1, 2}
	areaQuarter = area{1, 1}
)

// spread copies the vector of the first block to the other blocks of a part.
//
// Parameters:
//   - at: the position of the first block.
//   - size: the size of the part.
func (m *motionState) spread(at int, size area) {
	for y := range size.height {
		for x := range size.width {
			m.vectors[at+x+y*columns] = m.vectors[at]
		}
	}
}

// readVector predicts a vector from its neighbors, and adds the difference in the stream.
//
// Parameters:
//   - at: the position of the first block of the part.
//   - corner: the position of the third neighbor.
//   - p: the neighbor to prefer.
//   - size: the size of the part.
//   - reference: the number of the reference.
func (d *decoder) readVector(at, corner int, p preference, size area, reference int) {
	v := &d.vectors[at]
	a, b, c := &d.vectors[at-1], &d.vectors[at-columns], &d.vectors[corner]
	v.reference, v.distance = int16(reference), int16(d.distances[reference])
	if c.reference == unavailable || at == last || at == last+backward {
		c = &d.vectors[at-columns-1]
	}
	isStill := func(v *vector) bool { return v.reference == unavailable || v.x|v.y|v.reference == 0 }
	hasA, hasB, hasC := a.reference >= 0, b.reference >= 0, c.reference >= 0
	var source *vector
	switch {
	case p == preferStill && (isStill(a) || isStill(b)):
		source = &noVector
	case hasA && !hasB && !hasC:
		source = a
	case hasB && !hasA && !hasC:
		source = b
	case hasC && !hasA && !hasB:
		source = c
	case p == preferLeft && a.reference == v.reference:
		source = a
	case p == preferAbove && b.reference == v.reference:
		source = b
	case p == preferAboveRight && c.reference == v.reference:
		source = c
	}
	if source != nil {
		v.x, v.y = source.x, source.y
	} else {
		d.setMedian(v, a, b, c)
	}
	if p < preferStill {
		x := readSigned(&d.r) + int32(v.x)
		y := readSigned(&d.r) + int32(v.y)
		if x == int32(int16(x)) && y == int32(int16(y)) {
			v.x, v.y = int16(x), int16(y)
		}
	}
	d.spread(at, size)
}

// setMedian sets a vector to one of three neighbors. It is the one that is not a part of the pair with the median distance.
//
// Parameters:
//   - v: the vector.
//   - a, b, c: the neighbors.
func (m *motionState) setMedian(v, a, b, c *vector) {
	// The vectors change to the distance of the reference.
	scale := func(from *vector) (x, y int) {
		factor := int64(v.distance) * m.scales[max(from.reference, 0)]
		change := func(v int16) int { return int((int64(v)*factor + 256 + int64(v>>15)) >> 9) }
		return change(from.x), change(from.y)
	}
	ax, ay := scale(a)
	bx, by := scale(b)
	cx, cy := scale(c)
	distance := func(x, y int) int { return max(x, -x) + max(y, -y) }
	ab, bc, ca := distance(ax-bx, ay-by), distance(bx-cx, by-cy), distance(cx-ax, cy-ay)
	switch blocks.Median(ab, bc, ca) {
	case ab:
		v.x, v.y = int16(cx), int16(cy)
	case bc:
		v.x, v.y = int16(ax), int16(ay)
	default:
		v.x, v.y = int16(bx), int16(by)
	}
}

// setDirect calculates the vectors of a quarter from the vector at the same position in the last reference.
//
// Parameters:
//   - i: the number of the quarter.
func (d *decoder) setDirect(i int) {
	from := &d.lastVectors[d.index][i]
	scale := d.directScales[from.reference]
	// The calculation uses the size of the number, and has the same rounding for the two signs. It can overflow, as in FFmpeg.
	change := func(v int16, distance int) int16 {
		size := uint32(max(int32(v), -int32(v)))
		size = (scale + scale*size*uint32(distance) - 1) >> 14
		if v < 0 {
			return int16(-size)
		}
		return int16(size)
	}
	at := quarters[i]
	next, previous := d.distances[0], d.distances[1]
	d.vectors[at] = vector{change(from.x, previous), change(from.y, previous), int16(previous), 1}
	d.vectors[at+backward] = vector{-change(from.x, next), -change(from.y, next), int16(next), 0}
}

// setOpposite calculates a backward vector from the forward vector.
//
// Parameters:
//   - at: the position of the first block of the part.
//   - size: the size of the part.
func (d *decoder) setOpposite(at int, size area) {
	change := func(v int16) int16 { return int16(-((int(v)*d.opposite + 256) >> 9)) }
	from := &d.vectors[at]
	d.vectors[at+backward] = vector{change(from.x), change(from.y), int16(d.distances[0]), 0}
	d.spread(at+backward, size)
}

// readReferences reads the numbers of the references for the parts of a macroblock.
//
// Parameters:
//   - count: the number of parts.
func (d *decoder) readReferences(count int) (references [4]int) {
	if !d.isLastReference {
		for i := range count {
			references[i] = int(d.r.Bit())
		}
	}
	return references
}

// decodeInter decodes a macroblock of a P-picture that has motion.
//
// Parameters:
//   - k: its type.
func (d *decoder) decodeInter(k kind) error {
	d.startMacroblock()
	switch k {
	case kindSkipped:
		d.readVector(first, first-2, preferStill, areaWhole, 0)
	case kindWhole:
		d.readVector(first, first-2, preferNone, areaWhole, d.readReferences(1)[0])
	case kindRows:
		references := d.readReferences(2)
		d.readVector(first, first-2, preferAbove, areaRow, references[0])
		d.readVector(below, left, preferLeft, areaRow, references[1])
	case kindColumns:
		references := d.readReferences(2)
		d.readVector(first, first-3, preferLeft, areaColumn, references[0])
		d.readVector(right, right-3, preferAboveRight, areaColumn, references[1])
	case kindQuarters:
		references := d.readReferences(4)
		for i, at := range quarters {
			d.readVector(at, at-3, preferNone, areaQuarter, references[i])
		}
	}
	d.predict(k)
	d.setDefaultModes()
	stored := &d.lastVectors[d.index]
	for i, at := range quarters {
		stored[i] = d.vectors[at]
	}
	if k != kindSkipped {
		if err := d.addInterResidual(); err != nil {
			return err
		}
	}
	d.filter(k)
	d.lastKinds[d.index] = k
	return nil
}

// decodeBoth decodes a macroblock of a B-picture that has motion.
//
// Parameters:
//   - k: its type.
func (d *decoder) decodeBoth(k kind) error {
	d.startMacroblock()
	d.setBothDirections(noDirection)
	switch k {
	case kindBothSkipped, kindDirect:
		if d.lastKinds[d.index] == kindIntra {
			d.readVector(first, first-2, preferCopy, areaWhole, 1)
			d.readVector(first+backward, first-2+backward, preferCopy, areaWhole, 0)
			break
		}
		for i := range quarters {
			d.setDirect(i)
		}
	case kindForward:
		d.readVector(first, first-2, preferNone, areaWhole, 1)
	case kindSymmetric:
		d.readVector(first, first-2, preferNone, areaWhole, 1)
		d.setOpposite(first, areaWhole)
	case kindBackward:
		d.readVector(first+backward, first-2+backward, preferNone, areaWhole, 0)
	case kindBothQuarters:
		d.readQuarters()
	default:
		d.readParts(k)
	}
	d.predict(k)
	d.setDefaultModes()
	if k != kindBothSkipped {
		if err := d.addInterResidual(); err != nil {
			return err
		}
	}
	d.filter(k)
	return nil
}

// readParts reads the vectors of a macroblock in a B-picture that has two parts.
//
// Parameters:
//   - k: the type of the macroblock.
func (d *decoder) readParts(k kind) {
	type part struct {
		at, corner int
		p          preference
	}
	size, parts := areaColumn, [2]part{{first, first - 3, preferLeft}, {right, right - 3, preferAboveRight}}
	if k.divisions().hasRows {
		size, parts = areaRow, [2]part{{first, first - 2, preferAbove}, {below, left, preferLeft}}
	}
	directions := &twoParts[(k-kindBothParts)/2]
	// All forward vectors are first in the stream.
	for i, part := range parts {
		if directions[i] != backwards {
			d.readVector(part.at, part.corner, part.p, size, 1)
		}
		if directions[i] == symmetric {
			d.setOpposite(part.at, size)
		}
	}
	for i, part := range parts {
		if directions[i] == backwards {
			d.readVector(part.at+backward, part.corner+backward, part.p, size, 0)
		}
	}
}

// readQuarters reads the vectors of a macroblock in a B-picture that has four parts.
func (d *decoder) readQuarters() {
	var directions [4]direction
	for i := range directions {
		directions[i] = direction(d.r.Bits(2))
	}
	copied := 0 // The position of a direct quarter, if the macroblock in the last reference has no vectors.
	for i, at := range quarters {
		switch directions[i] {
		case direct:
			switch {
			case d.lastKinds[d.index] != kindIntra:
				d.setDirect(i)
			case copied != 0:
				d.vectors[at], d.vectors[at+backward] = d.vectors[copied], d.vectors[copied+backward]
			default:
				// The prediction is for the full macroblock. Thus it uses the neighbors of the first quarter.
				keep, keepBackward := d.vectors[first], d.vectors[first+backward]
				d.readVector(first, first-2, preferCopy, areaQuarter, 1)
				d.readVector(first+backward, first-2+backward, preferCopy, areaQuarter, 0)
				if copied = at; i > 0 {
					d.vectors[at], d.vectors[at+backward] = d.vectors[first], d.vectors[first+backward]
					d.vectors[first], d.vectors[first+backward] = keep, keepBackward
				}
			}
		case forward, symmetric:
			d.readVector(at, at-3, preferNone, areaQuarter, 1)
			if directions[i] == symmetric {
				d.setOpposite(at, areaQuarter)
			}
		}
	}
	for i, at := range quarters {
		if directions[i] == backwards {
			d.readVector(at+backward, at+backward-3, preferNone, areaQuarter, 0)
		}
	}
}
