// Real Audio 1.0 (14.4K)
// Copyright (c) 2008 Vitor Sessak; Copyright (c) 2003 Nick Kurshev
//     Based on public domain decoder at http://www.honeypot.net/audio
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

// Ported to Go from libavcodec/ra144.c and libavcodec/ra144dec.c in FFmpeg 9.1.

// Package ra144 contains the decoder and the encoder for RealAudio 1.0, the first codec of RealAudio, for modems with 14.4 kbit/s.
//
// A frame has 20 bytes for 160 samples in four subframes. The excitation of a subframe is the sum of an earlier part of the
// excitation and two vectors from tables. All calculations use integers.
package ra144

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/celp"
)

const (
	frameSize   = 20
	subframes   = 4
	subframe    = 40
	order       = 10
	longestLag  = 146
	shortestLag = subframe / 2
)

func init() {
	audiodec.Register(audiodec.Codec{
		Name: "real_144", ID: "ra_144", LongName: "RealAudio 1.0 (14.4K)", ChannelsFromData: true, New: newDecoder,
	})
}

// spectrum is the filter of a frame.
type spectrum struct {
	lpc    [order]int32 // The coefficients of the filter. They have 12 bits after the point.
	volume uint32       // The volume of a noise after the filter.
}

// decoder implements [avcodec.Decoder].
type decoder struct {
	audiodec.Base
	synthesizer
}

