// WavPack lossless audio encoder: prediction
// Copyright (c) 2020 David Bryant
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

// Ported to Go from libavcodec/wavpackenc.c in FFmpeg 9.1.

package wavpack

// firstSamples is the number of samples from which the encoder calculates the first weights of a step.
const firstSamples = 2048

// pair has the samples of one or two channels.
type pair [][]int32

// newPair makes the memory for samples.
//
// Parameters:
//   - channels: the number of channels.
//   - samples: the number of samples in each channel.
func newPair(channels, samples int) pair {
	p := make(pair, channels)
	for ch := range p {
		p[ch] = make([]int32, samples)
	}
	return p
}

// copyFrom copies all samples.
//
// Parameters:
//   - src: the samples.
func (p pair) copyFrom(src pair) {
	for ch := range p {
		copy(p[ch], src[ch])
	}
}

// slice returns a part of the samples from the start.
//
// Parameters:
//   - channels: the number of channels.
//   - samples: the number of samples in each channel.
func (p pair) slice(channels, samples int) pair {
	result := make(pair, channels)
	for ch := range result {
		result[ch] = p[ch][:samples]
	}
	return result
}

// isZero tells if all samples are zero.
func (p pair) isZero() bool {
	for _, samples := range p {
		for _, v := range samples {
			if v != 0 {
				return false
			}
		}
	}
	return true
}

// shortWeight converts a weight to the size in the stream.
//
// Parameters:
//   - weight: the weight.
func shortWeight(weight int32) int8 {
	const limit = 1024
	weight = min(max(weight, -limit), limit)
	if weight > 0 {
		weight -= (weight + 64) >> 7
	}
	return int8((weight + 4) >> 3)
}

// shortSample converts a sample to the logarithm in the stream.
//
// Parameters:
//   - v: the sample.
func shortSample(v int32) int16 {
	if v < 0 {
		return -int16(log(uint32(-v)))
	}
	return int16(log(uint32(v)))
}

// round changes the weights and the history to the values that the decoder gets from the stream.
func (t *term) round() {
	for ch := range t.weights {
		t.weights[ch] = longWeight(shortWeight(t.weights[ch]))
		for i, v := range &t.history[ch] {
			if v != 0 {
				t.history[ch][i] = exp(shortSample(v))
			}
		}
	}
}

// reverse changes a history that comes from samples in the opposite direction. The result is the approximate history before
// these samples.
func (t *term) reverse() {
	for ch := range t.history {
		h := &t.history[ch]
		if t.kind > maxDistance {
			last := t.line(h[0], h[1])
			h[0], h[1] = last, t.line(last, h[0])
			continue
		}
		for i, j := 0, t.kind-1; i < j; i, j = i+1, j-1 {
			h[i], h[j] = h[j], h[i]
		}
	}
}

// line returns the next sample on a straight line.
//
// Parameters:
//   - last, previous: the last two samples.
func (t *term) line(last, previous int32) int32 {
	if t.kind&1 != 0 {
		return 2*last - previous
	}
	return (3*last - previous) >> 1
}

// remove subtracts the prediction from the samples. It is the opposite of [predict]. The result is the sum of all weights of each
// channel.
//
// Parameters:
//   - dst: the differences. It cannot be the same memory as src.
//   - src: the samples. There are one or two channels.
func remove[T int32 | int64](t *term, dst, src pair) (sums [2]int32) {
	if t.kind < 0 {
		return removeCross[T](t, dst, src)
	}
	for ch, s := range src {
		if t.kind > maxDistance {
			sums[ch] = removeLine[T](t, dst[ch], s, ch)
		} else {
			sums[ch] = removeDistance[T](t, dst[ch], s, ch)
		}
	}
	return sums
}

