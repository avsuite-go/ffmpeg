// Rate control of the VC-3 (DNxHD and DNxHR) encoder
// Copyright (c) 2007 Baptiste Coudurier <baptiste dot coudurier at smartjog dot com>
// Copyright (c) 2011 MirriAd Ltd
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

// Ported to Go from libavcodec/dnxhdenc.c in FFmpeg 9.1.

package dnxhd

import (
	"errors"
	"math"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	qpToLambda  = 118 // Converts a quantizer to a Lagrange factor.
	lambdaShift = 10  // The scale of the Lagrange factor of the rate control.
	rowBits     = 32  // The number of bits in a row is a multiple of this number.
)

// errQuantizer shows that the picture is too large with all permitted quantizers.
var errQuantizer = errors.New("the picture is too large for the bit rate. Use a larger value for the option qmax")

// rate is the result for a macroblock with one quantizer.
type rate struct {
	bits  int32
	error uint32 // The sum of the squared errors.
}

// choice is the quantizer of a macroblock.
type choice struct {
	quantizer uint16
	bits      int32
}

// control selects the quantizers. All coding units have the same size. Thus the rate control finds the smallest quantizers that are
// possible, and the encoder fills the remaining bytes with zeros.
type control struct {
	choices   []choice // For each macroblock.
	rates     [][]rate // For each quantizer and each macroblock.
	order     []activity
	quantizer int // The last quantizer. The next search starts here.
	lambda    int // The last Lagrange factor.
}

// activity shows how many details a macroblock has.
type activity struct{ value, macroblock int }

// newControl makes the rate control.
//
// Parameters:
//   - s: the settings.
func newControl(s *encoderSettings) control {
	count := s.columns * s.rows
	c := control{choices: make([]choice, count), rates: make([][]rate, s.mostQuantizer), quantizer: 1, lambda: 2 << lambdaShift}
	if !s.isOptimal {
		c.order = make([]activity, count)
	}
	return c
}

// selectQuantizers selects the quantizers for a field.
//
// Parameters:
//   - e: the encoder with the coefficients of the field.
func (c *control) selectQuantizers(e *encoder) error {
	if e.isOptimal {
		return c.selectOptimal(e)
	}
	return c.selectFast(e)
}

// align returns the number of bits of a row with its padding.
//
// Parameters:
//   - bits: the number of bits.
func align(bits int) int { return (bits + rowBits - 1) &^ (rowBits - 1) }

// rowSize returns the number of bytes in a row.
//
// Parameters:
//   - y: the number of the row.
func (e *encoder) rowSize(y int) int {
	total := 0
	for _, c := range e.choices[y*e.columns:][:e.columns] {
		total += int(c.bits)
	}
	return align(total) / 8
}

// measure calculates the rates of all macroblocks for a quantizer.
//
// Parameters:
//   - e: the encoder.
//   - q: the quantizer.
func (c *control) measure(e *encoder, q int) {
	if c.rates[q] == nil {
		c.rates[q] = make([]rate, len(c.choices))
	}
	e.threads.Each(e.rows, func(y int) { e.measureRow(y, q, c.rates[q][y*e.columns:][:e.columns]) })
}

// measureRow calculates the rates of a row of macroblocks for a quantizer.
//
// Parameters:
//   - y: the number of the row.
//   - q: the quantizer.
//   - rates: gets the rates.
func (e *encoder) measureRow(y, q int, rates []rate) {
	const header, endCount = 12, 8 // A macroblock starts with 12 bits.
	most := header + endCount*e.codes.end.Length
	if e.hasFullChroma {
		most += endCount * e.codes.end.Length // FFmpeg adds the size of 16 codes, but there are only 12 blocks.
	}
	means := e.firstMeans()
	var levels quantized
	var decoded blocks.Block
	for x := range rates {
		r, list := rate{bits: int32(most)}, e.macroblock(e.coefficients, x, y)
		for i := range list {
			b, plane := &list[i], e.plane(i)
			mean := int(b[0])
			quantizeLevels.Best(&levels, b, &e.factors[q][min(plane, 1)], e.scale)
			r.bits += int32(e.codes.meanSize(mean-means[plane]) + e.codes.size(&levels))
			means[plane] = mean
			if e.isOptimal {
				r.error += e.blockError(&decoded, b, &levels, &e.macroblock(e.pixels, x, y)[i], plane, q)
			}
		}
		rates[x] = r
	}
}

