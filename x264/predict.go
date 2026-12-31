// The intra predictions of the x264 encoder
// Copyright (C) 2003-2025 x264 project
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

// Ported to Go from common/predict.c in x264 core 165, commit b35605ac.

package x264

import (
	"encoding/binary"
	"unsafe"
)

// predictFunc writes the prediction of a block from the samples around it.
//
// Parameters:
//   - p: the samples of the decoded macroblock. The first one is the sample above and to the left of the block. The distance
//     between two rows is outputStride.
type predictFunc[P sample] func(p []P)

// These are the positions of the block and of its neighbors in the parameter of a [predictFunc].
const (
	predictTop   = 1
	predictLeft  = outputStride
	predictBlock = outputStride + 1
)

// fill writes the same value to all samples of a block.
//
// Parameters:
//   - p: the samples. The first one is the first sample of the block.
//   - width, height: the size of the block.
//   - v: the value.
func fill[P sample](p []P, width, height int, v P) {
	if unsafe.Sizeof(v) == 1 && width >= 4 {
		fillBytes(bytesOf(p), width, height, uint8(v))
		return
	}
	for y := range height {
		row := p[y*outputStride:][:width]
		for x := range row {
			row[x] = v
		}
	}
}

// fillBytes is [fill] for samples of 8 bits. It writes 4 or 8 samples at the same time.
//
// Parameters:
//   - p, height, v: refer to fill.
//   - width: the number of columns, 4, 8 or 16.
func fillBytes(p []uint8, width, height int, v uint8) {
	all := uint64(v) * 0x0101010101010101
	for y := range height {
		row := p[y*outputStride:][:width]
		if width == 4 {
			binary.LittleEndian.PutUint32(row, uint32(all))
			continue
		}
		binary.LittleEndian.PutUint64(row, all)
		binary.LittleEndian.PutUint64(row[width-8:], all)
	}
}

// sumTop returns the sum of samples above a block.
//
// Parameters:
//   - p: refer to [predictFunc].
//   - from, count: the first sample and the number of samples.
func sumTop[P sample](p []P, from, count int) (sum int) {
	for _, v := range p[predictTop+from:][:count] {
		sum += int(v)
	}
	return sum
}

// sumLeft returns the sum of samples to the left of a block.
//
// Parameters:
//   - p: refer to [predictFunc].
//   - from, count: the first sample and the number of samples.
func sumLeft[P sample](p []P, from, count int) (sum int) {
	for y := range count {
		sum += int(p[predictLeft+(from+y)*outputStride])
	}
	return sum
}

// newVertical makes the prediction that copies the row above the block.
//
// Parameters:
//   - width, height: the size of the block.
func newVertical[P sample](width, height int) predictFunc[P] {
	return func(p []P) {
		top := p[predictTop:][:width]
		for y := range height {
			copyRow(p[predictBlock+y*outputStride:], top, width)
		}
	}
}

// newHorizontal makes the prediction that copies the column to the left of the block.
//
// Parameters:
//   - width, height: the size of the block.
func newHorizontal[P sample](width, height int) predictFunc[P] {
	return func(p []P) {
		for y := range height {
			fill(p[predictBlock+y*outputStride:], width, 1, p[predictLeft+y*outputStride])
		}
	}
}

// newMean makes the prediction with the mean value of the neighbors of a square block.
//
// Parameters:
//   - size: the number of columns and rows, 4 or 16.
//   - left, top: use the neighbors on this side. If both are false, the result is the middle value of a sample.
func newMean[P sample](size int, left, top bool) predictFunc[P] {
	return func(p []P) {
		sum, count := 0, 0
		if left {
			sum, count = sumLeft(p, 0, size), size
		}
		if top {
			sum, count = sum+sumTop(p, 0, size), count+size
		}
		mean := 1 << (depthOf[P]() - 1)
		if count > 0 {
			mean = (sum + count/2) / count
		}
		fill(p[predictBlock:], size, size, P(mean))
	}
}

