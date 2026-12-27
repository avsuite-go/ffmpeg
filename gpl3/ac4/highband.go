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
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	pastSlots  = 4 // The number of slots before a frame that the prediction uses.
	aheadSlots = 6 // The largest number of slots after a frame that the decoder has.
	frameSlots = pastSlots + mostSlots + aheadSlots
	limitGain  = 1.41254     // The largest gain relative to the mean gain of the band.
	mostGain   = 1e5         // The largest gain.
	mostBoost  = 1.584893192 // The largest gain that corrects the energy after the limit.
	mostFilter = 4           // Larger coefficients of the prediction are not reliable.
)

// chirpSpeeds contains the strengths of the filter that removes tones. The indexes are the numbers of the last and present frames.
var chirpSpeeds = [4][4]float32{{0, 0.6, 0.9, 0.98}, {0.6, 0.75, 0.9, 0.98}, {0, 0.75, 0.9, 0.98}, {0, 0.75, 0.9, 0.98}}

// spectralGains contains one number for each subband.
type spectralGains [bandCount]float32

// highBand makes the high frequencies of a channel from the low ones. It keeps the data for the next frame.
type highBand struct {
	chirps      [mostNoiseBands]float32
	filters     [mostNoiseBands]uint8
	tones       [bandCount]bool // The subbands with a tone in the last envelope.
	isAtEnd     bool            // The last frame has the sudden start of a sound at its end.
	noiseIndex  int
	toneIndex   int
	prediction  predictor
	high        [mostSlots + aheadSlots]slot // The copied frequencies.
	flattener   flattener
	energy      [mostEnvelopes]spectralGains
	gain, noise spectralGains
	tone        spectralGains
}

// extend makes the high frequencies for the slots of the envelopes.
//
// Parameters:
//   - output: the function writes all subbands here. The first slot is the first one of the frame.
//   - input: the slots with the usual sound. The first one is pastSlots before the frame. All slots that the decoder has are there.
//   - e: the parameters.
//   - slotSize: the number of slots for one time slot of the parameters.
func (h *highBand) extend(output, input []slot, e *extension, slotSize int) {
	first, end := e.borders[0]*slotSize, e.borders[len(e.borders)-1]*slotSize
	if e.isReset {
		h.noiseIndex = 0
	}
	h.updateChirps(e)
	h.prediction.calculate(input, e.first)
	h.copyBands(input, e, first, end)

	before := -1 // The envelope with a sound that started at the end of the last frame.
	if h.isAtEnd {
		before = 0
	}
	noisePart, subbands := 0, e.end-e.start
	var tones [bandCount]bool
	for i := range len(e.borders) - 1 {
		from, to := e.borders[i]*slotSize, e.borders[i+1]*slotSize
		if noisePart+2 < len(e.noiseBorders) && e.borders[i] >= e.noiseBorders[noisePart+1] {
			noisePart++
		}
		isSudden := i == e.pointer || i == before
		tones = h.selectTones(e, i, before == 0)
		h.measure(e, i, from, to)
		h.calculateGains(e, i, noisePart, &tones, isSudden)
		for t := from; t < to; t++ {
			h.write(&output[t], &input[pastSlots+t], &h.high[t], e, t-first, t/slotSize < mostExtensionSlots && e.hasSound[t/slotSize])
		}
	}
	h.toneIndex = (h.toneIndex + end - first) % 4
	h.noiseIndex = (h.noiseIndex + subbands*(end-first)) % len(noiseSamples)
	h.isAtEnd = e.pointer == len(e.borders)-1
	h.tones, h.filters = tones, e.filters
}

// updateChirps calculates the strength of the filter that removes tones for each band. The strength does not change suddenly.
//
// Parameters:
//   - e: the parameters.
func (h *highBand) updateChirps(e *extension) {
	const smallest = 0.015625
	for band := range e.extensionBands.noise[1:] {
		v, last := chirpSpeeds[h.filters[band]][e.filters[band]], h.chirps[band]
		if v < last {
			v = float32(0.75*v) + float32(0.25*last)
		} else {
			v = float32(0.90625*v) + float32(0.09375*last)
		}
		if v < smallest {
			v = 0
		}
		h.chirps[band] = v
	}
}

// predictor calculates how well a subband can be predicted from its past. The prediction describes the tones.
type predictor struct {
	first, second [2]spectralGains // The complex coefficients for the slots two and four slots before.
}

