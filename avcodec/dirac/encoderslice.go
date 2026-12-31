// Slices of the VC-2 encoder
// Copyright (c) 2016 Open Broadcast Systems Ltd.
// Copyright (c) 2016 Rostislav Pehlivanov <atomnuker@gmail.com>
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

// Ported to Go from libavcodec/vc2enc.c in FFmpeg 9.1.

package dirac

import (
	"encoding/binary"
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/base/kernel"
)

// divider divides unsigned numbers by a constant. A multiplication is faster than a division.
type divider struct {
	factor, offset uint64
	shift          int
}

// newDivider returns a divider for a scale of the quantizer. A scale has two bits after the point.
//
// Parameters:
//   - scale: the scale.
func newDivider(scale uint32) divider {
	const pointBits = 2
	size := bits.Len32(scale) - 1
	d := divider{shift: 32 + size}
	factor := uint64(1) << d.shift / uint64(scale)
	switch rest := uint32((factor + 1) * uint64(scale)); {
	case scale&(scale-1) == 0:
		d.factor, d.offset = math.MaxUint32, math.MaxUint32
	case rest <= 1<<size:
		d.factor = factor + 1
	default:
		d.factor, d.offset = factor, factor
	}
	d.factor <<= pointBits
	return d
}

// divide returns the quotient without the fraction.
//
// Parameters:
//   - v: the dividend.
func (d *divider) divide(v uint32) uint32 {
	return uint32((uint64(v)*d.factor + d.offset) >> (d.shift & 63))
}

// The number of bands of a plane in the largest transform.
const mostBands = 1 + maxLevels*(orientations-1)

// coderSlice is a rectangular part of the picture.
type coderSlice struct {
	values    []int32 // The coefficients of all planes and bands.
	ends      [3][mostBands]int32
	bits      [len(scales)]int32 // The number of bits for each quantizer, or 0 if it is not known.
	quantizer int
	size      int // The number of bytes.
	start     int // The position in the packet.
}

// rateLimits has the limits for the size of the slices.
type rateLimits struct {
	picture         int // The number of bytes in a picture without the headers.
	lowest, highest int // The number of bits in a slice.
	unit            int // The size of each plane in a slice is a multiple of this number of bytes.
}

// set calculates the limits. The result is false if the bit rate is too low or too high.
//
// Parameters:
//   - bitRate: the bit rate for the pictures or fields.
//   - time: the duration of a frame.
//   - slices: the number of slices.
//   - nameSize: the number of bytes for the name of the program.
//   - tolerance: the difference between the limits in percent.
func (r *rateLimits) set(bitRate int64, time avutil.Rational, slices, nameSize int, tolerance float64) bool {
	const headers, mostUnits = 100, math.MaxUint8
	r.picture = int(avutil.Rescale(bitRate, int64(time.Num), int64(time.Den), avutil.RoundNearest)>>3) - headers - nameSize
	if r.picture < 0 {
		return false
	}
	limit := int(avutil.Rescale(int64(r.picture), 1, int64(slices), avutil.RoundNearest))
	largest := limit
	r.unit = 2
	for units := mostUnits + 1; units > mostUnits; r.unit *= 2 {
		size := r.round(largest)
		if size > limit {
			largest -= size - limit
			size = r.round(largest)
		}
		units = size / r.unit
	}
	smallest := int(float64(largest) - float64(float64(largest)*(tolerance/100)))
	r.lowest, r.highest = 8*smallest, 8*largest
	return smallest >= 0 && largest <= math.MaxInt32>>3
}

// round returns the size of a slice.
//
// Parameters:
//   - size: the number of bytes that the slice needs.
func (r *rateLimits) round(size int) int {
	const sizes = 4 // One byte has the quantizer, and three bytes have the sizes of the planes.
	return (size+r.unit-1)&^(r.unit-1) + sizes
}

// newSlices divides the picture into slices.
func (c *coder) newSlices() {
	total := 0
	for i := range c.planes {
		total += c.planes[i].layout.width * c.planes[i].layout.height
	}
	memory := make([]int32, total)
	c.slices = make([]coderSlice, c.columns*c.rows)
	for i := range c.slices {
		s := &c.slices[i]
		size := 0
		for j := range c.planes {
			n := 0
			c.planes[j].each(func(b *band) {
				a := b.part(i%c.columns, i/c.columns, c.columns, c.rows)
				size += (a.right - a.left) * (a.bottom - a.top)
				s.ends[j][n] = int32(size)
				n++
			})
		}
		s.values, memory = memory[:size:size], memory[size:]
	}
}

