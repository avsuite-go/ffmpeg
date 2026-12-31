// The orders of the units and the coefficients in the x265 encoder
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

// Ported to Go from common/constants.cpp in x265 4.2, commit e444744c.

package x265

import (
	"math"
	"math/bits"
)

// The encoder keeps the data of the units of 4x4 pixels in the order of the coding tree. These tables change the number of a unit
// in this order to the number in the order of the rows, with 16 units in each row.
var (
	zscanToRaster [maxPartitions]uint8
	rasterToZscan [maxPartitions]uint8
	zscanToX      [maxPartitions]uint8 // The position in pixels.
	zscanToY      [maxPartitions]uint8
	depthScan     [8][8]uint8 // The number of a block of 8x8 pixels in the order of the coding tree. The indexes are the row and the column.
)

// scanOrders has the orders of the coefficients. The indexes are the order and the logarithm of the size minus 2.
// scanGroupOrders has the orders of the groups of 4x4 coefficients, for the same indexes.
var (
	scanOrders      [scanTypes][4][]uint16
	scanGroupOrders [scanTypes][4][]uint16
)

// lambdaTables has the cost of a bit in units of the SAD or the SATD, for each quantizer. The index is half of the bits above 8.
var lambdaTables [3][maxQPMax + 1]float64

func init() {
	for z := range maxPartitions {
		var x, y int
		for bit := range log2RasterSize {
			x |= z >> (2 * bit) & 1 << bit
			y |= z >> (2*bit + 1) & 1 << bit
		}
		zscanToRaster[z] = uint8(y<<log2RasterSize | x)
		rasterToZscan[y<<log2RasterSize|x] = uint8(z)
		zscanToX[z], zscanToY[z] = uint8(x<<log2UnitSize), uint8(y<<log2UnitSize)
	}
	for y := range 8 {
		for x := range 8 {
			depthScan[y][x] = rasterToZscan[y*2*rasterSize+x*2] >> 2
		}
	}
	makeScans()
	for i := range lambdaTables {
		for qp := range lambdaTables[i] {
			// The original tables have four digits after the point.
			lambda := math.Exp2(float64(qp)/6-2) * float64(int(1)<<(2*i))
			lambdaTables[i][qp] = math.Round(float64(lambda*1e4)) / 1e4
		}
	}
}

// makeScans makes the orders of the coefficients. In a block that is larger than one group, the groups have an order of their own.
func makeScans() {
	diagonal := func(size int) []uint16 {
		var scan []uint16
		for sum := range 2*size - 1 {
			for y := min(sum, size-1); y >= 0 && sum-y < size; y-- {
				scan = append(scan, uint16(y*size+sum-y))
			}
		}
		return scan
	}
	rows := func(size int) []uint16 {
		scan := make([]uint16, size*size)
		for i := range scan {
			scan[i] = uint16(i)
		}
		return scan
	}
	columns := func(size int) []uint16 {
		scan := make([]uint16, size*size)
		for i := range scan {
			scan[i] = uint16(i%size*size + i/size)
		}
		return scan
	}
	single := []uint16{0}
	// join puts the order in a group into each group of a block.
	join := func(groups, group []uint16, size int) []uint16 {
		var scan []uint16
		for _, g := range groups {
			x, y := int(g)%(size/4), int(g)/(size/4)
			for _, c := range group {
				scan = append(scan, uint16((y*4+int(c)/4)*size+x*4+int(c)%4))
			}
		}
		return scan
	}
	within := [scanTypes][]uint16{diagonal(4), rows(4), columns(4)}
	// Only blocks with 4 or 8 pixels on each side have an order that is not diagonal.
	order8 := [scanTypes][]uint16{diagonal(2), rows(2), columns(2)}
	for t := range scanTypes {
		scanOrders[t] = [4][]uint16{within[t], join(order8[t], within[t], 8),
			join(diagonal(4), within[scanDiagonal], 16), join(diagonal(8), within[scanDiagonal], 32)}
		scanGroupOrders[t] = [4][]uint16{single, order8[t], diagonal(4), diagonal(8)}
	}
}

// bitLength returns the position of the highest bit of a number that is not 0.
//
// Parameters:
//   - v: The number.
func bitLength(v uint32) int { return bits.Len32(v) - 1 }
