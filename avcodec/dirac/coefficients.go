// The coefficients of Dirac and VC-2
// Copyright (C) 2007 Marco Gerards <marco@gnu.org>
// Copyright (C) 2009 David Conrad
// Copyright (C) 2011 Jordi Ortiz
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

// Ported to Go from libavcodec/diracdec.c in FFmpeg 9.1.

package dirac

import (
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// maxLevels is the largest number of levels of the wavelet transform.
const maxLevels = 5

// These are the orientations of the bands in a level. The first one is only in the first level.
const (
	orientationLow        = iota
	orientationHorizontal // High frequencies from left to right.
	orientationVertical   // High frequencies from top to bottom.
	orientationHigh
	orientations
)

// coefficient is the type of a coefficient. Pictures with 8 bits use int16.
type coefficient interface{ int16 | int32 }

// coefficientBits returns the number of bits in a coefficient.
func coefficientBits[T coefficient]() uint {
	if ones := -1; int64(T(ones<<20)) != 0 {
		return 32
	}
	return 16
}

// band is a part of the coefficients that has one level and one orientation.
type band struct {
	level, orientation int
	start, stride      int // The position of the first coefficient, and the distance between two rows.
	width, height      int
	parent             *band // The band with the same orientation in the level before this one, or nil.
	quantizer          int
	r                  bitio.Reader // The data of the band. There can be other data after it.
	size               int          // The number of bytes in the data.
}

// layout tells where the coefficients of a plane are in the memory.
type layout struct {
	width, height int // The size with the padding. It is a multiple of the size of the largest block.
	stride        int
	failures      int // The number of bands that are not complete.
	levels        int
	bands         [maxLevels][orientations]band
}

// pad increases a size to a multiple of a power of two.
//
// Parameters:
//   - size: the size.
//   - shift: the logarithm of the power.
func pad(size, shift int) int { return (size + 1<<shift - 1) >> shift << shift }

// setSize calculates the positions of the bands.
//
// Parameters:
//   - width, height: the size of the plane.
//   - levels: the number of levels.
func (l *layout) setSize(width, height, levels int) {
	l.width, l.height, l.levels = pad(width, levels), pad(height, levels), levels
	l.stride = pad(l.width, 3)
	for level := range levels {
		shift := levels - level
		for orientation := range l.bands[level] {
			b := &l.bands[level][orientation]
			*b = band{level: level, orientation: orientation, width: l.width >> shift, height: l.height >> shift, stride: l.stride << shift}
			if orientation&1 != 0 {
				b.start += b.width
			}
			if orientation&2 != 0 {
				b.start += b.stride / 2
			}
			if level > 0 {
				b.parent = &l.bands[level-1][orientation]
			}
		}
	}
}

// each calls a function for all bands, in the order of the stream.
//
// Parameters:
//   - do: the function.
func (l *layout) each(do func(b *band)) {
	for level := range l.levels {
		for orientation := min(level, 1); orientation < orientations; orientation++ {
			do(&l.bands[level][orientation])
		}
	}
}

// coefficients has the coefficients of a plane. The bands and the pixels before the last step use the same memory.
type coefficients[T coefficient] struct {
	memory []T // It has zeros before the first coefficient. The arithmetic decoder can then examine the row above the first one.
	data   []T

	// This is memory for the transform.
	spare      [2][]int32 // The low and the high frequencies of a row.
	vertical   neighbors[T]
	horizontal neighbors[int32]
}

// store is the interface of [coefficients] that does not have the type of the coefficients.
type store interface {
	// clear sets the coefficients to zero.
	clear(l *layout)
	// readBand reads a band of the core syntax.
	readBand(d *decoder, b *band) error
	// readPart reads one part of a band in a slice of the low-delay syntax. If there is a second plane, the numbers alternate.
	readPart(r *bitio.Reader, area area, end, quantizer int, b *band, second store)
	// readSlice reads one plane of a slice of the high-quality syntax.
	readSlice(data []byte, size int, l *layout, x, y int, d *decoder, quantizers *[maxLevels][orientations]uint8, spare *sliceMemory)
	// predict adds the neighbors to the coefficients of the lowest frequencies.
	predict(b *band)
	// compose calculates the pixels.
	compose(w *wavelet, l *layout, rows int)
	// put writes the pixels of a plane without references.
	put(dst []byte, dstStride, width, height, stride, depth int)
}

// newStore allocates the memory for a plane.
//
// Parameters:
//   - width, height: the size of the plane.
func newStore[T coefficient](width, height int) store {
	const above = 1 << maxLevels
	width, height = pad(pad(width, maxLevels), 3), pad(height, maxLevels)
	c := &coefficients[T]{memory: make([]T, width*(above+height))}
	c.data = c.memory[above*width:]
	for i := range c.spare {
		c.spare[i] = make([]int32, width/2+2*maxReach)
	}
	return c
}

// clear implements [store].
func (c *coefficients[T]) clear(l *layout) { clear(c.data[:l.stride*l.height]) }

// dequantize multiplies the size of a coefficient.
//
// Parameters:
//   - size: the size without the sign.
//   - factor, offset: from the quantizer.
func dequantize(size uint32, factor, offset int32) uint32 {
	return (size*uint32(factor) + uint32(offset)) >> 2
}

// readNumber reads a coefficient without the arithmetic code.
//
// Parameters:
//   - r, end: refer to [readSigned].
//   - factor, offset: from the quantizer.
func readNumber[T coefficient](r *bitio.Reader, end int, factor, offset int32) T {
	switch v := readSigned(r, end); {
	case v > 0:
		return T(dequantize(uint32(v), factor, offset))
	case v < 0:
		return T(-dequantize(uint32(-v), factor, offset))
	}
	return 0
}

// area is a rectangle in a band.
type area struct{ left, right, top, bottom int }

// readBand implements [store].
func (c *coefficients[T]) readBand(d *decoder, b *band) error {
	if b.size == 0 {
		return nil
	}
	var a *arithmetic
	end := b.r.Position() + b.size*8
	if d.hasArithmetic {
		a = new(arithmetic)
		r := b.r
		a.start(&r, uint32(b.size))
	}
	columns, rows := d.codeBlocks[0][0], d.codeBlocks[0][1]
	if b.orientation != orientationLow {
		columns, rows = d.codeBlocks[b.level+1][0], d.codeBlocks[b.level+1][1]
	}
	isSingle := columns+rows == 2
	var part area
	for y := range rows {
		part.top, part.bottom = part.bottom, b.height*(y+1)/rows
		part.right = 0
		for x := range columns {
			part.left, part.right = part.right, b.width*(x+1)/columns
			if err := c.readBlock(d, b, a, end, part, isSingle); err != nil {
				return err
			}
		}
	}
	if b.orientation == orientationLow && d.references == 0 {
		c.predict(b)
	}
	return nil
}

// readBlock reads one block of a band of the core syntax.
//
// Parameters:
//   - d: the decoder.
//   - b: the band.
//   - a: the arithmetic decoder, or nil if the stream does not use it.
//   - end: the position of the end of the data.
//   - part: the block.
//   - isSingle: there is only one block in the band.
func (c *coefficients[T]) readBlock(d *decoder, b *band, a *arithmetic, end int, part area, isSingle bool) error {
	if !isSingle {
		isZero := false
		if a != nil {
			isZero = a.bit(contextZeroBlock) != 0
		} else {
			isZero = b.r.Flag()
		}
		if isZero {
			return nil
		}
	}
	if d.hasBlockQuantizers && !(d.isOldEncoder && isSingle) {
		var change int32
		if a != nil {
			change = a.signed(contextQuantizer, contextQuantizer+1)
		} else {
			change = readSigned(&b.r, end)
		}
		if b.quantizer += int(change); b.quantizer < 0 {
			b.quantizer -= int(change)
			return errQuantizer
		}
	}
	if b.quantizer >= len(scales) {
		b.quantizer = 0
		return errQuantizer
	}
	factor, offset := scales[b.quantizer], intraOffsets[b.quantizer]+2
	if d.references != 0 {
		offset = interOffsets[b.quantizer] + 2
	}
	for y := part.top; y < part.bottom; y++ {
		if a != nil {
			if err := a.err(); err != nil {
				return err
			}
			c.readArithmeticRow(a, b, y, part.left, part.right, factor, offset)
			continue
		}
		if b.r.Position() >= end {
			return picture.Invalid("size of a band")
		}
		row := c.data[b.start+y*b.stride:]
		for x := part.left; x < part.right; x++ {
			row[x] = readNumber[T](&b.r, end, factor, offset)
		}
	}
	return nil
}

// errQuantizer is the error for a quantizer that is not in the table.
var errQuantizer = picture.Invalid("quantizer")

// readArithmeticRow reads a part of a row of coefficients. The neighbors and the parent select the contexts.
//
// Parameters:
//   - a: the arithmetic decoder.
//   - b: the band.
//   - y: the row.
//   - left, right: the first column and the column after the last one.
//   - factor, offset: from the quantizer.
func (c *coefficients[T]) readArithmeticRow(a *arithmetic, b *band, y, left, right int, factor, offset int32) {
	at := len(c.memory) - len(c.data) + b.start + y*b.stride
	row, above := c.memory[at:][:b.width], c.memory[at-b.stride:][:b.width]
	var parents []T
	if b.parent != nil {
		parents = c.data[b.parent.start+y>>1*b.parent.stride:][:(b.width+1)/2]
	}
	var before, beforeAbove T // The neighbors to the left.
	if left > 0 {
		before, beforeAbove = row[left-1], above[left-1]
	}
	for x := left; x < right; x++ {
		context := contextFollowFirst
		if parents != nil && parents[x>>1] != 0 {
			context += 2
		}
		if before|above[x]|beforeAbove == 0 {
			context++
		}
		v := T(0)
		if size := a.unsigned(context, contextData); size != 0 {
			size = dequantize(size, factor, offset)
			context = contextSign
			var neighbor T
			switch b.orientation {
			case orientationHorizontal:
				neighbor = above[x]
			case orientationVertical:
				neighbor = before
			}
			if neighbor > 0 {
				context++
			} else if neighbor < 0 {
				context--
			}
			if v = T(size); a.bit(context) != 0 {
				v = T(-size)
			}
		}
		row[x], before, beforeAbove = v, v, above[x]
	}
}

// readPart implements [store].
func (c *coefficients[T]) readPart(r *bitio.Reader, area area, end, quantizer int, b *band, second store) {
	if quantizer >= len(scales) || r.Position() >= end {
		return
	}
	planes := [2]*coefficients[T]{c}
	count := 1
	if second != nil {
		planes[1], count = second.(*coefficients[T]), 2
	}
	factor, offset := scales[quantizer], intraOffsets[quantizer]+2
	last := r.Position() + r.Left()
	for y := area.top; y < area.bottom; y++ {
		for x := area.left; x < area.right; x++ {
			for _, p := range planes[:count] {
				p.data[b.start+y*b.stride+x] = readNumber[T](r, last, factor, offset)
				if r.Position() >= end {
					return // All coefficients that remain are zero.
				}
			}
		}
	}
}

// part returns the area of a slice in the band.
//
// Parameters:
//   - x, y: the position of the slice.
//   - columns, rows: the number of slices in the picture.
func (b *band) part(x, y, columns, rows int) area {
	return area{b.width * x / columns, b.width * (x + 1) / columns, b.height * y / rows, b.height * (y + 1) / rows}
}

// sliceMemory is the memory for the numbers in one slice of the high-quality syntax.
type sliceMemory struct {
	words []int16
	longs []int32
}

// numbers returns the memory for the numbers of one type.
//
// Parameters:
//   - s: the memory.
//   - size: the quantity of numbers.
func numbers[T coefficient](s *sliceMemory, size int) []T {
	var zero T
	switch any(zero).(type) {
	case int16:
		if len(s.words) < size {
			s.words = make([]int16, size)
		}
		return any(s.words[:size]).([]T)
	default:
		if len(s.longs) < size {
			s.longs = make([]int32, size)
		}
		return any(s.longs[:size]).([]T)
	}
}

// readSlice implements [store].
func (c *coefficients[T]) readSlice(data []byte, size int, l *layout, x, y int, d *decoder,
	quantizers *[maxLevels][orientations]uint8, spare *sliceMemory) {
	count := 0
	l.each(func(b *band) {
		p := b.part(x, y, d.columns, d.rows)
		count += (p.right - p.left) * (p.bottom - p.top)
	})
	values := numbers[T](spare, count+8)
	readGolombs(data, size, values)
	l.each(func(b *band) {
		p := b.part(x, y, d.columns, d.rows)
		quantizer := quantizers[b.level][b.orientation]
		factor, offset := scales[quantizer], intraOffsets[quantizer]+2
		width := p.right - p.left
		for y := p.top; y < p.bottom; y++ {
			dequantizeRow(c.data[b.start+y*b.stride+p.left:][:width], values, factor, offset)
			values = values[width:]
		}
	})
}

// dequantizeRow multiplies the coefficients of a row.
//
// Parameters:
//   - dst: gets the coefficients.
//   - src: the numbers from the stream.
//   - factor, offset: from the quantizer.
func dequantizeRow[T coefficient](dst, src []T, factor, offset int32) {
	src = src[:len(dst)]
	for i, v := range src {
		switch {
		case v > 0:
			dst[i] = T(dequantize(uint32(v), factor, offset))
		case v < 0:
			dst[i] = T(-dequantize(-uint32(v), factor, offset))
		default:
			dst[i] = 0
		}
	}
}

// predict implements [store].
func (c *coefficients[T]) predict(b *band) {
	var above []T
	for y := range b.height {
		row := c.data[b.start+y*b.stride:][:b.width]
		if y == 0 {
			for x := 1; x < len(row); x++ {
				row[x] += row[x-1]
			}
		} else {
			row[0] += above[0]
			for x := 1; x < len(row); x++ {
				row[x] += T(third(int32(row[x-1]) + int32(above[x]) + int32(above[x-1])))
			}
		}
		above = row
	}
}

// third divides a number by 3. It is correct only for numbers with 16 bits.
//
// Parameters:
//   - v: the number.
func third(v int32) int32 { return ((v+1)*21845 + 10922) >> 16 }

// slice is a slice of the low-delay syntax or of the high-quality syntax.
type slice struct {
	r    bitio.Reader // It continues after the end of the slice.
	size int          // The number of bytes.
	x, y int
}

// readCore reads the coefficients of a plane with the core syntax.
//
// Parameters:
//   - p: the plane.
func (d *decoder) readCore(p *plane) error {
	failures, count := p.failures, 0
	p.each(func(b *band) {
		count++
		if p.readBand(d, b) != nil {
			failures++
		}
	})
	if failures > count/2 {
		return picture.Invalid("data of a plane")
	}
	return nil
}

// readBandHeaders reads the sizes and the quantizers of the bands in a plane with the core syntax.
//
// Parameters:
//   - p: the plane.
func (d *decoder) readBandHeaders(p *plane) (err error) {
	r := &d.r
	p.failures = 0
	p.each(func(b *band) {
		if err != nil {
			return
		}
		r.Align()
		size := r.Interleaved()
		if b.size = 0; size == 0 {
			return
		}
		quantizer := r.Interleaved()
		if quantizer >= uint32(len(scales)) {
			err = errQuantizer
			return
		}
		b.quantizer = int(quantizer)
		r.Align()
		left := max(r.Left()/8, 0)
		if b.size = left; uint64(size) <= uint64(left) {
			b.size = int(size)
		} else {
			p.failures++
		}
		b.r = *r
		r.Skip(b.size * 8)
	})
	return err
}

// readSlices reads the coefficients with the low-delay syntax or the high-quality syntax.
func (d *decoder) readSlices() error {
	d.r.Align()
	d.slices = d.slices[:0]
	r := d.r
	for y := 0; r.Left() > 0 && y < d.rows; y++ {
		for x := 0; r.Left() > 0 && x < d.columns; x++ {
			s := slice{r: r, x: x, y: y}
			if d.isHighQuality {
				s.size = d.highQualitySize(&r)
			} else {
				n := int64(len(d.slices))
				s.size = int((n+1)*d.sliceBytes.num/d.sliceBytes.den - n*d.sliceBytes.num/d.sliceBytes.den)
			}
			if s.size < 0 || s.size > r.Left()/8 {
				return picture.Invalid("size of a slice")
			}
			d.slices = append(d.slices, s)
			r.Skip(s.size * 8)
		}
	}
	if !d.isHighQuality {
		d.threads.Each(len(d.slices), func(i int) { d.readLowDelaySlice(&d.slices[i]) })
	} else {
		if len(d.slices) != d.rows*d.columns {
			return picture.Invalid("number of slices")
		}
		d.threads.Each(d.rows, func(y int) {
			var spare sliceMemory
			for x := range d.columns {
				d.readHighQualitySlice(&d.slices[y*d.columns+x], &spare)
			}
		})
	}
	if d.hasPrediction {
		for i := range d.planes {
			d.planes[i].predict(&d.planes[i].bands[0][orientationLow])
		}
	}
	return nil
}

// highQualitySize returns the number of bytes in the next slice of the high-quality syntax. It is negative if it is too large.
//
// Parameters:
//   - r: the slice. The function does not change the position.
func (d *decoder) highQualitySize(r *bitio.Reader) int {
	data := r.Rest()
	size := int64(d.prefixBytes) + 1
	for range d.planes {
		if size > int64(len(data)) {
			continue
		}
		next := int64(0)
		if size < int64(len(data)) {
			next = int64(data[size])
		}
		size += next*int64(d.sizeScale) + 1
	}
	if size > int64(len(data)) {
		return -1
	}
	return int(size)
}

// readLowDelaySlice reads a slice of the low-delay syntax.
//
// Parameters:
//   - s: the slice.
func (d *decoder) readLowDelaySlice(s *slice) {
	r := &s.r
	start := r.Position()
	quantizer := int(r.Bits(7))
	sizeBits := bits.Len(uint(s.size * 8))
	if s.size == 0 {
		sizeBits = 1
	}
	lumaBits := int(r.Bits(sizeBits))
	end := r.Position() + min(lumaBits, r.Left())
	read := func(p *plane, second store) {
		p.each(func(b *band) {
			quantizer := max(quantizer-int(d.matrix[b.level][b.orientation]), 0)
			p.readPart(r, b.part(s.x, s.y, d.columns, d.rows), end, quantizer, b, second)
		})
	}
	read(&d.planes[0], nil)
	// The standard goes to the end of the luma. FFmpeg goes in the opposite direction.
	r.SetPosition(max(2*r.Position()-end, start))
	end = r.Position() + min(8*s.size-7-sizeBits-lumaBits, r.Left())
	read(&d.planes[1], d.planes[2].store)
}

// readHighQualitySlice reads a slice of the high-quality syntax. As in FFmpeg, there is no error for a slice that is not correct.
//
// Parameters:
//   - s: the slice.
//   - spare: the memory for the numbers.
func (d *decoder) readHighQualitySlice(s *slice, spare *sliceMemory) {
	r := &s.r
	r.Skip(8 * d.prefixBytes)
	first := int(r.Bits(8))
	if first >= len(scales) {
		return
	}
	var quantizers [maxLevels][orientations]uint8
	for i := range quantizers {
		for j := range quantizers[i] {
			quantizers[i][j] = uint8(max(first-int(d.matrix[i][j]), 0))
		}
	}
	for i := range d.planes {
		size := int64(d.sizeScale) * int64(r.Bits(8))
		if size > int64(r.Left()/8) {
			return
		}
		p := &d.planes[i]
		p.readSlice(d.data[r.Position()/8:], int(size), &p.layout, s.x, s.y, d, &quantizers, spare)
		r.Skip(int(size) * 8)
	}
}