// newPlane makes the prediction with a slope in the two directions.
//
// Parameters:
//   - width, height: the size of the block.
func newPlane[P sample](width, height int) predictFunc[P] {
	slope := func(size, sum int) int {
		if size == 16 {
			return (5*sum + 32) >> 6
		}
		return (17*sum + 16) >> 5
	}
	return func(p []P) {
		sumX, sumY := 0, 0
		for i := range width / 2 {
			sumX += (i + 1) * (int(p[predictTop+width/2+i]) - int(p[predictTop+width/2-2-i]))
		}
		for i := range height / 2 {
			sumY += (i + 1) * (int(p[predictLeft+(height/2+i)*outputStride]) - int(p[predictLeft+(height/2-2-i)*outputStride]))
		}
		stepX, stepY := slope(width, sumX), slope(height, sumY)
		start := 16*(int(p[predictLeft+(height-1)*outputStride])+int(p[width])) - (width/2-1)*stepX - (height/2-1)*stepY + 16
		if hasVectors && unsafe.Sizeof(p[0]) == 1 {
			planeVector(bytesOf(p[predictBlock:]), width, height, start, stepX, stepY)
			return
		}
		for y := range height {
			row, v := p[predictBlock+y*outputStride:][:width], start+y*stepY
			for x := range row {
				row[x] = clipSample[P](v >> 5)
				v += stepX
			}
		}
	}
}

// newChromaMean makes the prediction with a mean value for each 4x4 block of the chroma.
//
// Parameters:
//   - height: the number of rows, 8 or 16.
//   - left, top: use the neighbors on this side.
func newChromaMean[P sample](height int, left, top bool) predictFunc[P] {
	return func(p []P) {
		var tops [2]int
		if top {
			tops = [2]int{sumTop(p, 0, 4), sumTop(p, 4, 4)}
		}
		for y := 0; y < height; y += 4 {
			side := 0
			if left {
				side = sumLeft(p, y, 4)
			}
			for x := range 2 {
				var v int
				switch {
				case !left && !top:
					v = 1 << (depthOf[P]() - 1)
				case !left, top && x == 1 && y == 0:
					v = (tops[x] + 2) >> 2
				case !top, x == 0 && y > 0:
					v = (side + 2) >> 2
				default:
					v = (tops[x] + side + 4) >> 3
				}
				fill(p[predictBlock+y*outputStride+4*x:], 4, 4, P(v))
			}
		}
	}
}

// mean2 returns the mean of two samples.
//
// Parameters:
//   - a, b: the samples.
func mean2[P sample](a, b P) P { return P((uint32(a) + uint32(b) + 1) >> 1) }

// mean3 returns the weighted mean of three samples.
//
// Parameters:
//   - a, b, c: the samples. The second one has two times the weight.
func mean3[P sample](a, b, c P) P { return P((uint32(a) + 2*uint32(b) + uint32(c) + 2) >> 2) }

// lineCorner is the index of the corner in a [borderLine].
const lineCorner = 16

// borderLine has the neighbors of a block as one line. The line starts at the bottom of the left column, continues to the corner, and
// ends at the last sample of the row above the block. The first and the last sample continue to the ends of the array.
type borderLine[P sample] [48]P

// extend continues the first and the last sample to the ends of the array.
//
// Parameters:
//   - size: the number of columns and rows of the block.
func (l *borderLine[P]) extend(size int) {
	first, last := lineCorner-size, lineCorner+2*size
	for i := range first {
		l[i] = l[first]
	}
	for i := last + 1; i <= lineCorner+2*8+1; i++ {
		l[i] = l[last]
	}
}

// filter calculates the mean values at the indexes 1 to 32.
//
// Parameters:
//   - two: gets the mean of each sample and the subsequent one.
//   - three: gets the weighted mean of each sample and the two samples adjacent to it.
func (l *borderLine[P]) filter(two, three *borderLine[P]) {
	if hasVectors && unsafe.Sizeof(l[0]) == 1 {
		filterLineVector((*borderLine[uint8])(unsafe.Pointer(l)), (*borderLine[uint8])(unsafe.Pointer(two)), (*borderLine[uint8])(unsafe.Pointer(three)))
		return
	}
	before, v := l[0], l[1]
	for i := 1; i <= 32; i++ {
		after := l[i+1]
		two[i], three[i] = mean2(v, after), mean3(before, v, after)
		before, v = v, after
	}
}

// copyRow copies one row of a block.
//
// Parameters:
//   - dst, src: the rows.
//   - size: the number of samples, 4, 8 or 16.
func copyRow[P sample](dst, src []P, size int) {
	switch size {
	case 4:
		*(*[4]P)(dst) = [4]P(src)
	case 8:
		*(*[8]P)(dst) = [8]P(src)
	case 16:
		*(*[16]P)(dst) = [16]P(src)
	}
}

