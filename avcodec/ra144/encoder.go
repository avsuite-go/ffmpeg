// Real Audio 1.0 (14.4K) encoder
// Copyright (c) 2010 Francesco Lavra <francescolavra@interfree.it>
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

// Ported to Go from libavcodec/ra144enc.c in FFmpeg 9.1.

package ra144

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/celp"
	"github.com/avsuite-go/ffmpeg/internal/lpc"
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:    avcodec.Descriptor{Name: "real_144", LongName: "RealAudio 1.0 (14.4K)", ID: "ra_144", Type: avcodec.Audio},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS16}, SampleRates: []int{8000},
		Layouts: []avutil.ChannelLayout{avutil.Mono}, SmallLastFrame: true, New: newEncoder,
	})
}

const (
	frameSamples = subframes * subframe
	unit         = 1.0 / 4096 // The value of the lowest bit of a coefficient or of a gain.
)

// vector contains the samples of a subframe while the encoder compares sounds.
type vector [subframe]float32

// encoder makes the frames of a stream. It compares each possible sound with the input, after the filter of the subframe.
type encoder struct {
	audioenc.Base
	synthesizer
	times    avcodec.FrameTimes
	samples  [frameSamples]int16 // The samples of the next packet, with 14 bits.
	analyzer lpc.Analyzer
	isAtEnd  bool // The last packet has all samples.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{Base: audioenc.NewBase("ra_144", frames, options), times: avcodec.NewFrameTimes(frameSamples)}
	e.Stream.FrameSize, e.Stream.InitialPadding, e.Stream.BitRate = frameSamples, frameSamples, 8000
	return e, nil
}

// Encode implements [avcodec.Encoder]. The filter of a frame also uses samples of the next frame. Thus there is a delay of one
// frame.
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if e.isAtEnd {
		return nil
	}
	e.isAtEnd = frame == nil
	if frame != nil {
		e.times.Add(frame)
	}
	return e.Send(frame, emit, e.append, func(p *avcodec.Packet) { e.times.Remove(p, frameSamples) })
}

// append writes a packet for the samples that the encoder has, and then keeps those of the frame.
//
// Parameters:
//   - dst: the memory for the packet.
//   - f: the next frame, or nil at the end.
func (e *encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	var next [frameSamples]int16
	if f != nil {
		for i, v := range avutil.View[int16](f.Data[0])[:f.Samples] {
			next[i] = v >> 2
		}
	}
	reflection, energyCode := e.analyze(&next)
	w := bitio.NewWriter(dst)
	for i := range reflection {
		code := nearest(reflection[i], reflectionCodes[i])
		w.Bits(reflectionBits[i], uint32(code))
		reflection[i] = int32(reflectionCodes[i][code])
	}
	w.Bits(5, uint32(energyCode))
	filters := e.next(&reflection, uint32(energies[energyCode]))
	for i := range filters {
		c := e.search((*[subframe]int16)(e.samples[i*subframe:]), &filters[i])
		w.Bits(7, c.lag)
		w.Bits(8, c.gain)
		w.Bits(7, c.first)
		w.Bits(7, c.second)
		e.synthesize(c, &filters[i])
	}
	e.samples = next
	return w.Bytes(), nil
}

// analyze returns the reflection coefficients and the code of the energy for the last subframe. It uses the samples around the
// middle of this subframe.
//
// Parameters:
//   - next: the next frame.
func (e *encoder) analyze(next *[frameSamples]int16) (reflection [order]int32, energyCode int) {
	const shift = 12
	var samples [frameSamples]int32
	const start = subframe + subframe/2
	energy := int32(0)
	for i := range samples {
		if at := start + i; at < frameSamples {
			samples[i] = int32(e.samples[at])
		} else {
			samples[i] = int32(next[at-frameSamples])
		}
		energy += samples[i] * samples[i] >> 4
	}
	energyCode = nearest(root(uint32(energy>>5))>>10, energies[:])

	var filters lpc.Coefficients
	e.analyzer.Analyze(samples[:], &lpc.Settings{
		Type: lpc.Levinson, Search: lpc.Estimate, MinOrder: order, MaxOrder: order, Precision: 16, MaxShift: shift,
	}, &filters)
	var coefficients [order]int16
	for i := range coefficients {
		coefficients[i] = int16(-filters.Values[order-1][i] << (shift - filters.Shift[order-1]))
	}
	reflection, ok := toReflection(&coefficients)
	if !ok { // The filter is not stable. Use that of the last frame.
		coefficients = narrow(&e.last.lpc)
		if reflection, ok = toReflection(&coefficients); !ok {
			reflection = [order]int32{}
		}
	}
	return reflection, energyCode
}

// nearest returns the index of the entry of a table that is nearest to a number.
//
// Parameters:
//   - v: the number.
//   - table: the table, whose numbers increase.
func nearest(v int32, table []int16) int {
	low, high := 0, len(table)-1
	for {
		middle := (low + high) / 2
		difference := int32(table[middle]) - v
		switch {
		case middle == low && int32(table[high])+difference > v:
			return low
		case middle == low:
			return high
		case difference > 0:
			high = middle
		default:
			low = middle
		}
	}
}

// filter calculates the sound of an excitation.
//
// Parameters:
//   - lpc: the coefficients.
//   - in: the excitation.
//   - history: the last samples of the subframe before, or zeros.
func filter(lpc *[order]float32, in *vector, history *[order]float32) vector {
	var work [order + subframe]float32
	copy(work[:], history[:])
	celp.Synthesize(work[:], in[:], lpc[:])
	return vector(work[order:])
}

