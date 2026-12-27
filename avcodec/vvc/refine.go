// Refinement of the inter prediction of VVC
// Copyright (C) 2022 Nuo Mi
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

// Ported to Go from libavcodec/vvc/inter.c and libavcodec/vvc/inter_template.c in FFmpeg 9.1.

package vvc

// searchRange is the largest distance in samples from the vectors of the stream for the refinement in the decoder.
const searchRange = 2

// refine changes the two opposite vectors of a part of a block to the position with the smallest difference between the two
// predictions.
//
// Parameters:
//   - t: the tree with the block.
//   - m: the motion.
//   - r: the part of the block.
//
// The result is false if the difference is so small that the optical flow is not necessary.
func (p *samplePainter[P]) refine(t *tree, m *motion, r *rectangle) bool {
	const count = 2*searchRange + 1
	blocks := &p.interpolator.blocks
	for i, v := range m.vectors {
		at := rectangle{r.x + int(v.x>>4) - searchRange, r.y + int(v.y>>4) - searchRange, r.width + 2*searchRange, r.height + 2*searchRange}
		// The filter needs only one more sample after the block.
		src := p.fetchLinear(t, t.reference(i, m).picture, at)
		p.kernels.interpolateLinear(blocks[i][:], src, at.width, at.height, v.x&15, v.y&15, t.depth, p.interpolator.rows[:])
	}
	difference := func(x, y int) int32 {
		first := blocks[0][y*partStride+x:]
		second := blocks[1][(2*searchRange-y)*partStride+2*searchRange-x:]
		return compareKernels.Best(first, second, r.width, r.height)
	}
	least := difference(searchRange, searchRange)
	least -= least >> 2
	size := int32(r.width * r.height)
	if least < size {
		return false
	}
	var all [count][count]int32
	all[searchRange][searchRange] = least
	bestX, bestY := searchRange, searchRange
	for y := range all {
		for x := range all[y] {
			if x == searchRange && y == searchRange {
				continue
			}
			v := difference(x, y)
			if all[y][x] = v; v < least {
				least, bestX, bestY = v, x, y
			}
		}
	}
	change := vector{int32(bestX-searchRange) * 16, int32(bestY-searchRange) * 16}
	if bestX > 0 && bestX < count-1 && bestY > 0 && bestY < count-1 {
		center := all[bestY][bestX]
		change.x += lowestPoint(all[bestY][bestX-1], center, all[bestY][bestX+1])
		change.y += lowestPoint(all[bestY-1][bestX], center, all[bestY+1][bestX])
	}
	m.vectors[0] = m.vectors[0].add(change).limited()
	m.vectors[1] = m.vectors[1].sub(change).limited()
	return least >= 2*size
}

// fetchLinear returns the samples of a luma block for the linear interpolation, from the first sample of the block.
//
// Parameters:
//   - t: the tree with the current block.
//   - r: the reference.
//   - at: the block.
func (p *samplePainter[P]) fetchLinear(t *tree, r *picture, at rectangle) area[P] {
	from := p.fetch(t, r, planeY, at, at.x, at.y)
	return area[P]{from.at(marginBefore, marginBefore), from.stride}
}

// interpolateLinear calculates the samples of a block at a position between the samples of a picture. The result has 10 bits.
//
// Parameters:
//   - to: the output. The distance between two rows is partStride.
//   - src: the samples of the reference.
//   - width, height: the size of the block.
//   - fractionX, fractionY: the position in 1/16 samples.
//   - depth: the number of bits in a sample.
//   - rows: temporary memory.
func interpolateLinear[P sample](to []int16, src area[P], width, height int, fractionX, fractionY int32, depth int, rows []int16) {
	switch {
	case fractionX == 0 && fractionY == 0:
		for y := range height {
			out := to[y*partStride:][:width]
			for x, v := range src.at(0, y)[:width] {
				if depth > 10 {
					out[x] = int16((int32(v) + 1<<uint(depth-11)) >> uint(depth-10))
				} else {
					out[x] = int16(v) << uint(10-depth)
				}
			}
		}
	case fractionY == 0:
		for y := range height {
			mixLine(to[y*partStride:][:width], src.at(0, y), 1, fractionX, uint(depth-6))
		}
	case fractionX == 0:
		for y := range height {
			mixLine(to[y*partStride:][:width], src.at(0, y), src.stride, fractionY, uint(depth-6))
		}
	default:
		for y := range height + 1 {
			mixLine(rows[y*partStride:][:width], src.at(0, y), 1, fractionX, uint(depth-6))
		}
		for y := range height {
			mixLine(to[y*partStride:][:width], rows[y*partStride:], partStride, fractionY, 4)
		}
	}
}

// mixLine calculates the values between two rows or columns.
//
// Parameters:
//   - to: the output.
//   - from: the first row or column.
//   - step: the distance to the other one.
//   - fraction: the position in 1/16.
//   - shift: the number of low bits that are not necessary.
func mixLine[T sample | int16](to []int16, from []T, step int, fraction int32, shift uint) {
	other := from[step:]
	for x := range to {
		to[x] = int16((int32(from[x])*(16-fraction) + int32(other[x])*fraction + 1<<(shift-1)) >> shift)
	}
}

// compareRows returns the sum of the absolute differences of every second row of two blocks.
//
// Parameters:
//   - a, b: the blocks. The distance between two rows is partStride.
//   - width, height: the size.
func compareRows(a, b []int16, width, height int) (sum int32) {
	for y := 0; y < height; y += 2 {
		second := b[y*partStride:][:width]
		for x, v := range a[y*partStride:][:width] {
			d := int32(v) - int32(second[x])
			sum += max(d, -d)
		}
	}
	return sum
}