// predictDirection writes the prediction of a 4x4 or 8x8 block along a direction. Each row of the prediction is a part of a line with
// mean values.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is outputStride.
//   - line: the neighbors. The function continues its ends.
//   - size: the number of columns and rows.
//   - mode: the direction.
func predictDirection[P sample](dst []P, line *borderLine[P], size, mode int) {
	const corner = lineCorner
	var two, three borderLine[P]
	line.extend(size)
	line.filter(&two, &three)
	switch mode {
	case predictDDL:
		for y := range size {
			copyRow(dst[y*outputStride:], three[corner+2+y:], size)
		}
	case predictDDR:
		for y := range size {
			copyRow(dst[y*outputStride:], three[corner-y:], size)
		}
	case predictVL:
		for y := 0; y < size; y += 2 {
			copyRow(dst[y*outputStride:], two[corner+1+y/2:], size)
			copyRow(dst[(y+1)*outputStride:], three[corner+2+y/2:], size)
		}
	case predictVR:
		// The even and the odd rows each have their own line. Each row starts one sample before the previous row of its type.
		var steps [32]P
		stepLines(&steps, &two, &three, mode)
		even, odd := steps[:16], steps[16:]
		for y := 0; y < size; y += 2 {
			copyRow(dst[y*outputStride:], even[4-y/2:], size)
			copyRow(dst[(y+1)*outputStride:], odd[4-y/2:], size)
		}
	case predictHD:
		var steps [32]P
		stepLines(&steps, &two, &three, mode)
		for y := range size {
			copyRow(dst[y*outputStride:], steps[2*(7-y):], size)
		}
	case predictHU:
		var steps [32]P
		stepLines(&steps, &two, &three, mode)
		for y := range size {
			copyRow(dst[y*outputStride:], steps[2*y:], size)
		}
	}
}

// stepLines writes the lines for the directions that use the two types of mean values in turn. The result is correct for the two sizes
// of a block.
//
//   - predictVR: there are two lines with 16 samples, for the even and the odd rows. The row above the block starts at index 4. The
//     mean values of the left column are before it.
//   - predictHD: the line starts at the bottom of the left column. The row above the block starts at index 16.
//   - predictHU: the line starts at the top of the left column.
//
// Parameters:
//   - steps: gets the lines.
//   - two, three: refer to [borderLine.filter].
//   - mode: the direction.
func stepLines[P sample](steps *[32]P, two, three *borderLine[P], mode int) {
	const corner = lineCorner
	if hasVectors && unsafe.Sizeof(steps[0]) == 1 {
		stepLinesVector((*[32]uint8)(unsafe.Pointer(steps)), (*borderLine[uint8])(unsafe.Pointer(two)), (*borderLine[uint8])(unsafe.Pointer(three)), mode)
		return
	}
	switch mode {
	case predictVR:
		for i := range 4 {
			steps[3-i], steps[16+3-i] = three[corner-1-2*i], three[corner-2-2*i]
		}
		copy(steps[4:], two[corner:][:8])
		copy(steps[16+4:], three[corner:][:8])
	case predictHD:
		for i := range 8 {
			steps[2*i], steps[2*i+1] = two[corner-8+i], three[corner-7+i]
		}
		copy(steps[16:], three[corner+1:][:8])
	case predictHU:
		for i := range 12 {
			steps[2*i], steps[2*i+1] = two[corner-2-i], three[corner-2-i]
		}
	}
}

// newDirection4 makes the prediction of a 4x4 block along a direction.
//
// Parameters:
//   - mode: the direction.
func newDirection4[P sample](mode int) predictFunc[P] {
	return func(p []P) {
		var line borderLine[P]
		for y := range 4 {
			line[lineCorner-1-y] = p[predictLeft+y*outputStride]
		}
		*(*[9]P)(line[lineCorner:]) = [9]P(p)
		predictDirection(p[predictBlock:], &line, 4, mode)
	}
}

// edges8 has the filtered neighbors of an 8x8 block. The left column is at the indexes 14 to 7, the corner is at index 15, and
// the row above the block starts at index 16.
type edges8[P sample] [36]P