// blockError returns the sum of the squared errors of a block after a decoder read it.
//
// Parameters:
//   - decoded: gets the pixels of the decoder.
//   - b: the coefficients.
//   - levels: the quantized coefficients.
//   - pixels: the pixels.
//   - plane: the plane of the block.
//   - q: the quantizer.
func (e *encoder) blockError(decoded, b *blocks.Block, levels *quantized, pixels *blocks.Block, plane, q int) uint32 {
	weights, exact, shift := e.luma, int32(32), 6
	if plane != 0 {
		weights = e.chroma
	}
	inverse := blocks.Inverse
	if e.sampleBits() == 10 {
		exact, shift, inverse = 8, 4, blocks.InverseDeep
	}
	*decoded = blocks.Block{b[0]}
	for others := levels.others; others != 0; others &= others - 1 {
		i := bits.TrailingZeros64(others) & 63
		weight := int32(weights[i])
		level := (2*int32(levels.sizes[i]) + 1) * int32(q) * weight
		if weight != exact {
			level += exact
		}
		if level >>= shift; b[i] < 0 {
			level = -level
		}
		decoded[blocks.Zigzag[i]&63] = int16(level)
	}
	inverse.Best(decoded)
	return sumSquares.Best(decoded, pixels)
}

// fits tells if the size of the picture is smaller than the permitted size, for one quantizer.
//
// Parameters:
//   - e: the encoder.
//   - q: the quantizer.
func (c *control) fits(e *encoder, q int) bool {
	c.measure(e, q)
	total := 0
	for y := range e.rows {
		for _, r := range c.rates[q][y*e.columns:][:e.columns] {
			total += int(r.bits)
		}
		total = align(total)
	}
	return total < e.bits
}

// findQuantizer finds the largest quantizer that makes the picture too large, or 1. The next quantizer is the smallest possible one
// for all macroblocks.
//
// Parameters:
//   - e: the encoder.
//
// The result isSufficient is true if the picture is not too large with the quantizer 1.
func (c *control) findQuantizer(e *encoder) (isSufficient bool, err error) {
	q, up, down, higher, lower := c.quantizer, 1, 1, 0, math.MaxInt
	for {
		if c.quantizer = q; c.fits(e, q) {
			if q == 1 {
				return true, nil
			}
			if higher == q-1 {
				c.quantizer = higher
				return false, nil
			}
			if lower = min(q, lower); higher != 0 {
				q = (q + higher) >> 1
			} else {
				q -= down
				down++
			}
			q, up = max(q, 1), 1
			continue
		}
		if lower == q+1 {
			return false, nil
		}
		if higher = max(q, higher); lower != math.MaxInt {
			q = (q + lower) >> 1
		} else {
			q += up
			up++
		}
		if down = 1; q >= e.mostQuantizer {
			return false, errQuantizer
		}
	}
}

// selectFast finds one quantizer for the picture. Then it uses the next larger quantizer for the macroblocks with the most details,
// because errors are not easily visible there, until the picture is sufficiently small.
//
// Parameters:
//   - e: the encoder.
func (c *control) selectFast(e *encoder) error {
	isSufficient, err := c.findQuantizer(e)
	if err != nil {
		return err
	}
	total := e.rows * (rowBits - 1) // The largest padding.
	for i, r := range c.rates[c.quantizer] {
		c.choices[i] = choice{uint16(c.quantizer), r.bits}
		total += int(r.bits)
	}
	if isSufficient {
		return nil
	}
	e.threads.Each(e.rows, e.measureActivity)
	slices.SortStableFunc(c.order, func(a, b activity) int { return b.value - a.value })
	rates, larger := c.rates[c.quantizer], c.rates[c.quantizer+1]
	for total > e.bits {
		before := total
		for _, a := range c.order {
			if total <= e.bits {
				break
			}
			i, next := a.macroblock, &c.choices[a.macroblock]
			total -= int(rates[i].bits - larger[i].bits)
			if next.quantizer < math.MaxUint8 {
				next.quantizer++
			}
			next.bits = larger[i].bits
		}
		if total >= before {
			return errQuantizer
		}
	}
	return nil
}

