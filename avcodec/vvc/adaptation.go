// Filters, brightness curves and scaling factors of VVC pictures
// Copyright (C) 2023 Nuo Mi
// Copyright (C) 2022 Xu Mu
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

// Ported to Go from libavcodec/vvc/ps.c in FFmpeg 9.1.

package vvc

import "slices"

// These are the numbers of filters and coefficients of the adaptive filter.
const (
	lumaClasses        = 25
	lumaCoefficients   = 12
	mostChromaFilters  = 8
	chromaCoefficients = 6
	mostCrossFilters   = 4
	crossCoefficients  = 7
)

// adaptiveFilters has the filters of an adaptation parameter set.
type adaptiveFilters struct {
	luma        [lumaClasses][lumaCoefficients]int16
	lumaClips   [lumaClasses][lumaCoefficients]uint8 // The number of the limit for the differences.
	chroma      [mostChromaFilters][chromaCoefficients]int16
	chromaClips [mostChromaFilters][chromaCoefficients]uint8
	cross       [2][mostCrossFilters][crossCoefficients]int16 // The filters that change the chroma with the values of luma.
	chromaCount int
	crossCounts [2]int
}

// newAdaptiveFilters calculates the filters.
//
// Parameters:
//   - h: the parameters.
func newAdaptiveFilters(h *RawALFData) *adaptiveFilters {
	f := &adaptiveFilters{chromaCount: len(h.Chroma), crossCounts: [2]int{len(h.CCCb), len(h.CCCr)}}
	if h.LumaFilterSignalFlag {
		for i, from := range h.LumaCoeffDeltaIdx {
			setCoefficients(f.luma[i][:], f.lumaClips[i][:], h.Luma[from][:])
		}
	}
	for i := range h.Chroma {
		setCoefficients(f.chroma[i][:], f.chromaClips[i][:], h.Chroma[i][:])
	}
	for i, filters := range [2][]RawCrossFilter{h.CCCb, h.CCCr} {
		for j := range filters {
			for k, c := range filters[j] {
				if c.Abs != 0 {
					f.cross[i][j][k] = int16(signed(1<<uint(c.Abs-1), c.Sign))
				}
			}
		}
	}
	return f
}

// setCoefficients sets the coefficients and the limits of a filter.
//
// Parameters:
//   - coefficients, clips: the results.
//   - from: the elements of the stream.
func setCoefficients(coefficients []int16, clips []uint8, from []RawCoeff) {
	for i, c := range from {
		coefficients[i], clips[i] = int16(signed(c.Abs, c.Sign)), uint8(c.ClipIdx)
	}
}

// signed returns a number with a sign.
//
// Parameters:
//   - v: the number.
//   - isNegative: true if the result is the opposite number.
func signed(v int, isNegative bool) int {
	if isNegative {
		return -v
	}
	return v
}

// curveParts is the number of parts of a brightness curve. The curve is linear in each part.
const curveParts = 16

// curves has the brightness curves of a picture. The encoder changes the brightness to use the range of the samples better.
type curves struct {
	forward, inverse    []uint16 // The result for each sample.
	firstPart, lastPart int
	edges               [curveParts + 1]int // The first sample of each part after the forward curve.
	chromaFactors       [curveParts]int     // The factor for the residual of chroma in each part.
}

