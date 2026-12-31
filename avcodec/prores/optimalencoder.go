// Encoder for Apple ProRes that selects the best quantizers
// Copyright (c) 2011 Anatoliy Wasserman
// Copyright (c) 2012 Konstantin Shishkov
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

// Ported to Go from libavcodec/proresenc_kostya.c and libavcodec/proresenc_kostya_common.c in FFmpeg 9.1.

package prores

import (
	"errors"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "prores_ks", LongName: "Apple ProRes (iCodec Pro)", ID: "prores",
		Options: []string{"mbs_per_slice", "profile", "vendor", "bits_per_mb", "quant_mat", "alpha_bits", "q", "global_quality", "flags", "threads"},
	}, support, openOptimal)
}

// plan has the limits of the [optimalEncoder] for one profile.
type plan struct {
	smallest, largest int    // The usual range of the quantizers.
	rates             [4]int // The number of bits in a macroblock, for each size in [rateSizes].
	luma, chroma      int    // The indexes of the matrices.
}

// plans has the limits for each profile.
var plans = [...]plan{
	proxy:       {4, 8, [4]int{300, 242, 220, 194}, proxyMatrix, proxyChromaMatrix},
	light:       {1, 9, [4]int{720, 560, 490, 440}, lightMatrix, lightMatrix},
	standard:    {1, 6, [4]int{1050, 808, 710, 632}, standardMatrix, standardMatrix},
	highQuality: {1, 6, [4]int{1566, 1216, 1070, 950}, highQualityMatrix, highQualityMatrix},
	full:        {1, 6, [4]int{2350, 1828, 1600, 1425}, highQualityMatrix, highQualityMatrix},
	fullExtreme: {1, 6, [4]int{3525, 2742, 2400, 2137}, highQualityMatrix, highQualityMatrix},
}

// rateSizes has the largest number of macroblocks in a frame for the first rates of a [plan].
var rateSizes = [3]int{1620, 2700, 6075}

// These are the limits for the search.
const (
	choices      = 16                // It is larger than the number of quantizers in a plan.
	largestError = math.MaxInt32 / 2 // The error if the size is not permitted.
	largestSlice = 65000 * 8         // The largest permitted number of bits in a slice.
)

// choice is a quantizer for a slice, together with the best quantizers for the slices before it.
type choice struct {
	quantizer int
	previous  int // The index of the choice for the last slice.
	bits      int // The size of all slices until this one.
	err       int // The sum of the errors.
}

// optimalSettings contains the options of the [optimalEncoder].
type optimalSettings struct {
	plan
	rate  int // The permitted number of bits in a macroblock.
	fixed int // The quantizer for all slices, or zero.
}

// optimalEncoder selects the quantizers of a row of slices together. Thus the slices with many details can use the bits that the
// slices before them do not use.
type optimalEncoder struct {
	writer
	optimalSettings
	slices  []rawSlice
	choices [][choices]choice
}

