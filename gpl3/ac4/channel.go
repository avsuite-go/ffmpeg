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
	"github.com/avsuite-go/ffmpeg/internal/audiodsp"
	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	analysisHistory = filterLength - bandCount
	mostDelay       = 1312 // The largest delay between the transforms and the filter bank.
)

// channel contains the state of the tools for one slot of the channel element.
type channel struct {
	composer composer
	samples  [analysisHistory + mostDelay + mostLines]float32 // The samples before the filter bank. The last ones are the newest.
	input    [frameSlots]slot                                 // The usual sound. The first pastSlots are before the frame.
	output   [mostSlots + aheadSlots]slot                     // The sound with high frequencies.
	filled   int                                              // The number of slots of the output that the last frame made.
	highBand highBand
}

// ahead returns the number of slots after a frame that the decoder has.
//
// Parameters:
//   - f: the frame.
func (f *frameInfo) ahead() int { return 3 * f.slotSize }

// analyse calculates the subbands of a frame.
//
// Parameters:
//   - b: the filter bank.
//   - f: the frame.
//   - delay: the number of samples before the filter bank.
func (c *channel) analyse(b *filterBank, f *frameInfo, delay int) {
	copy(c.samples[analysisHistory+delay:], c.composer.samples[:f.base])
	c.composer.next(f.base)
	end := pastSlots + f.ahead()
	copy(c.input[:end], c.input[f.slots:f.slots+end])
	for i := range f.slots {
		b.analyse(&c.input[end+i], c.samples[i*bandCount:][:filterLength])
	}
	copy(c.samples[:analysisHistory+delay], c.samples[f.base:])
}

// expandLevels returns the gains of the slots for the original dynamic range.
//
// Parameters:
//   - e: the parameters for the high frequencies, which contain the range of the slots.
//   - x: the parameters for the dynamic range.
//   - size: the number of slots for a time slot of the parameters.
//   - isMean: the function returns the mean level and not the gain.
func (c *channel) expandLevels(levels *[mostSlots + aheadSlots]float32, e *extension, x *expander, size int) (from, to int) {
	from, to = e.borders[0]*size, e.borders[len(e.borders)-1]*size
	for t := from; t < to; t++ {
		s := &c.input[pastSlots+t]
		sum := float32(0)
		for k := x.first; k < e.start; k++ {
			re, im := absolute(s.re[k]), absolute(s.im[k])
			sum += max(re, im) + float32(0.5*min(re, im))
		}
		levels[t] = 0.9105 / fullScale * sum / float32(e.start-x.first)
	}
	return from, to
}

const (
	expandPower = (1 - 0.65) / 0.65
	expandScale = 2.9047 // 2 to the power of 1/0.65.
	fullScale   = 32768  // The largest sample.
)

// expand gives the channels their original dynamic range.
//
// Parameters:
//   - channels: the channels of all slots.
//   - f: the parameters of the frame.
//   - size: the number of slots for a time slot of the parameters.
func expand(channels *[slotCount]*channel, f *frame, size int) {
	x := &f.expander
	var shared [mostSlots + aheadSlots]float32
	for pass := range 2 {
		for i, slot := range x.slots {
			c, e := channels[slot], f.extensions[slot]
			if c == nil || e == nil || !x.isOn[i] && !x.isMean {
				continue
			}
			var gains [mostSlots + aheadSlots]float32
			from, to := c.expandLevels(&gains, e, x, size)
			if from >= to || e.start <= x.first {
				continue
			}
			area := gains[from:to]
			if !x.isShared && !x.isOn[i] {
				setMean(area)
			}
			for t, level := range area {
				area[t] = libm.Pow32(level, expandPower)
			}
			if x.isShared {
				if pass == 0 {
					for t, gain := range area {
						shared[from+t] += gain / float32(len(x.slots))
					}
					continue
				}
				if copy(area, shared[from:]); !x.isOn[i] {
					setMean(area)
				}
			} else if pass == 1 {
				continue
			}
			for t, gain := range area {
				s := &c.input[pastSlots+from+t]
				re, im := s.re[x.first:e.start], s.im[x.first:e.start]
				audiodsp.Scale.Best(re, re, gain*expandScale)
				audiodsp.Scale.Best(im, im, gain*expandScale)
			}
		}
	}
}

// setMean replaces all numbers with their mean.
//
// Parameters:
//   - v: the numbers.
func setMean(v []float32) {
	sum := float32(0)
	for _, x := range v {
		sum += x
	}
	sum /= float32(len(v))
	for i := range v {
		v[i] = sum
	}
}

// extend calculates the output for a frame.
//
// Parameters:
//   - e: the parameters, or nil if the sound has all frequencies.
//   - f: the frame.
func (c *channel) extend(e *extension, f *frameInfo) {
	copy(c.output[:], c.output[f.slots:])
	c.filled = max(c.filled-f.slots, 0)
	first := f.slots
	if e != nil {
		first = min(first, e.borders[0]*f.slotSize)
	}
	for t := c.filled; t < first; t++ {
		c.output[t] = c.input[pastSlots+t]
	}
	if c.filled = first; e == nil {
		return
	}
	c.filled = e.borders[len(e.borders)-1] * f.slotSize
	c.highBand.extend(c.output[:], c.input[:pastSlots+f.slots+f.ahead()], e, f.slotSize)
}
