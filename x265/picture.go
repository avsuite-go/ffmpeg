// The pictures in the x265 encoder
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

// Ported to Go from common/picyuv.cpp, common/reference.cpp and common/pixel.cpp in x265 4.2, commit e444744c.

package x265

import "encoding/binary"

// plane has the pixels of one plane of a picture and a margin on each side.
type plane[P sample] struct {
	pix              []P
	origin           int // The position of the first pixel of the picture in pix.
	stride           int
	width, height    int
	marginX, marginY int
}

// newPlane returns an empty plane.
//
// Parameters:
//   - width, height: The size of the picture.
//   - stride: The distance between two rows. If it is 0, the function selects the smallest distance.
//   - rows: The number of rows with memory, without the margins.
//   - marginX, marginY: The size of the margins.
func newPlane[P sample](width, height, stride, rows, marginX, marginY int) plane[P] {
	if stride == 0 {
		stride = width + 2*marginX
	}
	return plane[P]{
		pix: make([]P, stride*(rows+2*marginY)), origin: marginY*stride + marginX, stride: stride,
		width: width, height: height, marginX: marginX, marginY: marginY,
	}
}

// at returns the position of a pixel in the memory of the plane.
//
// Parameters:
//   - x, y: The position in the picture.
func (p *plane[P]) at(x, y int) int { return p.origin + y*p.stride + x }

// row returns the pixels of one row of the picture.
//
// Parameters:
//   - y: The number of the row.
func (p *plane[P]) row(y int) []P { return p.pix[p.origin+y*p.stride:][:p.width] }

// extendRows copies the first and the last pixel of each row to the margins.
//
// Parameters:
//   - first, last: The range of rows. The last row is not in the range.
func (p *plane[P]) extendRows(first, last int) {
	for y := first; y < last; y++ {
		at := p.at(0, y)
		fill(p.pix[at-p.marginX:at], p.pix[at])
		fill(p.pix[at+p.width:at+p.width+p.marginX], p.pix[at+p.width-1])
	}
}

// extendTop copies the first row to the margin above the picture.
func (p *plane[P]) extendTop() {
	row := p.pix[p.at(-p.marginX, 0):][:p.stride]
	for y := 1; y <= p.marginY; y++ {
		copy(p.pix[p.at(-p.marginX, -y):][:p.stride], row)
	}
}

// extendBottom copies the last row to the margin below the picture.
func (p *plane[P]) extendBottom() {
	row := p.pix[p.at(-p.marginX, p.height-1):][:p.stride]
	for y := p.height; y < p.height+p.marginY; y++ {
		copy(p.pix[p.at(-p.marginX, y):][:p.stride], row)
	}
}

// extend fills all margins.
func (p *plane[P]) extend() {
	p.extendRows(0, p.height)
	p.extendTop()
	p.extendBottom()
}

// picture has the planes for the brightness and the colors.
type picture[P sample] struct {
	planes         [3]plane[P]
	format         int
	shiftX, shiftY int // The logarithm of the size of a pixel in the color planes.
}

// newPicture returns an empty picture.
//
// Parameters:
//   - p: The settings.
func newPicture[P sample](p *Parameters) *picture[P] {
	pic := &picture[P]{format: p.ColorSpace, shiftX: chromaShiftX(p.ColorSpace), shiftY: chromaShiftY(p.ColorSpace)}
	columns, rows := roundUp(p.Width, p.MaxCUSize), roundUp(p.Height, p.MaxCUSize)
	marginX, marginY := p.MaxCUSize+32, p.MaxCUSize+16
	pic.planes[0] = newPlane[P](p.Width, p.Height, columns+2*marginX, rows, marginX, marginY)
	if pic.format != chroma400 {
		sx, sy := pic.shiftX, pic.shiftY
		for i := 1; i < 3; i++ {
			pic.planes[i] = newPlane[P](p.Width>>sx, p.Height>>sy, columns>>sx+2*marginX, rows>>sy, marginX, marginY>>sy)
		}
	}
	return pic
}

// roundUp returns the smallest multiple of a power of two that is not less than a number.
//
// Parameters:
//   - v: The number.
//   - unit: The power of two.
func roundUp(v, unit int) int { return (v + unit - 1) &^ (unit - 1) }

// planeCount returns the number of planes.
func (p *picture[P]) planeCount() int {
	if p.format == chroma400 {
		return 1
	}
	return 3
}

// at returns the position of a pixel in the memory of a plane.
//
// Parameters:
//   - plane: The number of the plane.
//   - x, y: The position in the plane of the brightness.
func (p *picture[P]) at(plane, x, y int) int {
	if plane != 0 {
		x, y = x>>p.shiftX, y>>p.shiftY
	}
	return p.planes[plane].at(x, y)
}

// brightness has the smallest, the largest and the mean value of the brightness in a picture.
type brightness struct {
	low, high int
	mean      float64
}

