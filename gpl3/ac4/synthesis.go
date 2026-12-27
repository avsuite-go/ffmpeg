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
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodsp"
)

// outputChannel makes the samples of a channel of the output.
type outputChannel struct {
	slots       [mostSlots]slot
	synthesizer synthesizer
}

// synthesis makes the samples from the data of the parser. It keeps the data for the next frame.
type synthesis struct {
	transforms *transforms
	bank       *filterBank
	channels   [slotCount]*channel
	mixer      mixer
	outputs    [mostChannels]*outputChannel // The index is the [avutil.Channel].
	held       []*frame                     // The frames for which the sound is not ready.
	isBehind   bool                         // The tracks for the channels above and behind are the only ones above.
}

// newSynthesis makes a synthesis for a group.
//
// Parameters:
//   - g: the group.
func newSynthesis(g *group) (*synthesis, error) {
	bank, err := newFilterBank()
	s := &synthesis{transforms: newTransforms(), bank: bank}
	s.isBehind = g.mode >= mode704 && g.mode <= mode914 && g.tops == topsBehind
	for mask := layoutOf(g); mask != 0; mask &= mask - 1 {
		s.outputs[bits.TrailingZeros64(mask)] = &outputChannel{}
	}
	return s, err
}

// target returns the output for a channel, or nil if the output does not have it.
//
// Parameters:
//   - channel: the number of the channel.
//   - count: the number of slots.
func (s *synthesis) target(channel, count int) []slot {
	if s.isBehind {
		switch avutil.Channel(channel) {
		case topFrontLeft, topFrontRight:
			return nil
		case topBackLeft:
			channel = int(topFrontLeft)
		case topBackRight:
			channel = int(topFrontRight)
		}
	}
	if o := s.outputs[channel]; o != nil {
		return o.slots[:count]
	}
	return nil
}

// run calculates the samples of a frame.
//
// Parameters:
//   - planes: the function writes the samples here.
//   - p: the parser, which contains the tracks.
//   - f: the parameters of the frame.
//   - r: the parameters of the frame rate.
func (s *synthesis) run(planes [][]float32, p *parser, f *frame, r *rateInfo) {
	info := &p.info
	for i, isUsed := range f.used {
		if isUsed && s.channels[i] == nil {
			s.channels[i] = &channel{}
		}
		if c := s.channels[i]; c != nil {
			var lines *track
			if isUsed {
				lines = &p.tracks[i]
			}
			c.composer.compose(s.transforms, lines, info.base)
		}
	}
	for _, pair := range f.sums {
		x, y := s.channels[pair[0]].composer.samples[:info.base], s.channels[pair[1]].composer.samples[:info.base]
		audiodsp.Butterfly.Best(x, y)
	}
	for _, c := range s.channels {
		if c != nil {
			c.analyse(s.bank, info, r.delay)
		}
	}

	for _, o := range s.outputs {
		if o != nil {
			clear(o.slots[:])
		}
	}
	// The sound is later than the parameters by some frames.
	if s.held = append(s.held, f); len(s.held) > r.held {
		s.finish(s.held[0], info)
		s.held = append(s.held[:0], s.held[1:]...)
	}
	plane := 0
	for _, o := range s.outputs {
		if o != nil {
			o.synthesizer.synthesize(s.bank, planes[plane], o.slots[:info.slots])
			audiodsp.Scale.Best(planes[plane], planes[plane], 1.0/fullScale)
			plane++
		}
	}
}

// finish applies the tools that operate on the subbands.
//
// Parameters:
//   - f: the parameters that belong to the sound.
//   - info: the size of the frame.
func (s *synthesis) finish(f *frame, info *frameInfo) {
	expand(&s.channels, f, info.slotSize)
	for i, c := range s.channels {
		if c != nil {
			c.extend(f.extensions[i], info)
		}
	}
	s.mixer.run(&f.mixing, func(index int) []slot {
		if c := s.channels[index]; c != nil {
			return c.output[:info.slots]
		}
		return nil
	}, func(channel int) []slot { return s.target(channel, info.slots) }, info.slots)
}