// newCurves calculates the curves.
//
// Parameters:
//   - h: the parameters, or nil if the stream does not have them.
//   - depth: the number of bits in a sample.
func newCurves(h *RawLMCSData, depth int) (*curves, error) {
	const precision = 11
	if h == nil {
		return nil, invalid("number of the brightness curve")
	}
	size := 1 << uint(depth)
	partSize := size / curveParts
	shift := uint(depth - 4)
	c := &curves{firstPart: h.MinBinIdx, lastPart: curveParts - 1 - h.DeltaMaxBinIdx}
	var widths, factors, inverseFactors [curveParts]int
	total := 0
	for i := c.firstPart; i <= c.lastPart; i++ {
		widths[i] = partSize + signed(h.DeltaCW[i].Abs, h.DeltaCW[i].Sign)
		total += widths[i]
	}
	if total > size-1 {
		return nil, invalid("size of the brightness curve")
	}
	change := signed(h.DeltaCRS.Abs, h.DeltaCRS.Sign)
	for i, width := range widths {
		start, end := c.edges[i], c.edges[i]+width
		c.edges[i+1] = end
		if group := uint(depth - 5); i >= c.firstPart && i <= c.lastPart && start%(1<<group) != 0 && start>>group == end>>group {
			return nil, invalid("position of a part of the brightness curve")
		}
		factors[i] = (width<<precision + 1<<(shift-1)) >> shift
		c.chromaFactors[i] = 1 << precision
		if width != 0 {
			chroma := width + change
			if chroma < partSize>>3 || chroma > partSize<<3-1 {
				return nil, invalid("factor of the brightness curve")
			}
			inverseFactors[i] = partSize << precision / width
			c.chromaFactors[i] = partSize << precision / chroma
		}
	}

	c.forward, c.inverse = make([]uint16, size), make([]uint16, size)
	value := func(start, factor, distance int) uint16 {
		return uint16(min(max(start+(factor*distance+1<<(precision-1))>>precision, 0), size-1))
	}
	part := c.firstPart
	for v := range size {
		i := v >> shift
		c.forward[v] = value(c.edges[i], factors[i], v-i*partSize)
		for part <= c.lastPart && v >= c.edges[part+1] {
			part++
		}
		i = min(part, curveParts-1)
		c.inverse[v] = value(i*partSize, inverseFactors[i], v-c.edges[i])
	}
	return c, nil
}

// scalingFactors has the factors for the coefficients of each type of block.
type scalingFactors struct {
	factors [scalingLists][64]uint8
	first   [scalingLists]uint8 // The factor for the first coefficient, from the list firstWithDC.
}

// scalingListSide returns the size of a list in one direction.
//
// Parameters:
//   - list: the number of the list.
func scalingListSide(list int) int {
	switch {
	case list < firstScaling4:
		return 2
	case list < firstScaling8:
		return 4
	}
	return 8
}

// newScalingFactors calculates the factors.
//
// Parameters:
//   - h: the parameters.
func newScalingFactors(h *RawScalingListData) *scalingFactors {
	const usual, base = 16, 8
	s := new(scalingFactors)
	for i := range h {
		l := &h[i]
		side := scalingListSide(i)
		deltas := make([]int, side*side)
		first := 0
		if !l.CopyModeFlag && len(l.DeltaCoef) > 0 {
			next := l.DCCoef // This is zero for the lists that do not have the element.
			first = next
			for j, delta := range l.DeltaCoef {
				next += delta
				deltas[j] = next
			}
		}
		isNew := !l.CopyModeFlag && !l.PredModeFlag
		from := i - l.PredIDDelta
		switch {
		case isNew:
			first += base
		case from == i:
			first += usual
		case from >= firstWithDC:
			first += int(s.first[from])
		default:
			first += int(s.factors[from][0])
		}
		s.first[i] = uint8(first)
		scan := scanOf(uint(logarithm(side)), uint(logarithm(side)))
		for j, delta := range deltas {
			at := int(scan[j].y)*side + int(scan[j].x)
			last := usual
			if isNew {
				last = base
			} else if from != i {
				last = int(s.factors[from][at])
			}
			s.factors[i][at] = uint8(last + delta)
		}
	}
	return s
}

// position is the position of a coefficient in a block, or that of a block of coefficients.
type position struct{ x, y uint8 }

// scans has the diagonal sequence of the coefficients for each size of a block, up to 16x16. The indexes are the logarithms of
// the width and of the height.
var scans = makeScans()

// makeScans calculates the table scans.
func makeScans() (all [5][5][]position) {
	for w := range all {
		for h := range all[w] {
			width, height := 1<<w, 1<<h
			for diagonal := range width + height - 1 {
				for x := range diagonal + 1 {
					if y := diagonal - x; x < width && y < height {
						all[w][h] = append(all[w][h], position{uint8(x), uint8(y)})
					}
				}
			}
			all[w][h] = slices.Clip(all[w][h])
		}
	}
	return all
}

// scanOf returns the sequence of the coefficients of a block.
//
// Parameters:
//   - widthBits, heightBits: the logarithms of the size.
func scanOf(widthBits, heightBits uint) []position { return scans[widthBits][heightBits] }
