// The adjacent coding units in the x265 encoder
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

// Ported to Go from common/cudata.cpp in x265 4.2, commit e444744c.

package x265

// These functions find the coding unit that has an adjacent unit of 4x4 pixels. All positions are in the coding tree
// unit. The result is nil if the encoder cannot use the adjacent unit. The position in the result is relative to the
// first unit of the coding unit in the result.

// sameColumn returns true if two units are in the same column.
//
// Parameters:
//   - a, b: The positions in the order of the rows.
func sameColumn(a, b int) bool { return (a^b)&(rasterSize-1) == 0 }

// sameRow returns true if two units are in the same row.
//
// Parameters:
//   - a, b: The positions in the order of the rows.
func sameRow(a, b int) bool { return a^b < rasterSize }

// column returns the column of a unit.
//
// Parameters:
//   - raster: The position in the order of the rows.
func column(raster int) int { return raster & (rasterSize - 1) }

// local returns the coding unit for a position in the same coding tree unit. This is the picture if the position is
// out of this coding unit.
//
// Parameters:
//   - raster: The position of the adjacent unit in the order of the rows.
//   - outside: True if the adjacent unit is out of this coding unit.
func (c *cuData) local(raster int, outside bool) (*cuData, int) {
	part := int(rasterToZscan[raster])
	if outside {
		return c.ctu, part
	}
	return c, part - c.part
}

// leftOf finds the unit at the left side.
//
// Parameters:
//   - part: The position of the current unit.
func (c *cuData) leftOf(part int) (*cuData, int) {
	raster := int(zscanToRaster[part])
	if column(raster) != 0 {
		return c.local(raster-1, sameColumn(raster, int(zscanToRaster[c.part])))
	}
	return c.left, int(rasterToZscan[raster+c.side-1])
}

// aboveOf finds the unit above.
//
// Parameters:
//   - part: The position of the current unit.
func (c *cuData) aboveOf(part int) (*cuData, int) {
	raster := int(zscanToRaster[part])
	if raster >= rasterSize {
		return c.local(raster-rasterSize, sameRow(raster, int(zscanToRaster[c.part])))
	}
	return c.above, int(rasterToZscan[raster+(c.side-1)<<log2RasterSize])
}

// aboveLeftOf finds the unit above and at the left side.
//
// Parameters:
//   - part: The position of the current unit.
func (c *cuData) aboveLeftOf(part int) (*cuData, int) {
	raster := int(zscanToRaster[part])
	first := int(zscanToRaster[c.part])
	switch {
	case column(raster) != 0 && raster >= rasterSize:
		return c.local(raster-rasterSize-1, sameColumn(raster, first) || sameRow(raster, first))
	case column(raster) != 0:
		return c.above, int(rasterToZscan[raster+(c.side-1)<<log2RasterSize-1])
	case raster >= rasterSize:
		return c.left, int(rasterToZscan[raster-rasterSize+c.side-1])
	}
	return c.aboveLeft, c.data.params.partitions - 1
}

// aboveRightOf finds a unit above and at the right side.
//
// Parameters:
//   - part: The position of the current unit.
//   - distance: The distance to the right, in units.
func (c *cuData) aboveRightOf(part, distance int) (*cuData, int) {
	if c.ctu.x+int(zscanToX[part])+distance<<log2UnitSize >= c.slice.sps.width {
		return nil, 0
	}
	raster := int(zscanToRaster[part])
	if column(raster) < c.side-distance {
		if raster < rasterSize {
			return c.above, int(rasterToZscan[raster+(c.side-1)<<log2RasterSize+distance])
		}
		next := raster - rasterSize + distance
		if part <= int(rasterToZscan[next]) {
			return nil, 0
		}
		last := int(zscanToRaster[c.part]) + 1<<(c.log2Size[0]-log2UnitSize) - 1
		return c.local(next, sameColumn(raster, last) || sameRow(raster, last))
	}
	if raster >= rasterSize {
		return nil, 0
	}
	return c.aboveRight, int(rasterToZscan[(c.side-1)<<log2RasterSize+distance-1])
}

// belowLeftOf finds a unit below and at the left side.
//
// Parameters:
//   - part: The position of the current unit.
//   - distance: The distance down, in units.
func (c *cuData) belowLeftOf(part, distance int) (*cuData, int) {
	if c.ctu.y+int(zscanToY[part])+distance<<log2UnitSize >= c.slice.sps.height {
		return nil, 0
	}
	raster := int(zscanToRaster[part])
	if raster>>log2RasterSize >= c.side-distance {
		return nil, 0
	}
	next := raster + distance<<log2RasterSize - 1
	if column(raster) == 0 {
		return c.left, int(rasterToZscan[next+c.side])
	}
	if part <= int(rasterToZscan[next]) {
		return nil, 0
	}
	last := int(zscanToRaster[c.part]) + (1<<(c.log2Size[0]-log2UnitSize)-1)<<log2RasterSize
	return c.local(next, sameColumn(raster, last) || sameRow(raster, last))
}