// measureActivity calculates the variance of the luma samples for a row of macroblocks.
//
// Parameters:
//   - y: the number of the row.
func (e *encoder) measureActivity(y int) {
	const size, unused = 16, 6 // FFmpeg ignores 6 bits of samples with 10 bits.
	for x := range e.columns {
		sum, squares := 0, 0
		width := min(e.stream.Width-x*size, size)
		for row := y * size; row < min((y+1)*size, e.height); row++ {
			if e.sampleBits() == 8 {
				for _, v := range e.planes[0][row*e.strides[0]+x*size:][:width] {
					sum += int(v)
					squares += int(v) * int(v)
				}
				continue
			}
			for _, v := range avutil.View[uint16](e.planes[0][row*e.strides[0]+x*size*2:][:width*2]) {
				sum += int(v >> unused)
				squares += int(v>>unused) * int(v>>unused)
			}
		}
		a := activity{macroblock: y*e.columns + x}
		if e.sampleBits() == 8 {
			a.value = (squares - sum*sum>>8 + 128) >> 8
		} else {
			a.value = squares>>8 - (sum>>8)*(sum>>8)
		}
		e.order[a.macroblock] = a
	}
}

// selectOptimal tries all quantizers for each macroblock. It uses those with the best relation of the size and the error.
//
// Parameters:
//   - e: the encoder.
func (c *control) selectOptimal(e *encoder) error {
	for q := 1; q < e.mostQuantizer; q++ {
		c.measure(e, q)
	}
	const growth = 5
	up, down, higher, lower := 2<<lambdaShift, 2<<lambdaShift, 0, math.MaxInt32
	for lambda := c.lambda; ; {
		isLast := lambda == higher
		if isLast {
			lambda++ // This factor made a sufficiently small picture. The choices of the last one are not correct.
		}
		total := c.chooseByError(e, uint32(lambda))
		switch {
		case isLast && total > e.bits:
			return errQuantizer
		case isLast:
			c.lambda = lambda
			return nil
		case total < e.bits:
			if lower = min(lambda, lower); higher != 0 {
				lambda = (lambda + higher) >> 1
			} else {
				lambda -= down
			}
			down, up = min(down*growth, math.MaxInt32), 1<<lambdaShift
			if lambda = max(lambda, 1); lambda == lower {
				c.lambda = lambda
				return nil
			}
		default:
			if higher = max(lambda, higher); lower != math.MaxInt32 {
				lambda = (lambda + lower) >> 1
			} else if lambda+up > math.MaxInt32 {
				return errQuantizer
			} else {
				lambda += up
			}
			up, down = min(up*growth, math.MaxInt32), 1<<lambdaShift
		}
	}
}

// chooseByError selects the best quantizer for each macroblock. It returns the size of the picture in bits. If the picture is too
// large, the function stops, and the size is not complete.
//
// Parameters:
//   - e: the encoder.
//   - lambda: the weight of the size.
func (c *control) chooseByError(e *encoder, lambda uint32) (total int) {
	for y := range e.rows {
		for i := y * e.columns; i < (y+1)*e.columns; i++ {
			least, best := uint32(math.MaxUint32), 1
			for q := 1; q < e.mostQuantizer; q++ {
				r := &c.rates[q][i]
				if score := uint32(r.bits)*lambda + r.error<<lambdaShift; score < least {
					least, best = score, q
				}
			}
			c.choices[i] = choice{uint16(best), c.rates[best][i].bits}
			total += int(c.choices[i].bits)
		}
		if total = align(total); total > e.bits {
			break
		}
	}
	return total
}
