// weights for filters that change the size of a picture
// Copyright (C) 2026 Niklas Haas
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

// Ported to Go from libswscale/filters.c in FFmpeg 9.1.

package scaling

import (
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/swscale"
)

// Kernel selects the function for the weights of a filter.
type Kernel int

// These are the functions.
const (
	Point    Kernel = iota // The nearest sample.
	Bilinear               // A line to the nearest samples on the two sides.
	Bicubic                // The parameters are B and C of the family of Mitchell and Netravali.
	Lanczos                // The first parameter is the radius.
)

const (
	weightUnit    = 1 << 14 // The sum of the weights of a sample before the conversion to floating-point numbers.
	weightLimit   = 256     // The largest number of weights for a sample.
	weightCutoff  = 0.002   // The filter ignores the outer weights that are smaller than this part of the sum.
	largestRadius = 10.0
)

// Resizing describes the change of the size in one direction.
type Resizing struct {
	Kernel     Kernel
	Parameters [2]float64
	From, To   int // The number of samples in the input and in the output.
	// Virtual is the exact size of the output. It is different from To if a chroma plane has a part of a sample at the end. Zero
	// means that it is the same.
	Virtual float64
}

// kernel returns the value of the function at a distance from the center.
//
// Parameters:
//   - x: the distance in samples.
//   - radius: the distance after which the value is zero.
func (r *Resizing) kernel(x, radius float64) float64 {
	x = math.Abs(x)
	switch {
	case x > radius:
		return 0
	case r.Kernel == Bilinear:
		return 1 - x
	case r.Kernel == Bicubic:
		return cubic(x, r.Parameters[0], r.Parameters[1])
	case r.Kernel == Lanczos:
		return sinc(x) * sinc(x/radius)
	}
	return 1
}

// cubic returns the value of the function with two polynomials of Mitchell and Netravali.
//
// Parameters:
//   - x: the distance from the center, from 0 to 2.
//   - b, c: the parameters.
func cubic(x, b, c float64) float64 {
	unit := 6 - float64(2*b)
	if x < 1 {
		p2 := -18 + float64(12*b) + float64(6*c)
		p3 := 12 - float64(9*b) - float64(6*c)
		return (unit + float64(x*x*(p2+float64(x*p3)))) / unit
	}
	q0 := float64(8*b) + float64(24*c)
	q1 := float64(-12*b) - float64(48*c)
	q2 := float64(6*b) + float64(30*c)
	q3 := -b - float64(6*c)
	return (q0 + float64(x*(q1+float64(x*(q2+float64(x*q3)))))) / unit
}

// sinc returns sin(πx)/(πx).
//
// Parameters:
//   - x: the position. It is not negative.
func sinc(x float64) float64 {
	if x < 1e-8 {
		return 1
	}
	x *= math.Pi
	return math.Sin(x) / x
}

// radius returns the distance after which the function has no important values.
func (r *Resizing) radius() (limit, important float64) {
	const step = 0.01
	switch r.Kernel {
	case Point:
		return 0.5, 0.5
	case Bilinear:
		return 1, 1 - weightCutoff
	case Bicubic:
		limit = 2
	case Lanczos:
		limit = r.Parameters[0]
	}
	important = limit
	last, value, integral := 0.0, 1.0, 0.0
	for x := step; x < limit+step; x += step {
		next := r.kernel(x, limit)
		integral += float64((value + next) * step)
		cutoff := weightCutoff * integral
		if value > cutoff && next <= cutoff || value < -cutoff && next >= -cutoff {
			// This is the position on the line between the two values.
			if next <= value {
				cutoff = -cutoff
			}
			important = min(x-float64((next+cutoff)*(x-last))/(next-value), limit)
		}
		last, value = x, next
	}
	return limit, important
}

// Filter calculates the weights.
func (r Resizing) Filter() (f swscale.Filter, err error) {
	if r.Kernel == Lanczos && !(r.Parameters[0] >= 1 && r.Parameters[0] <= largestRadius) || r.Kernel == Bicubic && !(r.Parameters[0] < 3) {
		return f, fmt.Errorf("the filter for scaling does not have the parameters %v", r.Parameters)
	}
	if r.Virtual == 0 {
		r.Virtual = float64(r.To)
	}
	ratio := r.Virtual / float64(r.From)
	stretch := 1.0 // A filter for a smaller picture has more samples, because each output sample is the mean of a larger area.
	if ratio < 1 && r.Kernel != Point {
		stretch = 1 / ratio
	}
	limit, radius := r.radius()
	radius = float64(radius * stretch)
	f.Size = min(int(math.Ceil(radius*2)), r.From)
	if f.Size > weightLimit {
		return f, fmt.Errorf("a filter with more than %d weights: %w", weightLimit, avutil.ErrUnsupported)
	}
	f.Weights, f.Positions = make([]float32, r.To*f.Size), make([]int32, r.To)
	values := make([]float64, f.Size)
	for i := range r.To {
		center := float64((float64(i)+0.5)*(1/ratio)) - 0.5
		if f.Size == 1 {
			f.Positions[i], f.Weights[i] = int32(min(max(math.Round(center), 0), float64(r.From-1))), 1
			continue
		}
		start := min(max(int(math.Ceil(center-radius)), 0), r.From-f.Size)
		f.Positions[i] = int32(start)
		base := float64((1 / stretch) * (float64(start) - center))
		for j := range values {
			values[j] = r.kernel(base+float64((1/stretch)*float64(j)), limit)
		}
		normalize(f.Weights[i*f.Size:][:f.Size], values)
	}
	return f, nil
}

// normalize changes the sum of the weights to 1, and rounds the weights. The rounding error of a weight goes to the next one.
//
// Parameters:
//   - weights: the result.
//   - values: the values of the function.
func normalize(weights []float32, values []float64) {
	positive, negative := 0.0, 0.0
	for _, v := range values {
		if v >= 0 {
			positive += v
		} else {
			negative += v
		}
	}
	sum, lost, rest := positive+negative, 0.0, weightUnit
	for i, v := range values {
		weight := rest // The last weight makes the sum correct.
		if i < len(values)-1 {
			exact := v/sum + lost
			weight = int(math.Round(exact * weightUnit))
			lost = exact - float64(float64(weight)/weightUnit)
		}
		rest -= weight
		weights[i] = float32(weight) / weightUnit
	}
}
