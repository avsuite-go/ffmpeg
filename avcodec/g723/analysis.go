// G.723.1 encoder: filters and pitch
// Copyright (c) 2010 Mohamed Naufal Basheer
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

// Ported to Go from libavcodec/g723_1enc.c in FFmpeg 9.1.

package g723

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/celp"
)

// windowSize is the number of samples for the calculation of a filter.
const windowSize = 3 * subframe

// high rounds a number and returns its high 16 bits. It limits the result.
//
// Parameters:
//   - v: the number.
func high(v int64) int16 { return int16(celp.ClipInt32(v+1<<15) >> 16) }

// scaleDown returns a*b/32768 for two short numbers.
//
// Parameters:
//   - a, b: the numbers.
func scaleDown(a, b int16) int16 { return int16((int32(a)*int32(b) + 1<<14) >> 15) }

// dcFilter removes the mean of the samples.
type dcFilter struct {
	last int32 // The last sample.
	sum  int32
}

// apply filters samples.
//
// Parameters:
//   - dst: the result.
//   - src: the samples.
func (f *dcFilter) apply(dst, src []int16) {
	for i, v := range src {
		f.sum = (int32(v)-f.last)<<15 + multiply(f.sum, 0x7f00)
		f.last = int32(v)
		dst[i] = high(int64(f.sum))
	}
}

// newFilter calculates the coefficients of the filter for the shape of the voice.
//
// Parameters:
//   - samples: the samples around the subframe.
func newFilter(samples *[windowSize]int16) (s spectrum) {
	var v [windowSize]int16
	normalize(v[:], samples[:])
	for i, w := range &window {
		v[i] = scaleDown(v[i], w)
		v[windowSize-1-i] = scaleDown(v[windowSize-1-i], w)
	}
	total := int32(celp.DotInt16(v[:], v[:]))
	total += total >> 10
	shift := 30 - celp.Log2(total)
	rest := int32(high(int64(total << shift))) // The energy that the filter cannot predict.
	if rest == 0 {
		return s
	}
	var correlation [order]int16
	for i, w := range &lagWindow {
		t := int32(celp.DotInt16(v[:windowSize-1-i], v[i+1:]))
		correlation[i] = high(int64(multiply(t<<shift, int32(w))))
	}

	// This is the algorithm of Levinson and Durbin.
	for i := range s {
		t := int32(correlation[i]) << 13
		for j, c := range s[:i] {
			t -= int32(c) * int32(correlation[i-j-1])
		}
		t <<= 3
		if max(t, -t) >= rest<<16 {
			break
		}
		reflection := int32(int16(t / (rest << 1)))
		s[i] = int16((reflection + 2) >> 2)
		rest = int32(high(int64(rest<<16) - int64(multiply(t, reflection))))
		last := s
		for j, c := range last[:i] {
			s[j] = high(int64(c)<<16 - int64(reflection*int32(last[i-j-1])*2))
		}
	}
	return s
}

// frequencies changes the coefficients of a filter to frequencies.
//
// Parameters:
//   - last: the frequencies of the last frame, which are the result if the filter is not stable.
func (s *spectrum) frequencies(last *spectrum) (result spectrum) {
	const half = order / 2
	var wide spectrum
	for i, v := range s {
		wide[i] = scaleDown(v, widerFactors[i])
	}
	// The sum and the difference of the filter and its reverse.
	var f [2][half + 1]int32
	f[0][0], f[1][0] = 1<<25, 1<<25
	largest := f[0][0]
	for i := range half {
		a, b := int32(wide[i]), int32(wide[order-1-i])
		f[0][i+1] = -f[0][i] - (a+b)<<12
		f[1][i+1] = f[1][i] - (a-b)<<12
	}
	for i := range f {
		f[i][half] >>= 1
		for _, v := range f[i] {
			largest = max(largest, v, -v)
		}
	}
	shift := 30 - celp.Log2(largest)
	for i := range f {
		for j, v := range f[i] {
			f[i][j] = int32(high(int64(v << shift)))
		}
	}

	// Each zero of the two polynomials on the unit circle is a frequency. They alternate.
	evaluate := func(p, angle int) int32 {
		sum := int64(0)
		for i := range half + 1 {
			sum += int64(f[p][half-i] * int32(cosines[angle*i%(len(cosines)-1)]))
		}
		return celp.ClipInt32(sum * 2)
	}
	count, before := 0, evaluate(0, 0)
	for angle := 1; angle < len(cosines)/2; angle++ {
		present := evaluate(count&1, angle)
		if (present < 0) != (before < 0) {
			a, b := max(int64(before), -int64(before)), max(int64(present), -int64(present))
			// The position of the zero between the two angles.
			shift := max(30-celp.Log2(celp.ClipInt32(a+b)), 0)
			result[count] = int16((angle-1)<<7) + int16((a<<shift>>9)/((a+b)<<shift>>16))
			if count++; count == order {
				return result
			}
			present = evaluate(count&1, angle)
		}
		before = present
	}
	return *last
}