// synthesizer makes the sound from the values of the frames. The encoder also uses it, because it must know the sound that the
// decoder makes.
type synthesizer struct {
	energy     uint32 // The energy of the last frame.
	last       spectrum
	excitation [longestLag]int16
	speech     [order + subframe]int16 // The last samples of the subframe before, and then those of this subframe.
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
func newDecoder(stream *avcodec.Parameters, _ *avutil.Options) (avcodec.Decoder, error) {
	d := &decoder{Base: audiodec.NewBase(stream, avutil.SampleS16)}
	d.Stream.Layout = avutil.Mono
	return d, nil
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	return d.Run(packet, emit, d.frame)
}

// frame implements [audiodec.FrameFunc].
func (d *decoder) frame(data []byte) (int, error) {
	if len(data) < frameSize {
		return 0, audiodec.ErrPacket
	}
	samples := audiodec.Planes[int16](d.NewFrame(subframes * subframe))[0]
	r := bitio.NewReader(data[:frameSize])

	var reflection [order]int32
	for i, codes := range &reflectionCodes {
		reflection[i] = int32(codes[r.Bits(reflectionBits[i])])
	}
	filters := d.next(&reflection, uint32(energies[r.Bits(5)]))
	for i := range filters {
		d.synthesize(codes{lag: r.Bits(7), gain: r.Bits(8), first: r.Bits(7), second: r.Bits(7)}, &filters[i])
		for j, v := range d.speech[order:] {
			samples[i*subframe+j] = celp.ClipInt16(int32(v) * 4)
		}
	}
	return frameSize, nil
}

// subframeFilter contains the values for a subframe that it gets from the values of the frames.
type subframeFilter struct {
	lpc    [order]int16
	volume int32
}

// next starts a frame. It returns the filters of its subframes.
//
// Parameters:
//   - reflection: the reflection coefficients of the last subframe.
//   - energy: the energy of the last subframe.
func (d *synthesizer) next(reflection *[order]int32, energy uint32) (filters [subframes]subframeFilter) {
	present := spectrum{fromReflection(reflection), volume(reflection)}
	// The filters of the first three subframes are between those of the last frame and of this frame.
	middle := &d.last
	if energy > d.energy {
		middle = &present
	}
	filters[0] = d.interpolate(&present, 1, &d.last, d.energy)
	filters[1] = d.interpolate(&present, 2, middle, uint32(root(energy*d.energy)>>12))
	filters[2] = d.interpolate(&present, 3, &present, energy)
	filters[3] = present.filter(energy)
	d.energy, d.last = energy, present
	return filters
}

// filter returns the filter of a subframe that uses the spectrum without a change.
//
// Parameters:
//   - energy: the energy of the subframe.
func (s *spectrum) filter(energy uint32) subframeFilter {
	return subframeFilter{narrow(&s.lpc), int32(s.volume * energy >> 10)}
}

// interpolate returns the filter of a subframe.
//
// Parameters:
//   - present: the filter of this frame.
//   - weight: the weight of this frame. The sum of the weights is 4.
//   - other: the filter for a result that is not stable.
//   - energy: the energy of the subframe.
func (d *synthesizer) interpolate(present *spectrum, weight int32, other *spectrum, energy uint32) (f subframeFilter) {
	for i := range f.lpc {
		f.lpc[i] = int16((weight*present.lpc[i] + (subframes-weight)*d.last.lpc[i]) >> 2)
	}
	if reflection, ok := toReflection(&f.lpc); ok {
		f.volume = int32(volume(&reflection) * energy >> 10)
		return f
	}
	return other.filter(energy)
}

// codes contains the values that a packet has for a subframe.
type codes struct {
	lag           uint32 // It selects an earlier part of the excitation. Zero if the subframe does not use it.
	gain          uint32
	first, second uint32 // The numbers of the vectors.
}

// repeat returns an earlier part of the excitation. If it is shorter than a subframe, its start follows it.
//
// Parameters:
//   - code: the code of the lag, which is not zero.
func (d *synthesizer) repeat(code uint32) (past [subframe]int16) {
	lag := int(code) + shortestLag - 1
	source := d.excitation[longestLag-lag:]
	copy(past[min(lag, subframe):], source)
	copy(past[:min(lag, subframe)], source)
	return past
}

// factors returns the volumes of the three parts of the excitation, without the gain.
//
// Parameters:
//   - c: the values from the packet.
//   - past: the earlier part of the excitation. It has no effect without a lag.
//   - volume: the volume of the subframe.
func (c *codes) factors(past *[subframe]int16, volume int32) (factors [3]int32) {
	if c.lag != 0 {
		factors[0] = int32(uint32(inverseVolume(past)*volume) >> 12)
	}
	factors[1] = int32(firstVolumes[c.first]) * volume >> 8
	factors[2] = int32(secondVolumes[c.second]) * volume >> 8
	return factors
}

// synthesize makes the sound of a subframe.
//
// Parameters:
//   - c: the values from the packet.
//   - f: the filter.
func (d *synthesizer) synthesize(c codes, f *subframeFilter) {
	var past [subframe]int16
	if c.lag != 0 {
		past = d.repeat(c.lag)
	}
	factors := c.factors(&past, f.volume)
	for i, g := range gains[c.gain] {
		factors[i] = int32(uint32(int32(g)*factors[i]) >> gainShifts[c.gain])
	}

	copy(d.excitation[:], d.excitation[subframe:])
	block := d.excitation[longestLag-subframe:]
	a, b := &firstVectors[c.first], &secondVectors[c.second]
	for i := range block {
		block[i] = int16((int32(past[i])*factors[0] + int32(a[i])*factors[1] + int32(b[i])*factors[2]) >> 12)
	}
	copy(d.speech[:order], d.speech[subframe:])
	if !celp.SynthesizeInt16(d.speech[:], block, f.lpc[:], celp.Rounding{Add: 0xfff, Strict: true}) {
		clear(d.speech[:])
	}
}

// narrow returns the coefficients of a filter with 16 bits.
//
// Parameters:
//   - lpc: the coefficients.
func narrow(lpc *[order]int32) (result [order]int16) {
	for i, v := range lpc {
		result[i] = int16(v)
	}
	return result
}

// toReflection calculates the reflection coefficients of a filter. It returns false if the filter is not stable.
//
// Parameters:
//   - lpc: the coefficients of the filter.
func toReflection(lpc *[order]int16) (reflection [order]int32, ok bool) {
	var present, next [order]int32
	for i, v := range lpc {
		present[i] = int32(v)
	}
	isStable := func(v int32) bool { return uint32(v)+0x1000 <= 0x1fff }
	for i := order - 1; ; i-- {
		last := present[i]
		reflection[i] = last
		if !isStable(last) {
			return reflection, false
		}
		if i == 0 {
			return reflection, true
		}
		b := 0x1000 - last*last>>12
		if b == 0 {
			b = -2
		}
		b = 0x1000000 / b
		for j := range i {
			next[j] = (present[j] - last*present[i-1-j]>>12) * b >> 12
		}
		present = next
	}
}

// fromReflection calculates a filter from its reflection coefficients.
//
// Parameters:
//   - reflection: the reflection coefficients.
func fromReflection(reflection *[order]int32) (lpc [order]int32) {
	for i, r := range reflection {
		before := lpc
		for j := range i {
			lpc[j] = r*before[i-j-1]>>12 + before[j]
		}
		lpc[i] = r * 16
	}
	for i := range lpc {
		lpc[i] >>= 4
	}
	return lpc
}

// root returns the square root of a number, multiplied by 4096. The number has 20 bits or less.
//
// Parameters:
//   - x: the number.
func root(x uint32) int32 {
	shift := 2
	for ; x > 0xfff; x >>= 2 {
		shift++
	}
	return int32(math.Sqrt(float64(x<<20))) << shift
}

// volume returns the volume of a noise after a filter.
//
// Parameters:
//   - reflection: the reflection coefficients of the filter.
func volume(reflection *[order]int32) uint32 {
	v, shift := uint32(0x10000), order
	for _, r := range reflection {
		if v = uint32((0x1000000-r*r)>>12) * v >> 12; v == 0 {
			return 0
		}
		for ; v <= 0x3fff; v <<= 2 {
			shift++
		}
	}
	return uint32(root(v) >> shift)
}

// inverseVolume returns the inverse of the volume of a subframe.
//
// Parameters:
//   - samples: the subframe.
func inverseVolume(samples *[subframe]int16) int32 {
	sum := int32(0)
	for _, v := range samples {
		sum += int32(v) * int32(v)
	}
	if sum == 0 {
		return 0
	}
	return 0x20000000 / (root(uint32(sum)) >> 8)
}
