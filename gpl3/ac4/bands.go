// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	mostNoiseBands = 5
	mostPatches    = 5
)

// The templates for the borders of the bands. The numbers are subbands of the filter bank.
var (
	coarseTemplate = []int{10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 22, 24, 26, 28, 30, 32, 35, 38, 42, 46}
	fineTemplate   = []int{18, 19, 20, 21, 22, 23, 24, 26, 28, 30, 32, 34, 36, 38, 40, 42, 44, 47, 50, 53, 56, 59, 62}
)

// extensionConfig contains the parameters of the tool that makes the high frequencies. All channels have the same ones.
type extensionConfig struct {
	hasLargeSteps bool // The steps of the levels are 3 dB and not 1.5 dB.
	start, stop   int  // The limits of the bands in the template.
	isFine        bool // The template is fineTemplate.
	interpolates  bool // Each subband has its measured level, and not each band.
	flattens      bool // The tool removes the slope of the low frequencies.
	limits        bool // The gain has a limit.
	noiseBands    int  // The number of bands in an octave for noise.
	countBits     int  // The size of the number of envelopes.
	resolution    int  // The rule for the resolution of an envelope.
}

// readExtensionConfig reads the parameters.
//
// Parameters:
//   - r: the reader.
func readExtensionConfig(r *reader) extensionConfig {
	return extensionConfig{
		hasLargeSteps: r.Flag(), start: r.number(3), stop: r.number(2), isFine: r.Flag(), interpolates: r.Flag(), flattens: r.Flag(),
		limits: r.Flag(), noiseBands: r.number(2), countBits: r.number(1) + 1, resolution: r.number(2),
	}
}

// patch is a group of adjacent subbands that the tool copies to higher frequencies.
type patch struct{ source, target, count int }

// extensionBands contains the borders of the bands. Each list also has the end of the last band.
type extensionBands struct {
	first     int      // The first subband of the template.
	start     int      // The first subband that the tool makes.
	end       int      // The end of the last subband.
	envelopes [2][]int // The bands for the levels, with low and high resolution.
	noise     []int
	limits    []int // The bands in which the gains have the same limit.
	patches   []patch
}

// newExtensionBands calculates the borders.
//
// Parameters:
//   - c: the parameters.
//   - offset: the number of bands of the template that contain usual sound.
//   - is48: the sample rate is a multiple of 48000 Hz.
func newExtensionBands(c *extensionConfig, offset int, is48 bool) (*extensionBands, error) {
	template := coarseTemplate
	if c.isFine {
		template = fineTemplate
	}
	master := template[2*c.start : len(template)-2*c.stop]
	if offset >= len(master)-1 {
		return nil, audiodec.ErrPacket
	}
	high := master[offset:]
	b := &extensionBands{first: master[0], start: high[0], end: high[len(high)-1]}

	// A band with low resolution contains two bands with high resolution. If their number is odd, the first one is alone.
	low := []int{high[0]}
	for i := 2 - (len(high)-1)%2; i < len(high); i += 2 {
		low = append(low, high[i])
	}
	b.envelopes = [2][]int{low, high}

	octaves := libm.Log2(float64(b.end) / float64(b.start))
	count := max(1, int(float64(float64(c.noiseBands)*octaves)+0.5))
	if count > mostNoiseBands {
		return nil, audiodec.ErrPacket
	}
	position := 0
	b.noise = []int{low[0]}
	for i := range count {
		position += (len(low) - 1 - position) / (count - i)
		b.noise = append(b.noise, low[position])
	}
	if err := b.makePatches(c, master, is48); err != nil {
		return nil, err
	}
	b.makeLimits()
	return b, nil
}

// makePatches selects the low frequencies that the tool copies.
//
// Parameters:
//   - c, is48: refer to [newExtensionBands].
//   - master: the borders of all bands of the template.
func (b *extensionBands) makePatches(c *extensionConfig, master []int, is48 bool) error {
	goal, lowest := 46, 2
	if is48 {
		goal = 43
	}
	if c.isFine {
		lowest = 4
	}
	last := len(master) - 1
	next := last
	if goal < b.end {
		next = slices.IndexFunc(master, func(v int) bool { return v >= goal })
	}
	limit, target := b.first, b.start
	for range 4 * mostPatches {
		i := next
		for i > 0 && master[i] > b.first-lowest+limit-(master[i]+b.first)%2 {
			i--
		}
		end := master[i]
		if count := end - target; count > 0 {
			source := b.first - (end+b.first)%2 - count
			if len(b.patches) == mostPatches || source < 0 {
				return audiodec.ErrPacket
			}
			b.patches = append(b.patches, patch{source, target, count})
			target, limit = end, end
		} else {
			limit = b.start
		}
		if master[next]-end < 3 {
			next = last
		}
		if end == b.end {
			if n := len(b.patches); n > 1 && b.patches[n-1].count < 3 {
				b.patches = b.patches[:n-1]
			}
			return nil
		}
	}
	return audiodec.ErrPacket
}

// makeLimits calculates the bands for the limit of the gain. An octave has not more than approximately four of them.
func (b *extensionBands) makeLimits() {
	const smallest = 0.245 // The size of a band in octaves.
	borders := []int{b.start}
	limits := slices.Clone(b.envelopes[0])
	for i, p := range b.patches {
		if i > 0 {
			limits = append(limits, p.target)
		}
		borders = append(borders, p.target+p.count)
	}
	slices.Sort(limits)
	limits = slices.Compact(limits)
	for i := 1; i < len(limits); {
		switch {
		case libm.Log2(float64(limits[i])/float64(limits[i-1])) >= smallest:
			i++
		case !slices.Contains(borders, limits[i]):
			limits = slices.Delete(limits, i, i+1)
		case !slices.Contains(borders, limits[i-1]):
			limits = slices.Delete(limits, i-1, i)
		default:
			i++
		}
	}
	b.limits = limits
}