// loadSlice copies the coefficients of a slice. They then have the same sequence as in the stream.
//
// Parameters:
//   - i: the number of the slice.
func (c *coder) loadSlice(i int) {
	s := &c.slices[i]
	s.bits = [len(scales)]int32{}
	values := s.values
	for j := range c.planes {
		p := &c.planes[j]
		p.each(func(b *band) {
			a := b.part(i%c.columns, i/c.columns, c.columns, c.rows)
			for y := a.top; y < a.bottom; y++ {
				n := copy(values, p.coefficients.data[b.start+y*b.stride:][a.left:a.right])
				values = values[n:]
			}
		})
	}
}

// eachBand calls a function for each band of a plane in a slice.
//
// Parameters:
//   - s: the slice.
//   - plane: the number of the plane.
//   - quantizer: the quantizer of the slice.
//   - f: the function. Its parameters are the coefficients and the quantizer for the band.
func (c *coder) eachBand(s *coderSlice, plane, quantizer int, f func(values []int32, quantizer int)) {
	n, start := 0, int32(0)
	if plane > 0 {
		start = s.ends[plane-1][3*c.planes[plane].levels]
	}
	for level := range c.planes[plane].levels {
		for orientation := min(level, 1); orientation < orientations; orientation++ {
			end := s.ends[plane][n]
			f(s.values[start:end], max(quantizer-int(c.matrix[level][orientation]), 0))
			start = end
			n++
		}
	}
}

// measure returns the number of bits for a slice.
//
// Parameters:
//   - s: the slice.
//   - quantizer: the quantizer.
func (c *coder) measure(s *coderSlice, quantizer int) int {
	if s.bits[quantizer] != 0 {
		return int(s.bits[quantizer])
	}
	total := 1 // The number of bytes.
	for i := range c.planes {
		size := 0
		c.eachBand(s, i, quantizer, func(values []int32, quantizer int) { size += measureBand.Best(values, sizeLimits[quantizer]) })
		total += 1 + ((size+7)/8+c.rate.unit-1)&^(c.rate.unit-1)
	}
	s.bits[quantizer] = int32(8 * total)
	return 8 * total
}

// sizeLimits has the numbers from which on a coefficient needs two more bits, for each quantizer. The quantized number plus one is then
// not smaller than a power of two. The lists are in ascending order.
var sizeLimits = func() (limits [len(scales)][]int32) {
	const one = 4 // A scale has two bits after the point.
	for i, scale := range scales {
		for power := int64(2); ; power *= 2 {
			limit := (int64(scale)*(power-1) + one - 1) / one
			if limit > math.MaxInt32 {
				break
			}
			limits[i] = append(limits[i], int32(limit))
		}
	}
	return limits
}()

// measureBand returns the number of bits for coefficients. This operation uses the most time of the encoder.
var measureBand = kernel.New(measureBandPlain)

// measureBandPlain is the portable version of [measureBand]. A number needs one bit, two more bits for each limit, and one more bit for
// the sign.
//
// Parameters:
//   - values: the coefficients.
//   - limits: the list for the quantizer. Refer to [sizeLimits].
func measureBandPlain(values, limits []int32) int {
	size := len(values)
	for _, v := range values {
		v = max(v, -v)
		if v < limits[0] {
			continue
		}
		size++
		for _, limit := range limits {
			if v < limit {
				break
			}
			size += 2
		}
	}
	return size
}