// toVector converts samples.
//
// Parameters:
//   - samples: the samples.
func toVector[T int8 | int16](samples *[subframe]T) (v vector) {
	for i, s := range samples {
		v[i] = float32(s)
	}
	return v
}

// subtract subtracts a vector that is multiplied by a factor.
//
// Parameters:
//   - other: the other vector.
//   - factor: the factor.
func (v *vector) subtract(other *vector, factor float32) {
	for i, o := range other {
		v[i] -= float32(factor * o)
	}
}

// separate removes the part of a vector that another vector can replace. The two vectors are then orthogonal.
//
// Parameters:
//   - other: the other vector.
func (v *vector) separate(other *vector) {
	v.subtract(other, celp.Dot(v[:], other[:])/celp.Dot(other[:], other[:]))
}

// match returns the best factor for a sound, and a score that is higher if the rest is quieter. The score is zero if the sound
// does not help.
//
// Parameters:
//   - target: the sound that the encoder needs.
//   - v: the sound.
func (v *vector) match(target *vector) (score, factor float32) {
	common, energy := celp.Dot(target[:], v[:]), celp.Dot(v[:], v[:])
	if common <= 0 {
		return 0, 0
	}
	factor = common / energy
	return factor * common, factor
}

// search selects the values for a subframe.
//
// Parameters:
//   - samples: the samples of the subframe.
//   - f: the filter.
func (e *encoder) search(samples *[subframe]int16, f *subframeFilter) (c codes) {
	var lpc, history, silence [order]float32
	for i := range lpc {
		lpc[i], history[i] = float32(float64(f.lpc[i])*unit), float32(e.speech[subframe+i])
	}
	wanted := toVector(samples)
	rest := filter(&lpc, &vector{}, &history) // The sound that comes from the samples before.
	target := wanted
	target.subtract(&rest, 1)

	var sounds [3]vector
	var previous []*vector // The orthogonal sounds that the encoder selected.
	var past [subframe]int16
	if c.lag = e.searchLag(&target, &lpc); c.lag != 0 {
		past = e.repeat(c.lag)
		v := toVector(&past)
		sounds[0] = filter(&lpc, &v, &silence)
		previous = append(previous, &sounds[0])
	}
	first, sound, found := searchVector(&firstVectors, &target, &lpc, previous)
	if c.first = first; found {
		previous = append(previous, &sound)
	}
	c.second, _, _ = searchVector(&secondVectors, &target, &lpc, previous)

	a, b := toVector(&firstVectors[c.first]), toVector(&secondVectors[c.second])
	sounds[1], sounds[2] = filter(&lpc, &a, &silence), filter(&lpc, &b, &silence)
	factors := c.factors(&past, f.volume)
	c.gain = searchGain(&wanted, &rest, &sounds, &factors, c.lag != 0)
	return c
}

// searchLag finds the earlier part of the excitation that is most equal to the sound, and removes it from the target. The result
// is the code of the lag, or zero if no part helps.
//
// Parameters:
//   - target: the sound that the encoder needs.
//   - lpc: the coefficients of the filter.
func (e *encoder) searchLag(target *vector, lpc *[order]float32) (code uint32) {
	best, bestFactor := float32(0), float32(0)
	var bestSound vector
	for i := uint32(1); i <= longestLag-shortestLag+1; i++ {
		past := e.repeat(i)
		v := toVector(&past)
		sound := filter(lpc, &v, &[order]float32{})
		if score, factor := sound.match(target); score > best {
			best, bestFactor, bestSound, code = score, factor, sound, i
		}
	}
	if code != 0 {
		target.subtract(&bestSound, bestFactor)
	}
	return code
}

// searchVector finds the best vector of a table and removes it from the target. The third result is false if no vector helps.
//
// Parameters:
//   - table: the vectors.
//   - target: the sound that the encoder needs.
//   - lpc: the coefficients of the filter.
//   - previous: the sounds that the encoder selected before. The search only uses the part of a vector that they do not have.
func searchVector(table *[128][subframe]int8, target *vector, lpc *[order]float32, previous []*vector) (index uint32, best vector, found bool) {
	bestScore, bestFactor := float32(0), float32(0)
	for i := range table {
		v := toVector(&table[i])
		sound := filter(lpc, &v, &[order]float32{})
		for _, other := range previous {
			sound.separate(other)
		}
		if score, factor := sound.match(target); score > bestScore {
			index, best, bestScore, bestFactor = uint32(i), sound, score, factor
		}
	}
	if bestFactor != 0 {
		target.subtract(&best, bestFactor)
	}
	return index, best, bestFactor != 0
}

// searchGain returns the code of the best gains.
//
// Parameters:
//   - wanted: the samples of the subframe.
//   - rest: the sound that comes from the samples before.
//   - sounds: the three parts of the sound.
//   - factors: the volume of each part.
//   - hasLag: the subframe uses the first part.
func searchGain(wanted, rest *vector, sounds *[3]vector, factors *[3]int32, hasLag bool) (code uint32) {
	best := float32(math.MaxFloat32)
	for i := range gains {
		var g [3]float32
		for j := range g {
			g[j] = float32(float64(uint32(int32(gains[i][j])*factors[j])>>gainShifts[i]) * unit)
		}
		sum := float32(0)
		for j, v := range rest {
			if hasLag {
				v += float32(g[0] * sounds[0][j])
			}
			v += float32(g[1] * sounds[1][j])
			v += float32(g[2] * sounds[2][j])
			v -= wanted[j]
			if sum += float32(v * v); sum >= best {
				break // The sum can only increase.
			}
		}
		if sum < best {
			best, code = sum, uint32(i)
		}
	}
	return code
}