// quantize selects the entries of the tables for the frequencies.
//
// Parameters:
//   - s: the frequencies.
//   - last: the frequencies of the last frame.
func (f *fields) quantize(s spectrum, last *spectrum) {
	// Frequencies that are near to each other are more important.
	const one, smallest = 1 << 20, 0x20
	var weights spectrum
	largest := int16(0)
	for i := range weights {
		switch {
		case i == 0:
			weights[i] = int16(one / max(int32(s[1])-int32(s[0]), 1))
		case i == order-1:
			weights[i] = int16(one / max(int32(s[i])-int32(s[i-1]), 1))
		default:
			weights[i] = math.MaxInt16
			if gap := min(s[i]-s[i-1], s[i+1]-s[i]); gap > smallest {
				weights[i] = int16(one / int32(gap))
			}
		}
		largest = max(largest, weights[i])
	}
	shift := 14 - celp.Log2(int32(largest))
	for i, mean := range &meanSpectrum {
		weights[i] <<= shift
		s[i] -= mean + int16(((int32(last[i])-int32(mean))*12288+1<<14)>>15)
	}
	selectEntry(&f.spectrumCode[0], s[:3], weights[:3], len(spectrumLow), func(i int) []int16 { return spectrumLow[i][:] })
	selectEntry(&f.spectrumCode[1], s[3:6], weights[3:6], len(spectrumMiddle), func(i int) []int16 { return spectrumMiddle[i][:] })
	selectEntry(&f.spectrumCode[2], s[6:], weights[6:], len(spectrumHigh), func(i int) []int16 { return spectrumHigh[i][:] })
}

// selectEntry finds the best entry of a table. If all entries are bad, the code does not change.
//
// Parameters:
//   - code: the index of the entry.
//   - target: the numbers that the encoder needs.
//   - weights: the importance of each number.
//   - count: the number of entries.
//   - entry: the function that returns an entry.
func selectEntry(code *uint8, target, weights []int16, count int, entry func(int) []int16) {
	best := int32(-1)
	for i := range count {
		var weighted [4]int16
		e := entry(i)
		for j, v := range e {
			weighted[j] = scaleDown(weights[j], v)
		}
		if score := dot(target, weighted[:])*2 - dot(e, weighted[:]); score > best {
			best, *code = score, uint8(i)
		}
	}
}

// predict returns the sum of the products of the coefficients and the samples before one position.
//
// Parameters:
//   - s: the coefficients.
//   - samples: the last samples. The newest one is at the end.
func (s *spectrum) predict(samples *spectrum) (sum int64) {
	for i, c := range s {
		sum += int64(int32(c) * int32(samples[order-1-i]))
	}
	return sum
}

// weighting is the filter that hides the noise of the codec below the voice.
type weighting struct{ zeros, poles spectrum }

// newWeighting makes the filter from that of the voice.
//
// Parameters:
//   - voice: the coefficients.
func newWeighting(voice *spectrum) (w weighting) {
	for i, v := range voice {
		w.zeros[i], w.poles[i] = scaleDown(v, weightZeros[i]), scaleDown(v, weightPoles[i])
	}
	return w
}

// apply filters a subframe.
//
// Parameters:
//   - dst: the last samples of the result, and then the space for the subframe.
//   - src: the samples before the subframe, and then the subframe.
func (w *weighting) apply(dst, src []int16) {
	for i := range subframe {
		sum := w.poles.predict((*spectrum)(dst[i:])) - w.zeros.predict((*spectrum)(src[i:]))
		dst[i+order] = high(int64(src[i+order])<<16 + sum<<3)
	}
}

// filterState has the last samples of the two parts of a [subframeFilter].
type filterState struct{ voice, weighted spectrum }

// subframeFilter has all filters of a subframe.
type subframeFilter struct {
	voice spectrum // The filter of the decoder.
	weighting
	shaper shaper
}

// apply calculates the sound of an excitation, with the filter for the ear. It does not use the shaper.
//
// Parameters:
//   - dst: the result.
//   - src: the excitation.
//   - state: the samples from before. The function changes them.
//   - shift: the result has this number of bits more.
func (f *subframeFilter) apply(dst, src *[subframe]int16, state *filterState, shift int) {
	var voice, weighted [order + subframe]int16
	copy(voice[:], state.voice[:])
	copy(weighted[:], state.weighted[:])
	for i, v := range src {
		past := (*spectrum)(voice[i:])
		sum := int64(v)<<15 - f.voice.predict(past)<<3
		voice[i+order] = high(sum)
		sum = (sum - f.zeros.predict(past)<<3) << shift
		dst[i] = high(sum + f.poles.predict((*spectrum)(weighted[i:]))<<3)
		weighted[i+order] = dst[i]
	}
	copy(state.voice[:], voice[subframe:])
	copy(state.weighted[:], weighted[subframe:])
}

