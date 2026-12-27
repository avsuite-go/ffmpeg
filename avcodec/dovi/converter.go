// The conversion of Dolby Vision pictures to usual colors
// Copyright (C) 2021-2026 Niklas Haas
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

// Ported to Go from src/shaders/colorspace.c, src/colorspace.c and src/include/libplacebo/utils/libav_internal.h in libplacebo 7.

package dovi

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/kernel"
)

// Row is a row of pixels. Each list has the values of one component.
type Row [componentsInPixels][]float32

// matrix3 is a matrix with 3x3 numbers.
type matrix3 [3][3]float64

// lightToRGB converts the light of the three types of cones in the eye (LMS) to linear RGB with the primaries of BT.2020.
var lightToRGB = matrix3{
	{3.064396767855625, -2.165961226711146, 0.1015574148869036},
	{-0.65613130540261551, 1.7855694129834121, -0.12943951030147041},
	{0.017360633500538487, -0.047244531564539943, 1.0298894699757705},
}

// blockPixels is the number of pixels that a [reshaper] processes together.
const blockPixels = 64

// block has the values of some pixels for one component.
type block [blockPixels]float32

// Converter changes the pixels of one picture to RGB with the primaries of BT.2020 and the PQ transfer function. These are
// the steps:
//
//  1. The curves restore the original values of the base layer.
//  2. The enhancement layer corrects these values. This step is optional.
//  3. A matrix makes non-linear RGB or LMS values.
//  4. A second matrix makes linear RGB values with the primaries of BT.2020.
//
// Several goroutines can use a converter at the same time.
type Converter struct {
	curves     [componentsInPixels]reshaper
	toRGB      [3][3]float32
	black      [3]float32 // The result of toRGB for an input of zero.
	toLinear   [3][3]float32
	residuals  [componentsInPixels]residual
	isEnhanced bool
	light      *lightTables
}

// NewConverter prepares the conversion of a picture.
//
// Parameters:
//   - m: the metadata of the picture.
func NewConverter(m *Metadata) *Converter {
	c := &Converter{light: sharedLight(), isEnhanced: m.HasResidual()}
	coefficient := math.Ldexp(1, -m.Header.CoefficientBits)
	for i := range c.curves {
		c.curves[i] = newReshaper(&m.Mapping.Curves[i], math.Ldexp(1, -m.Header.BaseDepth), coefficient)
		c.residuals[i] = newResidual(&m.Mapping.Enhancements[i], coefficient)
	}
	offsets := m.Color.Offset
	if offsets == usualColor.Offset {
		// FFmpeg gives these offsets to a picture without a description. They are for samples with values from 0 to 4.
		for i := range offsets {
			offsets[i].Den *= 4
		}
	}
	var linear matrix3
	for row := range 3 {
		var black float64
		for column := range 3 {
			v := m.Color.ToRGB[3*row+column].Float()
			c.toRGB[row][column] = float32(v)
			black -= float64(v * offsets[column].Float())
			for i := range 3 {
				linear[row][column] += float64(lightToRGB[row][i] * m.Color.ToLMS[3*i+column].Float())
			}
		}
		c.black[row] = float32(black)
	}
	for row := range 3 {
		for column := range 3 {
			c.toLinear[row][column] = float32(linear[row][column])
		}
	}
	return c
}

// HasResidual tells if the picture is complete only with its enhancement layer. The result is also false for the streams that have
// an enhancement layer without a function (MEL).
func (m *Metadata) HasResidual() bool {
	if m.Header.NoResidual || m.Mapping.EnhancementMethod != EnhancementDeadzone {
		return false
	}
	empty := Enhancement{Most: 1 << m.Header.CoefficientBits}
	return m.Mapping.Enhancements != [componentsInPixels]Enhancement{empty, empty, empty}
}

// Convert changes a row of pixels.
//
// Parameters:
//   - row: the samples of the base layer, divided by 2 to the power of their number of bits. It gets red, green and blue with values
//     from 0 to 1.
//   - enhancement: the samples of the enhancement layer as integers, or nil. The function has no effect on a picture for which
//     [Metadata.HasResidual] is false. It changes these values.
func (c *Converter) Convert(row, enhancement *Row) {
	c.reshape(row)
	if enhancement != nil && c.isEnhanced {
		for i := range row {
			c.residuals[i].add(row[i], enhancement[i])
		}
	}
	c.convertColors(row)
}

// reshape restores the values of the components.
//
// Parameters:
//   - row: refer to [Converter.Convert].
func (c *Converter) reshape(row *Row) {
	var old [componentsInPixels]block // The regression needs the old values of all components.
	for start := 0; start < len(row[0]); start += blockPixels {
		size := min(blockPixels, len(row[0])-start)
		for i := range row {
			low, high := c.curves[i].low, c.curves[i].high
			for x, v := range row[i][start:][:size] {
				old[i][x] = min(max(v, low), high)
			}
		}
		for i := range row {
			c.curves[i].change(row[i][start:][:size], i, &old)
		}
	}
}

// convertColors changes the original components to RGB.
//
// Parameters:
//   - row: refer to [Converter.Convert].
func (c *Converter) convertColors(row *Row) {
	first, second, third := row[0], row[1][:len(row[0])], row[2][:len(row[0])]
	m, n, light := &c.toRGB, &c.toLinear, c.light
	for x, a := range first {
		b, d := second[x], third[x]
		red := light.linear(float32(m[0][0]*a) + float32(m[0][1]*b) + float32(m[0][2]*d) + c.black[0])
		green := light.linear(float32(m[1][0]*a) + float32(m[1][1]*b) + float32(m[1][2]*d) + c.black[1])
		blue := light.linear(float32(m[2][0]*a) + float32(m[2][1]*b) + float32(m[2][2]*d) + c.black[2])
		first[x] = light.code(float32(n[0][0]*red) + float32(n[0][1]*green) + float32(n[0][2]*blue))
		second[x] = light.code(float32(n[1][0]*red) + float32(n[1][1]*green) + float32(n[1][2]*blue))
		third[x] = light.code(float32(n[2][0]*red) + float32(n[2][1]*green) + float32(n[2][2]*blue))
	}
}