// openOptimal makes the encoder "prores_ks".
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openOptimal(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const (
		automatic, qpToLambda = -1, 118
		largestFixed          = 64
		smallestRate          = 128
	)
	s, err := newSettings(frames, o, "Lavc")
	if err != nil {
		return picture.Encoding{}, err
	}
	s.sliceSize = o.Int("mbs_per_slice", mostMacroblocks, 1, mostMacroblocks)
	if s.sliceSize&(s.sliceSize-1) != 0 {
		return picture.Encoding{}, errors.New("the option mbs_per_slice must be a power of two")
	}

	profile := o.NamedInt("profile", automatic, automatic, fullExtreme, map[string]int{
		"auto": automatic, "proxy": proxy, "lt": light, "standard": standard, "hq": highQuality, "4444": full, "4444xq": fullExtreme,
	})
	if profile == automatic {
		if profile = highQuality; s.hasFullChroma {
			profile = full
		}
	}
	own := optimalSettings{plan: plans[profile], rate: o.Int("bits_per_mb", 0, 0, 8192)}
	if matrix := o.NamedInt("quant_mat", automatic, automatic, flatMatrix, map[string]int{
		"auto": automatic, "proxy": proxyMatrix, "lt": lightMatrix, "standard": standardMatrix, "hq": highQualityMatrix, "default": flatMatrix,
	}); matrix != automatic {
		own.luma, own.chroma = matrix, matrix
	}
	s.setProfile(profile, own.luma, own.chroma)

	alphaBits := o.Int("alpha_bits", 16, 0, 16)
	if s.hasAlpha() {
		s.stream.BitsPerCodedSample = 32
		switch {
		case profile < full:
			if alphaBits != 0 {
				o.Warnings = append(o.Warnings, "this profile does not have an alpha plane. Use the option profile to change it")
			}
		case alphaBits == 8:
			s.alpha = alphaScale{bits: 8, left: 16, right: 2}
		case alphaBits == 16:
			s.alpha = alphaScale{bits: 16, left: 6, right: 4}
		case alphaBits != 0:
			return picture.Encoding{}, errors.New("the option alpha_bits must be 0, 8 or 16")
		}
	}

	quality := o.Int("global_quality", 0, math.MinInt32, math.MaxInt32)
	if q := o.Float("q", -1, -1, math.MaxFloat32); q >= 0 {
		quality = int(qpToLambda * q)
	}
	switch own.fixed = quality / qpToLambda; {
	case own.fixed < 0 || own.fixed > largestFixed:
		return picture.Encoding{}, errors.New("the quantizer must be a number from 1 to 64")
	case own.fixed == 0 && own.rate == 0:
		size, i := s.columns*s.rows()*s.fields, 0
		for i < len(rateSizes) && size > rateSizes[i] {
			i++
		}
		if own.rate = own.rates[i]; s.alpha.bits != 0 {
			own.rate *= 20 // The size of the alpha plane does not depend on the quantizer.
		}
	case own.fixed == 0 && own.rate < smallestRate:
		return picture.Encoding{}, errors.New("the option bits_per_mb must be 128 or more")
	}
	return picture.Encoding{
		Parameters: s.stream, Threads: picture.ReadThreads(o),
		New: func() picture.Coder {
			count := s.slicesInRow()
			return &optimalEncoder{
				writer: writer{settings: s}, optimalSettings: own,
				slices: make([]rawSlice, count), choices: make([][choices]choice, count+1),
			}
		},
	}, nil
}

// EncodePicture implements [picture.Coder].
func (e *optimalEncoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	e.encode(e, f, out)
	return nil
}

// begin implements [method].
func (e *optimalEncoder) begin(f *avutil.Frame) (isTopFirst bool, c colors) {
	return f.TopFieldFirst, colors{
		uint8(avutil.ColorCode(f.Color.Primaries)), uint8(avutil.ColorCode(f.Color.Transfer)), uint8(avutil.ColorCode(f.Color.Space)),
	}
}

// beginField implements [method].
func (e *optimalEncoder) beginField() {}

// encodeRow implements [method].
func (e *optimalEncoder) encodeRow(f *field, y int) {
	x := 0
	for i := range e.slices {
		s := &e.slices[i]
		s.x, s.count = x, e.nextSlice(x)
		x += s.count
		e.load(s, f, y)
		if e.fixed == 0 {
			e.addChoices(i)
		}
	}
	best := e.best()
	for i := len(e.slices); i > 0; i-- { // Each choice has the best choice for the slice before it.
		c := &e.choices[i][best]
		best = c.previous
		e.choices[i][0].quantizer = c.quantizer
	}
	for i := range e.slices {
		q := e.fixed
		if q == 0 {
			q = e.choices[i+1][0].quantizer
		}
		e.writeColor(&e.slices[i], q)
		e.endSlice(&e.slices[i])
	}
}

// best returns the index of the best choice for the last slice of a row.
func (e *optimalEncoder) best() (best int) {
	last := &e.choices[len(e.slices)]
	best = e.smallest
	for q := e.smallest + 1; q <= e.largest+1; q++ {
		if last[q].err <= last[best].err {
			best = q
		}
	}
	return best
}