// shaper hides the noise between the harmonics of the voice.
type shaper struct {
	lag  int
	gain int32
}

// newShaper calculates the filter for a subframe.
//
// Parameters:
//   - signal: the samples after the filter for the ear.
//   - at: the position of the subframe.
//   - lag: the approximate lag.
func newShaper(signal []int16, at, lag int) shaper {
	const around, full = 3, 0x2800
	block := signal[at : at+subframe]
	var energies, similarities [2*around + 1]int32
	total := int32(celp.DotInt16(block, block))
	largest := total
	for i := range energies {
		past := signal[at-lag+around-i:][:subframe]
		energies[i], similarities[i] = int32(celp.DotInt16(past, past)), int32(celp.DotInt16(block, past))
		largest = max(largest, energies[i], similarities[i], -similarities[i])
	}
	shift := 30 - celp.Log2(largest)
	short := func(v int32) int32 { return int32(high(int64(v << shift))) }

	best, bestScore, bestEnergy := -1, int32(1), int32(0x7fff)
	for i := range energies {
		similarity, e := short(similarities[i]), short(energies[i])
		if similarity <= 0 {
			continue
		}
		if score := (similarity*similarity + 1<<14) >> 15; score*bestEnergy-e*bestScore > 0 {
			best, bestScore, bestEnergy = i, score, e
		}
	}
	if best < 0 {
		return shaper{lag: lag}
	}
	s := shaper{lag: lag - around + best}
	limit, similarity := short(total)*bestEnergy, short(similarities[best])
	if limit>>2+limit>>3 < similarity*similarity {
		s.gain = full
		if similarity < bestEnergy {
			s.gain = (similarity<<15/bestEnergy*full + 1<<14) >> 15
		}
	}
	return s
}

// apply filters a subframe.
//
// Parameters:
//   - dst: the result.
//   - signal: the samples.
//   - at: the position of the subframe.
func (s *shaper) apply(dst, signal []int16, at int) {
	past := signal[at-s.lag:]
	for i, v := range signal[at : at+subframe] {
		dst[i] = high(int64(v)<<16 - int64(s.gain*int32(past[i])*2))
	}
}

// subtract filters a sound and subtracts it from the target.
//
// Parameters:
//   - target: the target.
//   - signal: the last samples, and then the sound.
func (s *shaper) subtract(target *[subframe]int16, signal *[longestLag + subframe]int16) {
	past := signal[longestLag-s.lag:]
	for i, v := range signal[longestLag:] {
		target[i] = high((int64(target[i])-int64(v))<<16 + int64(s.gain*int32(past[i])*2))
	}
}

// estimateLag finds the lag of the pitch for two subframes.
//
// Parameters:
//   - signal: the samples after the filter for the ear.
//   - at: the position of the subframes.
func estimateLag(signal []int16, at int) (best int) {
	const size = 2 * subframe
	block := signal[at : at+size]
	// The best score is bestScore / bestEnergy / 2^bestExponent.
	bestExponent, bestScore, bestEnergy := 32, int32(0x4000), int32(0x7fff)
	best = shortestLag
	start := at - shortestLag + 1
	total := int32(celp.DotInt16(signal[start:start+size], signal[start:]))
	for lag := shortestLag; lag <= longestLag-3; lag++ {
		start--
		first, last := int32(signal[start]), int32(signal[start+size])
		total += first*first - last*last
		score := int32(celp.DotInt16(block, signal[start:]))
		if score <= 0 {
			continue
		}
		shift := 30 - celp.Log2(score)
		score = int32(high(int64(score << shift)))
		score *= score
		more := 30 - celp.Log2(score)
		score = score << more >> 16
		energyShift := 30 - celp.Log2(total)
		exponent := 2*shift + more - energyShift
		e := int32(high(int64(total << energyShift)))
		if score >= e {
			exponent--
			score >>= 1
		}
		if exponent > bestExponent {
			continue
		}
		if exponent+1 >= bestExponent {
			other := bestScore
			if exponent+1 == bestExponent {
				other >>= 1
			}
			scaled := score * bestEnergy
			difference := scaled - e*other
			if difference <= 0 || lag-best >= shortestLag && difference <= scaled>>2 {
				continue // A long lag must be much better than a short one.
			}
		}
		best, bestExponent, bestScore, bestEnergy = lag, exponent, score, e
	}
	return best
}
