// The positions of the coding units in the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from common/cudata.h and common/cudata.cpp in x265 4.2, commit e444744c.

package x265

// These are the flags of a position.
const (
	geometryPresent        = 1 << 1 // The coding unit is not fully out of the picture.
	geometrySplitMandatory = 1 << 2 // The encoder must divide the coding unit, because a part is out of the picture.
	geometryLeaf           = 1 << 3 // The coding unit has the smallest size.
	geometrySplit          = 1 << 4 // The coding unit is divided.
)

// geometry is the position and the size of a coding unit in a coding tree unit.
type geometry struct {
	log2Size   int
	child      int // The distance to the first of the four parts in the list.
	part       int // The position in the order of the units of 4x4 pixels.
	partitions int
	flags      int
	depth      int
	index      int // The position in the list.
}

// geometryList has the positions of all coding units in a coding tree unit.
type geometryList [maxGeometries]geometry

// newGeometryList calculates all positions in a coding tree unit.
//
// Parameters:
//   - width, height: The part of the coding tree unit that is in the picture, in pixels.
//   - maxSize, minSize: The largest and the smallest size of a coding unit.
func newGeometryList(width, height, maxSize, minSize int) *geometryList {
	list := new(geometryList)
	log2Max, first := log2(maxSize), 0
	partitions := 1 << ((log2Max - log2UnitSize) << 1)
	for log2Size := log2Max; log2Size >= log2(minSize); log2Size-- {
		size, count := 1<<log2Size, 1<<(log2Max-log2Size)
		last := log2Size == log2(minSize)
		for y := range count {
			for x := range count {
				order := int(depthScan[y][x])
				index := first + order
				px, py := x*size, y*size
				g := &list[index]
				*g = geometry{
					log2Size:   log2Size,
					child:      first + count*count + order<<2 - index,
					part:       int(depthScan[py>>3][px>>3]) * 4,
					partitions: partitions >> ((log2Max - log2Size) * 2),
					depth:      log2Max - log2Size,
					index:      index,
				}
				if px < width && py < height {
					g.flags |= geometryPresent
					if !last && (px+size > width || py+size > height) {
						g.flags |= geometrySplitMandatory | geometrySplit
					}
				}
				if last {
					g.flags |= geometryLeaf
				}
			}
		}
		first += count * count
	}
	return list
}

// part returns one of the four parts of a coding unit.
//
// Parameters:
//   - g: The coding unit.
//   - i: The number of the part.
func (l *geometryList) part(g *geometry, i int) *geometry { return &l[g.index+g.child+i] }

// partCounts has the number of prediction units for each shape.
var partCounts = [8]int{1, 2, 2, 4, 2, 2, 2, 2}

// partSizes has the size and the offset of each prediction unit, in quarters of the coding unit.
// The high 4 bits are for x, and the low 4 bits are for y.
var partSizes = [8][4][2]int{
	{{0x44, 0x00}},
	{{0x42, 0x00}, {0x42, 0x02}},
	{{0x24, 0x00}, {0x24, 0x20}},
	{{0x22, 0x00}, {0x22, 0x20}, {0x22, 0x02}, {0x22, 0x22}},
	{{0x41, 0x00}, {0x43, 0x01}},
	{{0x43, 0x00}, {0x41, 0x03}},
	{{0x14, 0x00}, {0x34, 0x10}},
	{{0x34, 0x00}, {0x14, 0x30}},
}

// partOffsets has the position of each prediction unit, in parts of 1/16 of the coding unit.
var partOffsets = [8][4]int{
	{},
	{0x00, 0x08, 0x08, 0x08},
	{0x00, 0x04, 0x04, 0x04},
	{0x00, 0x04, 0x08, 0x0C},
	{0x00, 0x02, 0x02, 0x02},
	{0x00, 0x0A, 0x0A, 0x0A},
	{0x00, 0x01, 0x01, 0x01},
	{0x00, 0x05, 0x05, 0x05},
}