// load copies a picture from the caller. It also makes the size of the pixels correct.
//
// Parameters:
//   - planes, strides: The pixels from the caller, and the distances between the rows in bytes. A pixel with more than
//     8 bits has two bytes, and the low byte is first.
//   - depth: The number of bits of the pixels from the caller.
//   - p: The settings.
func (p *picture[P]) load(planes [3][]byte, strides [3]int, depth int, params *Parameters) (light brightness) {
	width, height := params.Width-params.conformance.right, params.Height-params.conformance.bottom
	padX, padY := roundUp(width, 16)-width, roundUp(height, 16)-height
	if padX == 0 {
		padX = params.conformance.right
	}
	if padY == 0 {
		padY = params.conformance.bottom
	}
	// The picture of half the size needs one more row and one more column.
	padX, padY = padX+1, padY+1
	low, high, limit := params.MinLuma, params.MaxLuma, 1<<params.BitDepth-1
	for i := range p.planeCount() {
		to, w, h, right, below := &p.planes[i], width, height, padX, padY
		if i != 0 {
			w, h, right, below = w>>p.shiftX, h>>p.shiftY, right>>p.shiftX, below>>p.shiftY
		}
		for y := range h {
			row := to.pix[to.at(0, y):][:w+right]
			copyDepth(row[:w], planes[i][y*strides[i]:], depth, params.BitDepth)
			if i == 0 && (low != 0 || high != limit) {
				for x, v := range row[:w] {
					row[x] = max(min(v, P(high)), P(low))
				}
			}
			fill(row[w:], row[w-1])
		}
		last := to.pix[to.at(0, h-1):][:w+right]
		for y := range below {
			copy(to.pix[to.at(0, h+y):], last)
		}
	}
	if params.MaxCLL != 0 || params.MaxFALL != 0 || low != 0 || high != limit {
		light = p.planes[0].measure(width, height)
	}
	return light
}

// copyDepth copies a row and changes the number of bits.
//
// Parameters:
//   - dst: The output.
//   - src: The bytes of the input. A pixel with more than 8 bits has two bytes, and the low byte is first.
//   - from, to: The number of bits in the input and in the output.
func copyDepth[P sample](dst []P, src []byte, from, to int) {
	if from == 8 {
		src = src[:len(dst)]
		if same, ok := any(dst).([]uint8); ok {
			copy(same, src)
			return
		}
		for i, v := range src {
			dst[i] = P(uint32(v) << (to - 8))
		}
		return
	}
	src = src[:2*len(dst)]
	limit := uint32(1)<<to - 1
	if from > to {
		for i := range dst {
			dst[i] = P(uint32(binary.LittleEndian.Uint16(src[2*i:])) >> (from - to) & limit)
		}
		return
	}
	for i := range dst {
		dst[i] = P(uint32(binary.LittleEndian.Uint16(src[2*i:])) << (to - from) & limit)
	}
}

// measure calculates the brightness of a part of the plane.
//
// Parameters:
//   - width, height: The size of the part.
func (p *plane[P]) measure(width, height int) brightness {
	light, sum := brightness{low: 1 << 16}, uint64(0)
	for y := range height {
		for _, v := range p.row(y)[:width] {
			light.low, light.high = min(light.low, int(v)), max(light.high, int(v))
			sum += uint64(v)
		}
	}
	light.mean = float64(sum) / float64(p.width*p.height)
	return light
}

// reference is a picture that the search of a vector examines. It is the decoded picture, or a copy with a weight.
type reference[P sample] struct {
	recon    *picture[P]
	planes   [3]*plane[P] // The planes of the decoded picture, or the planes of the copy.
	weighted bool
	copies   [3]plane[P]
	weights  [3]weighting
	done     []int // The number of rows of coding tree units with a weight, for each slice.
}

// start prepares the reference for a new picture.
//
// Parameters:
//   - recon: The decoded picture.
//   - weights: The weights of the planes, or nil.
//   - p: The settings.
func (r *reference[P]) start(recon *picture[P], weights *[3]weight, p *Parameters) {
	r.recon, r.weighted = recon, weights != nil
	r.done = append(r.done[:0], make([]int, p.Slices)...)
	for i := range r.planes {
		r.planes[i] = &recon.planes[i]
	}
	if weights == nil {
		return
	}
	for i := range r.searchPlanes(p) {
		w := weights[i]
		if !w.present {
			continue
		}
		if from := &recon.planes[i]; r.copies[i].pix == nil {
			r.copies[i] = *from
			r.copies[i].pix = make([]P, len(from.pix))
		}
		r.planes[i] = &r.copies[i]
		r.weights[i] = w.factors(p.BitDepth)
	}
}

// searchPlanes returns the number of planes that the search of a vector uses.
//
// Parameters:
//   - p: The settings.
func (r *reference[P]) searchPlanes(p *Parameters) int {
	if p.Subpel > 2 && r.recon.format != chroma400 {
		return 3
	}
	return 1
}

// applyWeight makes the pixels with a weight for the rows that are complete in the decoded picture.
//
// Parameters:
//   - finished: The number of complete rows of coding tree units.
//   - rows: The number of rows of coding tree units in the picture.
//   - rowsInSlice: The number of the row after the last row of the slice.
//   - slice: The number of the slice.
//   - p: The settings.
func (r *reference[P]) applyWeight(finished, rows, rowsInSlice, slice int, p *Parameters) {
	first := r.done[slice]
	finished = min(finished, rowsInSlice)
	if first >= finished {
		return
	}
	size := p.MaxCUSize
	height := (finished - first) * size
	if finished == rows-1 {
		// The last row can have a smaller height.
		if rest := p.Height & (size - 1); rest != 0 {
			height += rest
		} else {
			height += size
		}
	}
	for i := range r.searchPlanes(p) {
		to, from := r.planes[i], &r.recon.planes[i]
		if to == from {
			continue
		}
		y, h := first*size, height
		if i != 0 {
			y, h = y>>r.recon.shiftY, h>>r.recon.shiftY
		}
		at := from.at(0, y)
		fastest[P]().weigh(to.pix[at:], from.pix[at:], to.stride, to.width, h, r.weights[i], p.BitDepth)
		to.extendRows(y, y+h)
		if first == 0 {
			to.extendTop()
		}
		if finished == rows-1 {
			to.extendBottom()
		}
	}
	r.done[slice] = finished
}