// calculate calculates the coefficients.
//
// Parameters:
//   - input: refer to [highBand.extend].
//   - count: the number of subbands.
func (p *predictor) calculate(input []slot, count int) {
	// These are the products of the present slot, the slot two before it, and the slot four before it.
	var c01, c02, c12 [2]spectralGains
	var c11, c22 spectralGains
	for t := pastSlots; t < len(input); t += 2 {
		x, y, z := &input[t], &input[t-2], &input[t-4]
		addProducts(&c01, x, y, count)
		addProducts(&c02, x, z, count)
		addProducts(&c12, y, z, count)
		for k := range count {
			c11[k] += float32(y.re[k]*y.re[k]) + float32(y.im[k]*y.im[k])
			c22[k] += float32(z.re[k]*z.re[k]) + float32(z.im[k]*z.im[k])
		}
	}
	const almostOne = 1 / (1 + 1.0/(1<<20))
	for k := range count {
		var first, second complex128
		a, b, c := complexAt(&c01, k), complexAt(&c02, k), complexAt(&c12, k)
		v, w := float64(c11[k]), float64(c22[k])
		if d := float64(v*w) - float64((float64(real(c)*real(c))+float64(imag(c)*imag(c)))*almostOne); d != 0 {
			second = divided(product(a, c)-complex(float64(real(b)*v), float64(imag(b)*v)), d)
		}
		if v != 0 {
			first = divided(-a-product(second, complex(real(c), -imag(c))), v)
		}
		if size(first) >= mostFilter*mostFilter || size(second) >= mostFilter*mostFilter {
			first, second = 0, 0
		}
		p.first[0][k], p.first[1][k] = float32(real(first)), float32(imag(first))
		p.second[0][k], p.second[1][k] = float32(real(second)), float32(imag(second))
	}
}

// addProducts adds the products of a slot and the conjugate of an other slot.
//
// Parameters:
//   - sum: the function adds the products here.
//   - x, y: the slots.
//   - count: the number of subbands.
func addProducts(sum *[2]spectralGains, x, y *slot, count int) {
	for k := range count {
		sum[0][k] += float32(x.re[k]*y.re[k]) + float32(x.im[k]*y.im[k])
		sum[1][k] += float32(x.im[k]*y.re[k]) - float32(x.re[k]*y.im[k])
	}
}

// complexAt returns the complex number for a subband.
//
// Parameters:
//   - v: the real and imaginary parts.
//   - k: the subband.
func complexAt(v *[2]spectralGains, k int) complex128 {
	return complex(float64(v[0][k]), float64(v[1][k]))
}

// product multiplies complex numbers. It rounds each product, thus the result is the same on all processors.
//
// Parameters:
//   - x, y: the numbers.
func product(x, y complex128) complex128 {
	return complex(
		float64(real(x)*real(y))-float64(imag(x)*imag(y)),
		float64(real(x)*imag(y))+float64(imag(x)*real(y)),
	)
}

// divided divides a complex number by a real one.
//
// Parameters:
//   - v, d: the numbers.
func divided(v complex128, d float64) complex128 { return complex(real(v)/d, imag(v)/d) }

// size returns the square of the magnitude of a complex number.
//
// Parameters:
//   - v: the number.
func size(v complex128) float64 { return float64(real(v)*real(v)) + float64(imag(v)*imag(v)) }

// copyBands copies low frequencies to the high ones and changes the strength of their tones.
//
// Parameters:
//   - input, e: refer to [highBand.extend].
//   - from, to: the range of the slots.
func (h *highBand) copyBands(input []slot, e *extension, from, to int) {
	if e.config.flattens {
		h.flattener.calculate(input[pastSlots+from:pastSlots+to], e.start)
	}
	p := &h.prediction
	band := 0
	for _, patch := range e.patches {
		for i := range patch.count {
			source, target := patch.source+i, patch.target+i
			for band+2 < len(e.extensionBands.noise) && target >= e.extensionBands.noise[band+1] {
				band++
			}
			gain := float32(1)
			if e.config.flattens {
				gain = h.flattener.gains[source]
			}
			chirp := h.chirps[band]
			a, b := gain*chirp, gain*chirp*chirp
			ar, ai, br, bi := a*p.first[0][source], a*p.first[1][source], b*p.second[0][source], b*p.second[1][source]
			for t := from; t < to; t++ {
				x, y, z := &input[pastSlots+t], &input[pastSlots+t-2], &input[pastSlots+t-4]
				h.high[t].re[target] = float32(gain*x.re[source]) + float32(ar*y.re[source]) - float32(ai*y.im[source]) +
					float32(br*z.re[source]) - float32(bi*z.im[source])
				h.high[t].im[target] = float32(gain*x.im[source]) + float32(ar*y.im[source]) + float32(ai*y.re[source]) +
					float32(br*z.im[source]) + float32(bi*z.re[source])
			}
		}
	}
	// If the decoder removed a small group, there is no source for the last subbands.
	var last patch
	if last.target = e.start; len(e.patches) > 0 {
		last = e.patches[len(e.patches)-1]
	}
	for t := from; t < to; t++ {
		clear(h.high[t].re[last.target+last.count : e.end])
		clear(h.high[t].im[last.target+last.count : e.end])
	}
}

