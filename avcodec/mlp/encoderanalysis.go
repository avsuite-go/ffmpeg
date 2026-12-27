// MLP encoder
// Copyright (c) 2008 Ramiro Polla
// Copyright (c) 2016-2019 Jai Luthra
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

// Ported to Go from libavcodec/mlpenc.c in FFmpeg 9.1.

package mlp

import (
	"math"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/lpcdsp"
)

// encoderChannel has the samples of a channel in a group, and the parameters that the encoder selects for them.
type encoderChannel struct {
	samples  []int32
	residual []int32 // The values in the stream, without the bits that are always zero.
	check    uint32  // The exclusive or of all samples.
	largest  int32   // The largest absolute value of a sample.

	outputShift int // The number of low bits that are zero in all samples of the input.
	mostStep    int // The largest value for step.
	step        int // The number of low bits that are zero in the residual, and that a decoder makes zero after the matrix.
	filter      encoderFilter
	choices     [mostInterval + 1][codebookCount]coding // The codes to select from for each block.
	codings     [mostInterval + 1]coding
}

// allocate gets the memory for the samples.
//
// Parameters:
//   - count: the largest number of samples in a group.
func (c *encoderChannel) allocate(count int) {
	c.samples, c.residual = make([]int32, count), make([]int32, count)
}

// start prepares the channel for a new group.
func (c *encoderChannel) start() { c.check, c.largest = 0, 0 }

// add copies the samples of a frame and converts them to 24 bits. Zeros fill an incomplete frame.
//
// Parameters:
//   - frame: the frame.
//   - index: the index of the channel.
//   - start: the position of the first sample in the group.
//   - size: the number of samples in a complete frame.
func (c *encoderChannel) add(frame *avutil.Frame, index, start, size int) {
	dst := c.samples[start:][:size]
	clear(dst[frame.Samples:])
	dst = dst[:frame.Samples]
	if frame.SampleFormat == avutil.SampleS16Planar {
		for i, v := range avutil.View[int16](frame.Data[index])[:len(dst)] {
			dst[i] = int32(v) << 8
		}
	} else {
		for i, v := range avutil.View[int32](frame.Data[index])[:len(dst)] {
			dst[i] = v >> 8
		}
	}
	for _, v := range dst {
		c.check ^= uint32(v) & 0xFFFFFF
		c.largest = max(c.largest, v, -v)
	}
}

// commonZeros returns the number of low bits that are zero in all samples. The result is zero if all samples are zero.
//
// Parameters:
//   - samples: the samples.
//   - most: the largest result.
func commonZeros(samples []int32, most int) int {
	mask := int32(0)
	for _, v := range samples {
		mask |= v
	}
	if mask == 0 {
		return 0
	}
	return min(bits.TrailingZeros32(uint32(mask)), most)
}

// removeZeros shifts the samples to the right, if their low bits are zero.
//
// Parameters:
//   - count: the number of samples.
func (c *encoderChannel) removeZeros(count int) {
	const mostShift, mostStep = 7, 15
	samples := c.samples[:count]
	c.mostStep = mostStep
	if c.outputShift = commonZeros(samples, mostShift); c.outputShift == 0 {
		return
	}
	for i := range samples {
		samples[i] >>= c.outputShift
	}
}

// signedBits returns the number of bits for a signed number. The result can be one bit too large, as in FFmpeg.
//
// Parameters:
//   - v: the number.
func signedBits(v int32) int {
	if v == 0 {
		return 1
	}
	return bits.Len32(uint32(max(v, -v))) + 1
}

// encoderFilter is the filter that predicts the samples of a channel.
type encoderFilter struct {
	factors   []int32 // The first one is for the newest sample.
	shift     int     // The number of fractional bits of the factors.
	size      int     // The number of bits of a factor in the stream.
	sizeShift int     // The number of low bits of the factors that are zero, and not in the stream.
}

// set finds the smallest size for the factors of the filter.
//
// Parameters:
//   - factors: the factors.
//   - shift: the number of fractional bits.
func (f *encoderFilter) set(factors []int32, shift int) {
	const mostShift, mostBits = 7, 16
	size := 0
	for _, v := range factors {
		size = max(size, signedBits(v))
	}
	zeros := commonZeros(factors, mostShift)
	f.factors, f.shift = append(f.factors[:0], factors...), shift
	f.size = max(size-zeros, 1)
	f.sizeShift = min(zeros, mostBits-f.size)
}