// selectQuantizers selects the quantizer and the size of each slice.
func (c *coder) selectQuantizers() {
	c.threads.Each(c.rows, func(y int) {
		for i := y * c.columns; i < (y+1)*c.columns; i++ {
			c.loadSlice(i)
			c.selectQuantizer(&c.slices[i])
		}
	})

	// Use the bytes that are left for the largest slices.
	const mostLarge = 150
	left := c.rate.picture
	large := make([]*coderSlice, min(mostLarge, len(c.slices)))
	for i := range c.slices {
		s := &c.slices[i]
		left -= s.size
		for j, other := range large {
			if other == nil || s.size > other.size {
				large[j] = s
				break
			}
		}
	}
	for hasChange := true; hasChange && left > 0; {
		hasChange = false
		for _, s := range large {
			if left <= 0 || s == nil || s.quantizer == 0 {
				break
			}
			size := c.rate.round(c.measure(s, s.quantizer-1) / 8)
			if left > size-s.size {
				left -= size - s.size
				s.quantizer, s.size = s.quantizer-1, size
				hasChange = true
			}
		}
	}
}

// selectQuantizer finds a quantizer for which the size of the slice is between the limits. It starts with the last quantizer.
//
// Parameters:
//   - s: the slice.
func (c *coder) selectQuantizer(s *coderSlice) {
	const most = len(scales) - 1
	quantizer, step := s.quantizer, 1
	size, lastSize := c.measure(s, quantizer), 0
	last := [2]int{-1, -1}
	for size > c.rate.highest || size < c.rate.lowest {
		if size > c.rate.highest {
			quantizer += step
		} else {
			quantizer -= step
		}
		quantizer = min(max(quantizer, 0), most)
		size = c.measure(s, quantizer)
		if last[1] == quantizer {
			// The size changes between a number that is too large and one that is too small.
			if last[0] >= quantizer {
				quantizer, size = last[0], lastSize
			}
			break
		}
		step = min(max(step/2, 1), most/2)
		last, lastSize = [2]int{quantizer, last[0]}, size
	}
	s.quantizer, s.size = quantizer, c.rate.round(size/8)
}

// writeSlices writes all slices.
//
// Parameters:
//   - out: the packet.
func (c *coder) writeSlices(out *picture.Output) {
	end := len(out.Data)
	for i := range c.slices {
		c.slices[i].start = end
		end += c.slices[i].size
	}
	out.Data = append(out.Data, make([]byte, end-len(out.Data))...)
	c.threads.Each(c.rows, func(y int) {
		for i := y * c.columns; i < (y+1)*c.columns; i++ {
			s := &c.slices[i]
			c.writeSlice(s, out.Data[s.start:][:s.size], &c.writers[y])
		}
	})
}

// writeSlice writes a slice.
//
// Parameters:
//   - s: the slice.
//   - data: gets the bytes.
//   - w: memory for a plane.
func (c *coder) writeSlice(s *coderSlice, data []byte, w *bitio.Writer) {
	data[0] = byte(s.quantizer)
	data = data[1:]
	for i := range c.planes {
		w.Truncate(0)
		c.eachBand(s, i, s.quantizer, func(values []int32, quantizer int) { writeValues(w, values, &c.quantizers[quantizer]) })
		size := copy(data[1:], w.Bytes())
		full := (size + c.rate.unit - 1) &^ (c.rate.unit - 1)
		if i == len(c.planes)-1 {
			full = len(data) - 1
		}
		data[0] = byte(full / c.rate.unit)
		rest := data[1:][size:full]
		for j := range rest {
			rest[j] = 0xFF // These bits are the codes for zeros.
		}
		data = data[1+full:]
	}
}

// smallCodes has the codes for small positive numbers with the bit for the sign.
var smallCodes = func() (codes [63]struct{ value, size uint16 }) {
	for v := range codes {
		var w bitio.Writer
		w.Interleaved(uint32(v))
		w.Bits(1, 0)
		size := w.Len()
		w.Bits(16, 0)
		codes[v].value, codes[v].size = binary.BigEndian.Uint16(w.Bytes())>>(16-size), uint16(size)
	}
	return codes
}()

// writeValues writes the coefficients of a band.
//
// Parameters:
//   - w: the output.
//   - values: the coefficients.
//   - d: the quantizer.
func writeValues(w *bitio.Writer, values []int32, d *divider) {
	for _, v := range values {
		sign := uint32(v) >> 31
		size := d.divide(uint32(max(v, -v)))
		switch {
		case size == 0:
			w.Bits(1, 1)
		case size < uint32(len(smallCodes)):
			w.Bits(int(smallCodes[size].size), uint32(smallCodes[size].value)|sign)
		default:
			w.Interleaved(size)
			w.Bits(1, sign)
		}
	}
}