// quantGroupMask returns the mask that changes a position to the position of its group with the same quantizer.
func (c *cuData) quantGroupMask() int {
	return 0xFF << ((c.data.params.unitDepth - c.slice.pps.maxDeltaQPDepth) * 2)
}

// predictedQP returns the prediction of the quantizer from the units at the left side and above.
//
// Parameters:
//   - part: The position in this coding unit.
func (c *cuData) predictedQP(part int) int {
	raster := int(zscanToRaster[(c.part+part)&c.quantGroupMask()&0xFF])
	var left, above int
	if column(raster) != 0 {
		left = int(c.ctu.qp[rasterToZscan[raster-1]])
	} else {
		left = int(c.lastCodedQP(part))
	}
	if raster >= rasterSize {
		above = int(c.ctu.qp[rasterToZscan[raster-rasterSize]])
	} else {
		above = int(c.lastCodedQP(part))
	}
	return int(int8((left + above + 1) >> 1))
}

// lastCodedQP returns the quantizer of the last coding unit before a group.
//
// Parameters:
//   - part: The position in this coding unit.
func (c *cuData) lastCodedQP(part int) int8 {
	last := part&c.quantGroupMask() - 1
	for last >= 0 && c.predMode[last] == modeNone {
		last -= c.count >> (c.depth[last] << 1)
	}
	switch {
	case last >= 0:
		return c.qp[last]
	case c.part != 0:
		return c.ctu.lastCodedQP(c.part)
	case c.address > 0 && !(c.slice.pps.wavefront && c.address%c.slice.sps.cusInWidth == 0):
		return c.data.ctus[c.address-1].lastCodedQP(c.data.params.partitions)
	}
	return int8(c.slice.qp)
}

// chromaModeList returns the modes that the color planes can have.
//
// Parameters:
//   - part: The position of the prediction unit.
func (c *cuData) chromaModeList(part int) [chromaModes]int {
	list := [chromaModes]int{modePlanar, modeVertical, modeHorizontal, modeDC, modeFromLuma}
	luma := int(c.lumaMode[part])
	for i, mode := range list[:chromaModes-1] {
		if mode == luma {
			list[i] = 34 // The mode of the brightness is in the list already.
			break
		}
	}
	return list
}

// predictedModes returns the three modes that are the most probable, and the number of different adjacent modes.
//
// Parameters:
//   - part: The position of the prediction unit in this coding unit.
func (c *cuData) predictedModes(part int) (modes [3]int, count int) {
	part += c.part
	left, above := modeDC, modeDC
	if cu, at := c.leftOf(part); cu != nil && cu.isIntra(at) {
		left = int(cu.lumaMode[at])
	}
	if zscanToY[part] > 0 {
		if cu, at := c.aboveOf(part); cu != nil && cu.isIntra(at) {
			above = int(cu.lumaMode[at])
		}
	}
	switch {
	case left == above && left >= 2:
		return [3]int{left, (left-2+31)&31 + 2, (left-2+1)&31 + 2}, 1
	case left == above:
		return [3]int{modePlanar, modeDC, modeVertical}, 1
	case left != 0 && above != 0:
		return [3]int{left, above, modePlanar}, 2
	case left+above < 2:
		return [3]int{left, above, modeVertical}, 2
	}
	return [3]int{left, above, modeDC}, 2
}

// splitContext returns the context for the flag that divides a coding unit.
//
// Parameters:
//   - part: The position in this coding unit.
//   - depth: The depth of the coding unit.
func (c *cuData) splitContext(part, depth int) int {
	context := 0
	if cu, at := c.leftOf(c.part + part); cu != nil && int(cu.depth[at]) > depth {
		context++
	}
	if cu, at := c.aboveOf(c.part + part); cu != nil && int(cu.depth[at]) > depth {
		context++
	}
	return context
}

// skipContext returns the context for the flag for the mode "skip".
//
// Parameters:
//   - part: The position in this coding unit.
func (c *cuData) skipContext(part int) int {
	context := 0
	if cu, at := c.leftOf(c.part + part); cu != nil && cu.isSkipped(at) {
		context++
	}
	if cu, at := c.aboveOf(c.part + part); cu != nil && cu.isSkipped(at) {
		context++
	}
	return context
}

// transformRange returns the logarithms of the smallest and the largest transform of a coding unit.
//
// Parameters:
//   - part: The position in this coding unit.
//   - intra: True for a prediction from the same picture.
func (c *cuData) transformRange(part int, intra bool) (low, high int) {
	sps, split := c.slice.sps, c.shape[part] != size2Nx2N
	depth := sps.intraDepth
	if !intra {
		depth = sps.interDepth
		split = split && depth == 1
	}
	low, high = sps.log2MinTUSize, sps.log2MaxTUSize
	// The C program uses numbers without a sign here, so a value less than 0 becomes the largest size.
	limit := uint32(int(c.log2Size[part]) - (depth - 1 + toInt(split)))
	return int(clip3(uint32(low), uint32(high), limit)), high
}
