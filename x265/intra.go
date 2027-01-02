// The predictions from the same picture in the x265 encoder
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

// Ported to Go from common/intrapred.cpp in x265 4.2, commit e444744c.

package x265

// The samples at the edge of a block of n x n pixels are in one slice. Index 0 is the corner, the next 2n samples are above the block
// from left to right, and the last 2n samples are at the left of the block from top to bottom.

// maxEdge is the number of samples at the edge of the largest block that has a prediction.
const maxEdge = 4*maxCUSize + 1

// smoothEdge applies a small filter to the samples at the edge of a block.
//
// Parameters:
//   - dst: The output.
//   - src: The samples.
//   - size: The size of the block.
func smoothEdge[P sample](dst, src []P, size int) {
	n := 2 * size
	smooth := func(before, v, after P) P { return P((uint32(v)*2 + uint32(before) + uint32(after) + 2) >> 2) }
	dst[0] = smooth(src[1], src[0], src[n+1])
	for i := 1; i < n; i++ {
		dst[i] = smooth(src[i-1], src[i], src[i+1])
	}
	dst[n] = src[n]
	dst[n+1] = smooth(src[0], src[n+1], src[n+2])
	for i := n + 2; i < 2*n; i++ {
		dst[i] = smooth(src[i-1], src[i], src[i+1])
	}
	dst[2*n] = src[2*n]
}

// predictPlanar makes a prediction that changes smoothly between the edges.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - edge: The samples at the edge.
//   - size: The size of the block.
func predictPlanar[P sample](dst []P, stride int, edge []P, size int) {
	above, left := edge[1:][:size+1], edge[2*size+1:][:size+1]
	right, bottom := int(above[size]), int(left[size])
	shift := uint(log2(size) + 1)
	for y := range size {
		row := dst[y*stride:][:size]
		for x := range row {
			row[x] = P(((size-1-x)*int(left[y]) + (size-1-y)*int(above[x]) + (x+1)*right + (y+1)*bottom + size) >> shift)
		}
	}
}

// predictMean makes a prediction with the mean of the samples.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - edge: The samples at the edge.
//   - size: The size of the block.
//   - filter: True to make the change at the edges smaller.
func predictMean[P sample](dst []P, stride int, edge []P, size int, filter bool) {
	above, left := edge[1:][:size], edge[2*size+1:][:size]
	sum := size
	for i := range size {
		sum += int(above[i]) + int(left[i])
	}
	v := sum / (2 * size)
	fillBlock(dst, stride, size, size, P(v))
	if !filter {
		return
	}
	dst[0] = P((int(above[0]) + int(left[0]) + 2*v + 2) >> 2)
	for i := 1; i < size; i++ {
		dst[i] = P((int(above[i]) + 3*v + 2) >> 2)
		dst[i*stride] = P((int(left[i]) + 3*v + 2) >> 2)
	}
}

// intraAngles has the angle of the modes, from 8 modes before to 8 modes after the horizontal or the vertical mode.
// inverseAngles has the inverse of the negative angles.
var (
	intraAngles   = [17]int8{-32, -26, -21, -17, -13, -9, -5, -2, 0, 2, 5, 9, 13, 17, 21, 26, 32}
	inverseAngles = [8]int16{4096, 1638, 910, 630, 482, 390, 315, 256}
)

// intraMemory has the temporary samples of a prediction.
type intraMemory[P sample] struct {
	line   [maxTUSize + 2 + 2*maxTUSize]P // The samples above the block, and samples from the left side before them.
	turned [maxTUSize * maxTUSize]P       // A prediction with its rows and columns in exchange.
}

// predictAngle makes a prediction that continues the samples in one direction.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - edge: The samples at the edge, and one more sample with any value.
//   - size: The size of the block.
//   - mode: The mode, from 2 to 34.
//   - filter: True to make the change at the edge smaller. This is only for the horizontal and the vertical mode.
//   - limit: The largest value of a pixel.
//   - memory: The temporary samples.
func predictAngle[P sample](dst []P, stride int, edge []P, size, mode int, filter bool, limit int, memory *intraMemory[P]) {
	n := 2 * size
	first, other, offset, out, strideO := 1, n+1, mode-modeVertical, dst, stride
	horizontal := mode < 18
	if horizontal {
		// A horizontal mode is a vertical mode with an exchange of the rows and the columns.
		first, other, offset, out, strideO = other, first, modeHorizontal-mode, memory.turned[:], size
	}
	above, left := edge[first:][:n], edge[other:][:n]
	switch angle := int(intraAngles[8+offset]); {
	case angle == 0:
		copyBlock(out, strideO, above, 0, size, size)
		if filter {
			for y := range size {
				out[y*strideO] = P(clip3(0, limit, int(above[0])+(int(left[y])-int(edge[0]))>>1))
			}
		}
	case angle > 0:
		fastest[P]().slant(out, strideO, edge, first, size, angle)
	default:
		const start = maxTUSize // The position of the corner.
		line := &memory.line
		line[start] = edge[0]
		copy(line[start+1:], above[:size])
		sum := 128
		for i := range -((size * angle) >> 5) - 1 {
			sum += int(inverseAngles[-offset-1])
			line[start-1-i] = left[sum>>8-1]
		}
		fastest[P]().slant(out, strideO, line[:], start+1, size, angle)
	}
	if horizontal {
		fastest[P]().turn(dst, stride, out, strideO, size)
	}
}

// slant fills a block with samples in the direction of an angle.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - line, at: The samples above the block, and the position of the sample above the first column.
//   - size: The size of the block.
//   - angle: The distance to the right for each row, in 1/32 of a pixel.
func slant[P sample](dst []P, stride int, line []P, at, size, angle int) {
	for y := range size {
		sum := (y + 1) * angle
		fraction := sum & 31
		ref := line[at+sum>>5:][:size+1]
		row := dst[y*stride:][:size]
		if fraction == 0 {
			copy(row, ref)
			continue
		}
		for x := range row {
			row[x] = P(((32-fraction)*int(ref[x]) + fraction*int(ref[x+1]) + 16) >> 5)
		}
	}
}

// turnSquare copies a block and exchanges its rows and its columns.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - src, strideS: The block and the distance between its rows.
//   - size: The size of the block.
func turnSquare[P sample](dst []P, strideD int, src []P, strideS, size int) {
	for y := range size {
		row := dst[y*strideD:][:size]
		for x := range row {
			row[x] = src[x*strideS+y]
		}
	}
}

// predictIntra makes a prediction with one of the modes.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows.
//   - edge: The samples at the edge.
//   - size: The size of the block.
//   - mode: The mode.
//   - filter: True to make the change at the edges smaller.
//   - limit: The largest value of a pixel.
//   - memory: The temporary samples.
func predictIntra[P sample](dst []P, stride int, edge []P, size, mode int, filter bool, limit int, memory *intraMemory[P]) {
	switch mode {
	case modePlanar:
		fastest[P]().planar(dst, stride, edge, size)
	case modeDC:
		predictMean(dst, stride, edge, size, filter)
	default:
		predictAngle(dst, stride, edge, size, mode, filter, limit, memory)
	}
}