// predict finds a filter and calculates the residual. The samples of the first block stay as they are.
//
// Parameters:
//   - e: the encoder.
//   - count: the number of samples.
func (c *encoderChannel) predict(e *encoder, count int) {
	samples, residual := c.samples[:count], c.residual[:count]
	c.step = commonZeros(samples, c.mostStep)
	order := e.analyzer.Analyze(samples, &e.prediction, &e.filters)
	c.filter.set(e.filters.Values[order-1][:order], e.filters.Shift[order-1])

	// A decoder removes the low bits of the prediction. The result is the same if the filter operates without these bits.
	if c.step > 0 {
		for i := range samples {
			samples[i] >>= c.step
		}
	}
	copy(residual, samples[:firstBlock])
	// The filter copies the samples at its start. They are the last ones of the first block.
	lpcdsp.Subtract32.Best(residual[firstBlock-order:], samples[firstBlock-order:], c.filter.factors, c.filter.shift)
}

// encoderMatrix replaces one of two channels by its difference from the other channel.
type encoderMatrix struct {
	count      int // Zero if the channels stay as they are, or one.
	output     int // The channel to replace.
	factors    [2]int32
	fraction   int     // The number of fractional bits of the factors in the stream.
	hasLowBits bool    // The stream contains the lowest bit of each sample.
	lowBits    []uint8 // These bits correct the rounding of the decoder.
}

// join selects the factors and changes the samples of one channel.
//
// Parameters:
//   - channels: the two channels.
//   - count: the number of samples.
//   - precision: the number of fractional bits of the factors.
func (m *encoderMatrix) join(channels []encoderChannel, count, precision int) {
	m.count = 0
	factor, output := matrixFactor(channels[0].samples[:count], channels[1].samples[:count], precision)
	if output < 0 {
		return
	}
	const one = 1 << fractionBits
	m.count, m.output = 1, output
	m.factors = [2]int32{factor, factor}
	m.factors[output] = one
	m.fraction = fractionBits - commonZeros(m.factors[:], fractionBits)

	target, other := channels[output].samples[:count], channels[1-output].samples[:count]
	// A decoder must not remove bits of the original samples, and the lowest bit is not sufficient to correct more than one bit. FFmpeg
	// does not have this limit, thus some of its streams with two channels are not lossless.
	mostStep := &channels[output].mostStep
	*mostStep = commonZeros(target, *mostStep)
	m.lowBits, m.hasLowBits = slices.Grow(m.lowBits[:0], len(target))[:len(target)], false
	for i, v := range target {
		product := int64(other[i]) * int64(factor)
		changed := int32((int64(v)<<fractionBits - product) >> fractionBits)
		target[i] = changed
		m.lowBits[i] = 0
		if restored := int32((int64(changed)<<fractionBits + product) >> fractionBits); restored != v {
			m.lowBits[i], m.hasLowBits = 1, true
			*mostStep = 0
		}
	}
}

// matrixFactor selects the factor for the decoder and the channel to replace. The channel is -1 if a matrix does not help.
//
// Parameters:
//   - first, second: the samples of the two channels.
//   - precision: the number of fractional bits of the factor.
func matrixFactor(first, second []int32, precision int) (factor int32, output int) {
	type statistics struct {
		low, high int32
		sum, size int64 // size is the sum of the absolute values.
	}
	a := statistics{low: math.MaxInt32, high: math.MinInt32}
	b := a
	add := func(s *statistics, v int32) {
		s.low, s.high = min(s.low, v), max(s.high, v)
		s.sum += int64(v)
		s.size += int64(max(v, -v))
	}
	var sums, differences int64
	for i, v := range first {
		w := second[i]
		add(&a, v)
		add(&b, w)
		sums += int64(max(v+w, -v-w))
		differences += int64(max(v-w, w-v))
	}
	sums -= max(a.sum+b.sum, -a.sum-b.sum)
	differences -= max(a.sum-b.sum, b.sum-a.sum)
	rangeA, rangeB := int64(a.high)-int64(a.low), int64(b.high)-int64(b.low)
	if sums == 0 && differences == 0 || rangeA == 0 || rangeB == 0 || rangeA+rangeB >= 1<<24 {
		return 0, -1
	}
	unused := fractionBits - precision
	factor = int32(min(rangeA, rangeB)<<fractionBits/max(rangeA, rangeB)) >> unused << unused
	if differences > sums {
		factor = -factor
	}
	if a.size < b.size {
		return factor, 1
	}
	return factor, 0
}