// reshaper is a [Curve] with floating-point numbers.
type reshaper struct {
	low, high float32
	limits    []float32 // The first value of each piece after the first one.
	pieces    []reshaperPiece
}

// reshaperPiece is a [Piece] with floating-point numbers.
type reshaperPiece struct {
	polynomial [3]float32
	orders     int // The number of orders of the regression, or 0 for a polynomial.
	constant   float32
	regression [mostOrders][coefficientsInMMR]float32
}

// newReshaper converts a curve.
//
// Parameters:
//   - c: the curve.
//   - pivot, coefficient: the factors for the pivots and for the coefficients.
func newReshaper(c *Curve, pivot, coefficient float64) reshaper {
	last := c.PivotCount - 1
	r := reshaper{high: 1}
	if last < 1 {
		return reshaper{high: 1, pieces: []reshaperPiece{{polynomial: [3]float32{1: 1}}}}
	}
	r.low, r.high = float32(float64(c.Pivots[0])*pivot), float32(float64(c.Pivots[last])*pivot)
	for _, p := range c.Pivots[1:last] {
		r.limits = append(r.limits, float32(float64(p)*pivot))
	}
	scale := func(v int64) float32 { return float32(float64(v) * coefficient) }
	for i := range c.Pieces[:last] {
		p := &c.Pieces[i]
		var piece reshaperPiece
		if p.Method == MethodPolynomial {
			for j := range p.PolynomialOrder + 1 {
				piece.polynomial[j] = scale(p.Polynomial[j])
			}
		} else {
			piece.orders, piece.constant = p.RegressionOrder, scale(p.Constant)
			for j, order := range p.Regression[:p.RegressionOrder] {
				for k, v := range order {
					piece.regression[j][k] = scale(v)
				}
			}
		}
		r.pieces = append(r.pieces, piece)
	}
	return r
}

// change calculates the values of one component.
//
// Parameters:
//   - dst: gets the values.
//   - component: the index of the component.
//   - old: the old values of all components.
func (r *reshaper) change(dst []float32, component int, old *[componentsInPixels]block) {
	piece := &r.pieces[0]
	if len(r.limits) == 0 && piece.orders > 0 {
		var result block
		regressBlock.Best(&result, old, piece)
		for x := range dst {
			dst[x] = min(max(result[x], 0), 1)
		}
		return
	}
	for x, v := range old[component][:len(dst)] {
		if len(r.limits) > 0 {
			i := 0
			for i < len(r.limits) && v >= r.limits[i] {
				i++
			}
			piece = &r.pieces[i]
		}
		if piece.orders > 0 {
			v = piece.regress(old[0][x], old[1][x], old[2][x])
		} else {
			p := &piece.polynomial
			v = float32((float32(p[2]*v)+p[1])*v) + p[0]
		}
		dst[x] = min(max(v, 0), 1)
	}
}

// regressBlock has the versions of [regressBlockPlain].
var regressBlock = kernel.New(regressBlockPlain)

// regressBlockPlain calculates [reshaperPiece.regress] for all pixels of a block.
//
// Parameters:
//   - dst: gets the values.
//   - old: the components.
//   - p: the part of the curve.
func regressBlockPlain(dst *block, old *[componentsInPixels]block, p *reshaperPiece) {
	for x := range dst {
		dst[x] = p.regress(old[0][x], old[1][x], old[2][x])
	}
}

// regress calculates a value from all components of a pixel.
//
// Parameters:
//   - a, b, c: the components.
func (p *reshaperPiece) regress(a, b, c float32) float32 {
	ab := float32(a * b)
	terms := [coefficientsInMMR]float32{a, b, c, ab, float32(a * c), float32(b * c), float32(ab * c)}
	powers, sum := terms, p.constant
	for order := range p.orders {
		if order > 0 {
			for i := range powers {
				powers[i] *= terms[i]
			}
		}
		for i, factor := range p.regression[order] {
			sum += float32(factor * powers[i])
		}
	}
	return sum
}

// residual is an [Enhancement] with floating-point numbers.
type residual struct{ offset, most, slope, threshold float32 }

// newResidual converts the description of one component.
//
// Parameters:
//   - e: the description.
//   - coefficient: the factor for the coefficients.
func newResidual(e *Enhancement, coefficient float64) residual {
	scale := func(v int64) float32 { return float32(float64(v) * coefficient) }
	return residual{float32(e.Offset), scale(e.Most), scale(e.Slope), scale(e.Threshold)}
}

// add corrects the values of a component.
//
// Parameters:
//   - row: the values.
//   - enhancement: the samples of the enhancement layer.
func (r *residual) add(row, enhancement []float32) {
	for x, v := range enhancement {
		code := float32(math.RoundToEven(float64(v - r.offset)))
		if code == 0 {
			continue
		}
		size := float32((float32(math.Abs(float64(code)))-0.5)*r.slope) + r.threshold
		size = min(max(size, -r.most), r.most)
		if code < 0 {
			size = -size
		}
		row[x] = min(max(row[x]+size, 0), 1)
	}
}
