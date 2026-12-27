// Operational amplifiers of the filter in the SID
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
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

// Ported to Go from Spline.cpp and OpAmp.cpp in libresidfp 1.1.0.

package residfp

import "math"

// point is a point of a measured curve.
type point struct{ x, y float64 }

// segment is a polynomial of the third degree between two points of a curve.
type segment struct{ start, end, a, b, c, d float64 }

// spline is a smooth curve through a set of points that does not go above or below its points.
type spline struct {
	segments []segment
	current  int // The segment of the last value.
}

// newSpline calculates the segments of a curve.
//
// Parameters:
//   - points: the points, with x in ascending order.
func newSpline(points []point) spline {
	count := len(points) - 1
	widths, slopes := make([]float64, count), make([]float64, count)
	for i := range count {
		widths[i] = points[i+1].x - points[i].x
		slopes[i] = (points[i+1].y - points[i].y) / widths[i]
	}
	tangents := make([]float64, count+1)
	tangents[0], tangents[count] = slopes[0], slopes[count-1]
	for i := 1; i < count; i++ {
		if slopes[i-1]*slopes[i] <= 0 {
			continue // The point is a maximum or a minimum.
		}
		common := widths[i-1] + widths[i]
		tangents[i] = 3 * common / ((common+widths[i])/slopes[i-1] + (common+widths[i-1])/slopes[i])
	}
	segments := make([]segment, count)
	for i := range segments {
		inverse := 1 / widths[i]
		common := tangents[i] + tangents[i+1] - slopes[i] - slopes[i]
		segments[i] = segment{
			start: points[i].x, end: points[i+1].x,
			a: common * inverse * inverse, b: (slopes[i] - tangents[i] - common) * inverse, c: tangents[i], d: points[i].y,
		}
	}
	segments[count-1].end = math.MaxFloat64
	return spline{segments: segments}
}

// evaluate returns the value and the slope of the curve.
//
// Parameters:
//   - x: the position on the curve.
func (s *spline) evaluate(x float64) (value, slope float64) {
	c := &s.segments[s.current]
	if x < c.start || x > c.end {
		for i := range s.segments {
			if x <= s.segments[i].end {
				s.current, c = i, &s.segments[i]
				break
			}
		}
	}
	d := x - c.start
	value = float64((float64((float64(c.a*d)+c.b)*d)+c.c)*d) + c.d
	slope = float64((float64(3*c.a*d)+float64(2*c.b))*d) + c.c
	return value, slope
}

// amplifier is an operational amplifier with a resistor from the input to the output, which are transistors in the SID.
type amplifier struct {
	curve         spline
	supply        float64 // The supply voltage without the threshold voltage of a transistor.
	lowest, limit float64 // The range of the voltages.
	x             float64 // The voltage at the input of the amplifier, which is the start of the next search.
}

// solve returns the output voltage. It uses Newton's method, and a bisection when a step leaves the known range.
//
// Parameters:
//   - n: the ratio of the two resistors.
//   - input: the input voltage.
func (a *amplifier) solve(n, input float64) float64 {
	const precision = 1e-8
	low, high := a.lowest, a.limit
	above := func(v float64) float64 {
		if a.supply > v {
			return a.supply - v
		}
		return 0
	}
	gain, in := n+1, above(input)
	c := float64(n * float64(in*in))
	for {
		previous := a.x
		value, slope := a.curve.evaluate(previous)
		x, out := above(previous), above(value)
		f := float64(gain*float64(x*x)) - c - float64(out*out)
		a.x -= f / (2 * (float64(out*slope) - float64(gain*x)))
		if math.Abs(a.x-previous) < precision {
			value, _ = a.curve.evaluate(a.x)
			return value
		}
		if f < 0 {
			high = previous
		} else {
			low = previous
		}
		if a.x <= low || a.x >= high {
			a.x = (low + high) * 0.5
		}
	}
}