// selectTones finds the subbands with a tone in an envelope.
//
// Parameters:
//   - e: the parameters.
//   - i: the index of the envelope.
//   - isStart: a sound started at the end of the last frame.
func (h *highBand) selectTones(e *extension, i int, isStart bool) (tones [bandCount]bool) {
	high := e.envelopes[1]
	for band := range len(high) - 1 {
		middle := (high[band] + high[band+1]) / 2
		tones[middle] = e.hasTone[band] && (i >= e.pointer || isStart || h.tones[middle])
	}
	return tones
}

// measure calculates the mean energy of the copied frequencies in an envelope. The text of the standard gives the energy for a time
// slot of the parameters, which can have two slots. But the noise and the tones have the energy for one slot, and the levels in real
// streams continue the level of the usual sound only if the energy is also for one slot.
//
// Parameters:
//   - e: the parameters.
//   - i: the index of the envelope.
//   - from, to: the range of the slots.
func (h *highBand) measure(e *extension, i, from, to int) {
	energy := &h.energy[i]
	*energy = spectralGains{}
	for t := from; t < to; t++ {
		x := &h.high[t]
		for k := e.start; k < e.end; k++ {
			energy[k] += float32(x.re[k]*x.re[k]) + float32(x.im[k]*x.im[k])
		}
	}
	for k := e.start; k < e.end; k++ {
		energy[k] /= float32(to - from)
	}
	if e.config.interpolates {
		return
	}
	borders := e.envelopes[e.resolutions[i]]
	for band := range len(borders) - 1 {
		area := energy[borders[band]:borders[band+1]]
		sum := float32(0)
		for _, v := range area {
			sum += v
		}
		for k := range area {
			area[k] = sum / float32(len(area))
		}
	}
}

// calculateGains calculates the gain of the copied frequencies, and the levels of the noise and of the tones.
//
// Parameters:
//   - e: the parameters.
//   - i: the index of the envelope.
//   - noisePart: the index of the envelope for the noise.
//   - tones: the subbands with a tone.
//   - isSudden: a sound starts in this envelope. It gets no noise.
func (h *highBand) calculateGains(e *extension, i, noisePart int, tones *[bandCount]bool, isSudden bool) {
	const smallest = 1e-12
	energy := &h.energy[i]
	var levels spectralGains // The energy that the output must have.
	noiseBand := 0
	borders := e.envelopes[e.resolutions[i]]
	for band := range len(borders) - 1 {
		hasTone := false
		for k := borders[band]; k < borders[band+1]; k++ {
			hasTone = hasTone || tones[k]
		}
		for k := borders[band]; k < borders[band+1]; k++ {
			for noiseBand+2 < len(e.extensionBands.noise) && k >= e.extensionBands.noise[noiseBand+1] {
				noiseBand++
			}
			noise := e.noise[noisePart][noiseBand]
			level := e.levels[i][band]
			levels[k] = level
			tonal := level / (1 + noise)
			h.tone[k], h.noise[k] = 0, sqrt(tonal*noise)
			if tones[k] {
				h.tone[k] = sqrt(tonal)
			}
			switch {
			case hasTone:
				h.gain[k] = sqrt(tonal * noise / (1 + energy[k]))
			case isSudden:
				h.gain[k] = sqrt(level / (1 + energy[k]))
			default:
				h.gain[k] = sqrt(tonal / (1 + energy[k]))
			}
			if tones[k] || isSudden {
				h.noise[k] = 0
			}
		}
	}

	for band := range len(e.limits) - 1 {
		from, to := e.limits[band], e.limits[band+1]
		wanted, present := float32(0), float32(smallest)
		for k := from; k < to; k++ {
			wanted += levels[k]
			present += energy[k]
		}
		limit := float32(mostGain)
		if e.config.limits {
			limit = min(limit, limitGain*sqrt(wanted/present))
		}
		wanted, present = wanted+smallest, smallest
		for k := from; k < to; k++ {
			if h.gain[k] > limit {
				h.noise[k] *= limit / h.gain[k]
				h.gain[k] = limit
			}
			present += float32(energy[k]*h.gain[k]*h.gain[k]) + float32(h.tone[k]*h.tone[k]) + float32(h.noise[k]*h.noise[k])
		}
		boost := min(sqrt(wanted/present), mostBoost)
		for k := from; k < to; k++ {
			h.gain[k] *= boost
			h.noise[k] *= boost
			h.tone[k] *= boost
		}
	}
}