// filterEdges filters the neighbors of an 8x8 block.
//
// Parameters:
//   - p: refer to [predictFunc].
//   - edges: gets the filtered samples.
//   - neighbors: the neighbors that are available.
//   - filters: the neighbors that the function calculates.
func filterEdges[P sample](p []P, edges *edges8[P], neighbors, filters uint) {
	var line, two, three borderLine[P]
	*(*[17]P)(line[lineCorner:]) = [17]P(p)
	for y := range 8 {
		line[lineCorner-1-y] = p[predictLeft+y*outputStride]
	}
	if neighbors&hasTopRight == 0 {
		for x := range 8 {
			line[lineCorner+9+x] = line[lineCorner+8]
		}
	}
	line.extend(8)
	line.filter(&two, &three)
	if neighbors&hasTopLeft == 0 {
		left, top := line[lineCorner-1], line[lineCorner+1]
		three[lineCorner-1], three[lineCorner+1] = mean3(left, left, line[lineCorner-2]), mean3(top, top, line[lineCorner+2])
	}
	if filters&hasLeft != 0 {
		*(*[9]P)(edges[7:]) = [9]P(three[8:])
		edges[6] = edges[7]
	}
	if filters&hasTop != 0 {
		*(*[8]P)(edges[16:]) = [8]P(three[17:])
		if filters&hasTopRight != 0 {
			*(*[8]P)(edges[24:]) = [8]P(three[25:])
			edges[32] = edges[31]
		}
	}
}

// predict8x8 writes the prediction of an 8x8 block.
//
// Parameters:
//   - dst: gets the block. The distance between two rows is outputStride.
//   - edges: the filtered neighbors.
//   - mode: the mode.
func predict8x8[P sample](dst []P, edges *edges8[P], mode int) {
	sum := func(part []P) (sum int) {
		for _, v := range part {
			sum += int(v)
		}
		return sum
	}
	switch mode {
	case predictV:
		for y := range 8 {
			copyRow(dst[y*outputStride:], edges[16:24], 8)
		}
	case predictH:
		for y := range 8 {
			fill(dst[y*outputStride:], 8, 1, edges[14-y])
		}
	case predictDC:
		fill(dst, 8, 8, P((sum(edges[7:15])+sum(edges[16:24])+8)>>4))
	case predictDCLeft:
		fill(dst, 8, 8, P((sum(edges[7:15])+4)>>3))
	case predictDCTop:
		fill(dst, 8, 8, P((sum(edges[16:24])+4)>>3))
	case predictDC128:
		fill(dst, 8, 8, P(1<<(depthOf[P]()-1)))
	default:
		var line borderLine[P]
		*(*[25]P)(line[lineCorner-8:]) = [25]P(edges[7:])
		predictDirection(dst, &line, 8, mode)
	}
}

// newPredictions16 returns the predictions of a 16x16 block.
func newPredictions16[P sample]() [7]predictFunc[P] {
	return [7]predictFunc[P]{
		predict16V: newVertical[P](16, 16), predict16H: newHorizontal[P](16, 16),
		predict16DC: newMean[P](16, true, true), predict16Plane: newPlane[P](16, 16),
		predict16DCLeft: newMean[P](16, true, false), predict16DCTop: newMean[P](16, false, true),
		predict16DC128: newMean[P](16, false, false),
	}
}

// newPredictionsChroma returns the predictions of a chroma block with 8 columns.
//
// Parameters:
//   - height: the number of rows.
func newPredictionsChroma[P sample](height int) [7]predictFunc[P] {
	return [7]predictFunc[P]{
		predictChromaV: newVertical[P](8, height), predictChromaH: newHorizontal[P](8, height),
		predictChromaDC: newChromaMean[P](height, true, true), predictChromaPlane: newPlane[P](8, height),
		predictChromaDCLeft: newChromaMean[P](height, true, false), predictChromaDCTop: newChromaMean[P](height, false, true),
		predictChromaDC128: newChromaMean[P](height, false, false),
	}
}

// newPredictions4 returns the predictions of a 4x4 block.
func newPredictions4[P sample]() (list [12]predictFunc[P]) {
	list = [12]predictFunc[P]{
		predictV: newVertical[P](4, 4), predictH: newHorizontal[P](4, 4), predictDC: newMean[P](4, true, true),
		predictDCLeft: newMean[P](4, true, false), predictDCTop: newMean[P](4, false, true),
		predictDC128: newMean[P](4, false, false),
	}
	for mode := predictDDL; mode <= predictHU; mode++ {
		list[mode] = newDirection4[P](mode)
	}
	return list
}