// lowestPoint returns the position of the lowest point of a parabola through three points, in 1/16 of their distance.
//
// Parameters:
//   - before, center, after: the values of the points.
func lowestPoint(before, center, after int32) int32 {
	divisor := (before + after - 2*center) << 3
	switch {
	case divisor == 0:
		return 0
	case before == center:
		return -8
	case after == center:
		return 8
	}
	value, isNegative := (before-after)<<4, before < after
	if isNegative {
		value = -value
	}
	result := int32(0)
	for range 3 {
		if result <<= 1; value >= divisor {
			value -= divisor
			result++
		}
		divisor >>= 1
	}
	if isNegative {
		return -result
	}
	return result
}

// flowSize is the size of the parts of a block that have the same optical flow, and mostFlow is the largest size of a block.
const (
	flowSize = 4
	mostFlow = 16
)

// flowSums has the values for the optical flow of each sample. There is one more sample at each side.
type flowSums struct {
	alongX, alongY [2][mostFlow * mostFlow]int16 // The gradient of each prediction.
}

// addFlow calculates the samples from two predictions with the optical flow between them.
//
// Parameters:
//   - to: the output.
//   - width, height: the size of the block.
//   - depth: the number of bits in a sample.
func (p *samplePainter[P]) addFlow(to area[P], width, height, depth int) {
	blocks, f := &p.interpolator.blocks, &p.interpolator.flow
	for i := range blocks {
		findGradients(f.alongX[i][:], f.alongY[i][:], mostFlow, &blocks[i], width, height)
	}
	shift := uint(15 - depth)
	for y := 0; y < height; y += flowSize {
		for x := 0; x < width; x += flowSize {
			flowX, flowY := f.find(blocks, x, y, width, height)
			for i := y; i < y+flowSize; i++ {
				out := to.at(x, i)[:flowSize]
				for j := range out {
					at, g := partStart+i*partStride+x+j, i*mostFlow+x+j
					v := int32(blocks[0][at]) + int32(blocks[1][at]) + flowX*(int32(f.alongX[0][g])-int32(f.alongX[1][g])) +
						flowY*(int32(f.alongY[0][g])-int32(f.alongY[1][g]))
					out[j] = limit[P]((v+1<<(shift-1))>>shift, p.most)
				}
			}
		}
	}
}

// findGradients calculates the change of a prediction in the two directions.
//
// Parameters:
//   - alongX, alongY: the output.
//   - stride: the distance between two rows of the output.
//   - from: the prediction with one more sample at each side.
//   - width, height: the size of the block.
func findGradients(alongX, alongY []int16, stride int, from *predicted, width, height int) {
	for y := range height {
		row := from[(y+1)*partStride:][:width+2]
		above, below := from[y*partStride+1:][:width], from[(y+2)*partStride+1:][:width]
		outX, outY := alongX[y*stride:][:width], alongY[y*stride:][:width]
		for x := range outX {
			outX[x] = row[x+2]>>6 - row[x]>>6
			outY[x] = below[x]>>6 - above[x]>>6
		}
	}
}

// find calculates the optical flow of a part of a block.
//
// Parameters:
//   - blocks: the two predictions.
//   - x, y: the position of the part.
//   - width, height: the size of the block.
func (f *flowSums) find(blocks *[2]predicted, x, y, width, height int) (flowX, flowY int32) {
	var absoluteX, absoluteY, mixed, sumX, sumY int32
	for i := y - 1; i <= y+flowSize; i++ {
		// The samples outside of the block have the same values as the nearest ones.
		row := min(max(i, 0), height-1)
		for j := x - 1; j <= x+flowSize; j++ {
			column := min(max(j, 0), width-1)
			at, g := partStart+row*partStride+column, row*mostFlow+column
			difference := int32(blocks[0][at]>>4) - int32(blocks[1][at]>>4)
			alongX := (int32(f.alongX[0][g]) + int32(f.alongX[1][g])) >> 1
			alongY := (int32(f.alongY[0][g]) + int32(f.alongY[1][g])) >> 1
			switch {
			case alongX > 0:
				absoluteX += alongX
				sumX -= difference
			case alongX < 0:
				absoluteX -= alongX
				sumX += difference
			}
			switch {
			case alongY > 0:
				absoluteY += alongY
				mixed += alongX
				sumY -= difference
			case alongY < 0:
				absoluteY -= alongY
				mixed -= alongX
				sumY += difference
			}
		}
	}
	const most = 15
	if absoluteX > 0 {
		flowX = min(max(sumX<<2>>uint(logarithm(int(absoluteX))), -most), most)
	}
	if absoluteY > 0 {
		flowY = min(max((sumY<<2-flowX*mixed>>1)>>uint(logarithm(int(absoluteY))), -most), most)
	}
	return flowX, flowY
}

// addSlopes changes a prediction of 4x4 samples for the different vector of each sample.
//
// Parameters:
//   - to: the prediction with one more sample at each side.
//   - slopes: the difference between the vector of each sample and the vector of the block, for x and y.
//   - depth: the number of bits in a sample.
func addSlopes(to *predicted, slopes *[2][16]int8, depth int) {
	var alongX, alongY [16]int16
	findGradients(alongX[:], alongY[:], 4, to, 4, 4)
	most := int32(1) << max(13, uint(depth+1))
	for i := range alongX {
		change := int32(alongX[i])*int32(slopes[0][i]) + int32(alongY[i])*int32(slopes[1][i])
		to[partStart+i>>2*partStride+i&3] += int16(min(max(change, -most), most-1))
	}
}