// measure calculates the size of a slice for a quantizer.
//
// Parameters:
//   - s: the slice.
//   - q: the quantizer.
//   - alphaSize: the number of bits in the alpha plane.
//   - most: the largest useful size. The function stops if the size is larger, and then the results are too small.
//
// It returns the number of bits and the sum of the absolute errors of the coefficients.
func (e *optimalEncoder) measure(s *rawSlice, q, alphaSize, most int) (size, err int) {
	size = alphaSize
	for i := 0; i < len(s.planes) && size <= most; i++ {
		c, d := &s.planes[i], &e.quantizers[min(i, 1)][q]
		err += quantizeLevels.Best(&e.levels, c, d) + c.meanError(d.first())
		size += (measurePlane(c, &e.levels, d.first(), most-size) + 7) &^ 7
	}
	return size, err
}

// meanError returns the sum of the errors of the first coefficients. It ignores the first block and uses the second one two times,
// as FFmpeg does.
//
// Parameters:
//   - scale: the divisor.
func (c *coefficients) meanError(scale int32) (err int) {
	add := func(v int16) {
		n := int32(v) - meanOffset
		err += int(max(n, -n) % scale)
	}
	add(c.rows[0][1])
	for _, v := range c.rows[0][1:c.count] {
		add(v)
	}
	return err
}

// addChoices adds the choices for a slice. For each quantizer, it finds the best quantizer of the last slice.
//
// Parameters:
//   - i: the number of the slice.
func (e *optimalEncoder) addChoices(i int) {
	s := &e.slices[i]
	var sizes, errs [choices]int
	alphaSize := 0
	if e.alpha.bits != 0 {
		alphaSize = e.alpha.measure(s.alpha)
	}
	for q := e.smallest; q <= e.largest; q++ {
		if sizes[q], errs[q] = e.measure(s, q, alphaSize, math.MaxInt); sizes[q] > largestSlice {
			errs[q] = largestError
		}
	}
	// The last choice is a larger quantizer. It is necessary if the slice is too large with the usual ones.
	extra, quantizer := e.largest+1, e.largest
	sizes[extra], errs[extra] = sizes[e.largest], errs[e.largest]+1
	if most := e.rate * s.count; sizes[extra] > most {
		for quantizer++; quantizer < largestQuantizer; quantizer++ {
			useful := most
			if quantizer == largestQuantizer-1 {
				useful = math.MaxInt // The correct size of the last one is always necessary.
			}
			if sizes[extra], errs[extra] = e.measure(s, quantizer, alphaSize, useful); sizes[extra] <= most {
				break
			}
		}
	}

	limit := (s.x + s.count) * e.rate
	previous, current := &e.choices[i], &e.choices[i+1]
	if i == 0 {
		*previous = [choices]choice{}
	}
	for q := e.smallest; q <= extra; q++ {
		c := choice{quantizer: q, err: math.MaxInt}
		if q == extra {
			c.quantizer = quantizer
		}
		for p := e.smallest; p <= extra; p++ {
			size, err := previous[p].bits+sizes[q], largestError
			if size <= limit && previous[p].err < largestError && errs[q] < largestError {
				err = previous[p].err + errs[q]
			}
			if err <= c.err {
				c.previous, c.bits, c.err = p, size, err
			}
		}
		current[q] = c
	}
}

// measure returns the approximate number of bits that write makes. FFmpeg uses the same approximation: a number of equal samples
// has one bit less than in the file.
//
// Parameters:
//   - samples: the samples.
func (a alphaScale) measure(samples []uint16) (size int) {
	previous, run := uint16(1<<a.bits-1), 0
	for i, v := range samples {
		if v == previous && i > 0 {
			run++
			continue
		}
		if i > 0 {
			size += runSize(run, 1)
		}
		_, n, _ := a.difference(v, previous)
		size += n
		previous, run = v, 0
	}
	return size + runSize(run, 0)
}

// runSize returns the approximate number of bits for a number of equal samples.
//
// Parameters:
//   - run: the number.
//   - empty: the result if the number is zero.
func runSize(run, empty int) int {
	switch {
	case run == 0:
		return empty
	case run < 16:
		return 4
	default:
		return 15
	}
}