// removeDistance subtracts the prediction from the sample at a distance. The result is the sum of the weights.
//
// Parameters:
//   - dst, src: refer to [remove].
//   - ch: the index of the channel.
func removeDistance[T int32 | int64](t *term, dst, src []int32, ch int) (sum int32) {
	history := t.history[ch][:t.kind]
	weight, first := t.weights[ch], min(t.kind, len(src))
	dst = dst[:len(src)]
	for i, v := range src[:first] {
		dst[i] = v - apply[T](weight, history[i])
		weight = adapt(weight, t.delta, history[i], dst[i])
		sum += weight
	}
	next, out := src[first:], dst[first:]
	past := src[:len(next)]
	for i, v := range next {
		old := past[i]
		difference := v - apply[T](weight, old)
		weight = adapt(weight, t.delta, old, difference)
		out[i] = difference
		sum += weight
	}
	copy(history, history[first:])
	copy(history[len(history)-first:], src[len(src)-first:])
	t.weights[ch] = weight
	return sum
}

// removeLine subtracts the prediction from a straight line. The result is the sum of the weights.
//
// Parameters: refer to [removeDistance].
func removeLine[T int32 | int64](t *term, dst, src []int32, ch int) (sum int32) {
	last, previous := t.history[ch][0], t.history[ch][1]
	weight, isFull := t.weights[ch], t.kind&1 != 0
	dst = dst[:len(src)]
	for i, v := range src {
		var old int32
		if isFull {
			old = 2*last - previous
		} else {
			old = (3*last - previous) >> 1
		}
		difference := v - apply[T](weight, old)
		weight = adapt(weight, t.delta, old, difference)
		dst[i], last, previous = difference, v, last
		sum += weight
	}
	t.history[ch][0], t.history[ch][1], t.weights[ch] = last, previous, weight
	return sum
}

// removeCross subtracts the prediction from the other channel. The result is the sum of the weights of each channel.
//
// Parameters: refer to [remove].
func removeCross[T int32 | int64](t *term, dst, src pair) (sums [2]int32) {
	left, right := src[0], src[1][:len(src[0])]
	outLeft, outRight := dst[0][:len(left)], dst[1][:len(left)]
	a, b := t.weights[0], t.weights[1]
	lastRight, lastLeft := t.history[0][0], t.history[1][0]
	for i, l := range left {
		r := right[i]
		// These are the samples for the prediction of the left and of the right channel.
		forLeft, forRight := lastRight, lastLeft
		switch t.kind {
		case -1:
			forRight = l
		case -2:
			forLeft = r
		}
		newLeft, newRight := l-apply[T](a, forLeft), r-apply[T](b, forRight)
		a = adaptLimited(a, t.delta, forLeft, newLeft)
		b = adaptLimited(b, t.delta, forRight, newRight)
		outLeft[i], outRight[i] = newLeft, newRight
		sums[0] += a
		sums[1] += b
		lastLeft, lastRight = l, r
	}
	// The stream has only the samples that the decoder needs.
	if t.kind != -2 {
		t.history[0][0] = lastRight
	}
	if t.kind != -1 {
		t.history[1][0] = lastLeft
	}
	t.weights = [2]int32{a, b}
	return sums
}

// predictor calculates the steps of a prediction.
type predictor struct {
	isWide   bool // The samples have more than 16 bits, or there is only one channel.
	reversed pair // The first samples in the opposite direction.
	unused   pair
}

// remove rounds the weights and the history of a step, and subtracts its prediction. Refer to the function remove.
//
// Parameters:
//   - t: the step.
//   - dst, src: refer to the function remove.
func (p *predictor) remove(t *term, dst, src pair) (sums [2]int32) {
	t.round()
	return p.run(t, dst, src)
}

// run subtracts the prediction of a step whose weights and history are already round.
//
// Parameters: refer to the function remove.
func (p *predictor) run(t *term, dst, src pair) (sums [2]int32) {
	if p.isWide {
		return remove[int64](t, dst, src)
	}
	return remove[int32](t, dst, src)
}

// learn calculates the first weights and the history of a step from the first samples.
//
// Parameters:
//   - t: the step.
//   - src: the samples.
//   - isFirst: the step is the first one. The stream has the history only for this step.
func (p *predictor) learn(t *term, src pair, isFirst bool) {
	count := min(firstSamples, len(src[0]))
	in, out := p.reversed.slice(len(src), count), p.unused.slice(len(src), count)
	for ch, samples := range src {
		for i, v := range samples[:count] {
			in[ch][count-1-i] = v
		}
	}
	t.round()
	remove[int64](t, out, in)
	if isFirst {
		t.reverse()
	} else {
		t.history = [2][maxDistance]int32{}
	}
}