// sqrt returns the square root.
//
// Parameters:
//   - v: the number.
func sqrt(v float32) float32 { return float32(math.Sqrt(float64(v))) }

// write calculates one slot of the output.
//
// Parameters:
//   - output: the slot of the output.
//   - input: the usual sound.
//   - high: the copied frequencies.
//   - e: the parameters.
//   - number: the number of slots before this one in the envelopes.
//   - isWhole: the usual sound contains the high frequencies.
func (h *highBand) write(output, input, high *slot, e *extension, number int, isWhole bool) {
	*output = *input
	if isWhole {
		return
	}
	clear(output.re[e.start:])
	clear(output.im[e.start:])
	bands := e.envelopes[1]
	for band, has := range e.hasLines[:len(bands)-1] {
		if has {
			copy(output.re[bands[band]:bands[band+1]], input.re[bands[band]:])
			copy(output.im[bands[band]:bands[band+1]], input.im[bands[band]:])
		}
	}
	index := h.noiseIndex + number*(e.end-e.start) + 1
	for k := e.start; k < e.end; k++ {
		noise := noiseSamples[(index+k-e.start)%len(noiseSamples)]
		output.re[k] += float32(h.gain[k]*high.re[k]) + float32(h.noise[k]*real(noise))
		output.im[k] += float32(h.gain[k]*high.im[k]) + float32(h.noise[k]*imag(noise))
	}

	// The phase of a tone changes by a quarter of a period in each slot. The direction is different in adjacent subbands.
	turn := (h.toneIndex + number + 1) % 4
	for k := e.start; k < e.end; k++ {
		tone := h.tone[k]
		if turn >= 2 {
			tone = -tone
		}
		if turn%2 == 0 {
			output.re[k] += tone
		} else if k%2 == 0 {
			output.im[k] += tone
		} else {
			output.im[k] -= tone
		}
	}
}

// flattener removes the slope of the spectrum from the copied frequencies.
type flattener struct{ gains spectralGains }

// calculate finds the polynomial that is nearest to the spectrum and calculates the gains from it. The text of the standard divides
// by these gains, but then the spectrum has a larger slope and most of the gains of the subbands are more than their limit.
//
// Parameters:
//   - slots: the slots of the envelopes.
//   - count: the number of subbands with usual sound.
func (f *flattener) calculate(slots []slot, count int) {
	const order = 4
	var energy spectralGains
	for i := range slots {
		s := &slots[i]
		for k := range count {
			energy[k] += float32(s.re[k]*s.re[k]) + float32(s.im[k]*s.im[k])
		}
	}
	// The polynomials are orthogonal. Thus each coefficient is independent of the others.
	var last, present [bandCount]float64
	var levels, slope [bandCount]float64
	mean := 0.0
	for k := range count {
		levels[k] = float64(10 * libm.Log10(float64(energy[k])/float64(len(slots))+1))
		mean += levels[k]
		present[k] = 1
	}
	mean /= float64(count)
	lastNorm := 1.0
	for n := range min(order, count) {
		norm, product, shift := 0.0, 0.0, 0.0
		for k := range count {
			square := float64(present[k] * present[k])
			norm += square
			product += float64(present[k] * levels[k])
			shift += float64(square * float64(k))
		}
		factor := product / norm
		back := norm / lastNorm
		if n == 0 {
			back = 0
		}
		for k := range count {
			slope[k] += float64(factor * present[k])
			next := float64((float64(k)-shift/norm)*present[k]) - float64(back*last[k])
			last[k], present[k] = present[k], next
		}
		lastNorm = norm
	}
	for k := range count {
		f.gains[k] = libm.Pow32(10, float32((mean-slope[k])/20))
	}
}
