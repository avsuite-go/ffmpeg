// ALAC (Apple Lossless Audio Codec) encoder
// Copyright (c) 2008  Jaikrishnan Menon <realityman@gmx.net>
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

// Ported to Go from libavcodec/alacenc.c in FFmpeg 9.1.

package alac

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/lpc"
)

func init() {
	d := &avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "alac", LongName: "ALAC (Apple Lossless Audio Codec)", ID: avcodec.ALAC, Type: avcodec.Audio,
			Options: []string{"compression_level", "min_prediction_order", "max_prediction_order"},
		},
		SampleFormats:  []avutil.SampleFormat{avutil.SampleS32Planar, avutil.SampleS16Planar},
		SmallLastFrame: true,
		New:            newEncoder,
	}
	for _, name := range layouts {
		layout, _ := avutil.ParseLayout(name) // The names are correct.
		d.Layouts = append(d.Layouts, layout)
	}
	avcodec.RegisterEncoder(d)
}

// These are the constant parameters of the encoder.
const (
	frameSize     = 4096
	historyFactor = 40
	firstHistory  = 10
	largestRice   = 14
	riceFactor    = 4  // Multiplied by a fourth of historyFactor.
	mostWeights   = 30 // The largest number of weights.
)

// These are the values of the option compression_level.
const (
	levelRaw   = iota // Do not compress the samples.
	levelFixed        // Start with constant weights.
	levelBest         // Calculate the first weights for each frame.
)

// encoder converts frames to packets.
type encoder struct {
	parameters avcodec.Parameters
	level      int
	settings   lpc.Settings
	sampleSize int   // The number of bits in a sample.
	planes     []int // The channel in the frame for each channel of a packet.
	writer     bitio.Writer

	isRaw    bool // Do not compress the present packet.
	samples  [2][]int32
	low      [2][]int32 // The low bits, which the packet contains without compression.
	residual []int32
	analyzer lpc.Analyzer
	filters  lpc.Coefficients
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	level := options.Int("compression_level", -1, math.MinInt32, math.MaxInt32)
	least := options.Int("min_prediction_order", 4, lpc.MinOrder, mostWeights)
	most := options.Int("max_prediction_order", 6, lpc.MinOrder, mostWeights)
	bitRate := options.Int("b", 128_000, 0, math.MaxInt64) // It has no effect, but some formats contain it.
	if err := options.Err(); err != nil {
		return nil, err
	}
	if most < least {
		return nil, fmt.Errorf("invalid prediction orders: min=%d max=%d", least, most)
	}
	channels := frames.Layout.Channels
	if channels < 1 || channels > maxChannels {
		return nil, fmt.Errorf("%d channels: %w", channels, avutil.ErrUnsupported)
	}
	e := &encoder{
		parameters: *frames, level: min(max(level, levelRaw), levelBest), sampleSize: 16, planes: channelOffsets[channels-1][:channels],
		// A decoder cannot read a packet with a shift of zero. FFmpeg permits it, but only unusual options can give such a packet.
		settings: lpc.Settings{Type: lpc.Levinson, Search: lpc.Estimate, MinOrder: least, MaxOrder: most, Precision: 9, MinShift: 1, MaxShift: 9, ZeroShift: 1},
	}
	if level == -1 { // The default.
		e.level = levelBest
	}
	if frames.SampleFormat == avutil.SampleS32Planar {
		e.sampleSize = 24
	}
	p := &e.parameters
	p.ID, p.Tag, p.FrameSize, p.BitsPerRawSample, p.BitRate = avcodec.ALAC, 0, frameSize, e.sampleSize, int64(bitRate)
	p.Extradata = e.header()
	return e, nil
}

// header returns the global header. Refer to [newDecoder].
func (e *encoder) header() []byte {
	channels, rate := len(e.planes), e.parameters.SampleRate
	h := make([]byte, headerSize)
	binary.BigEndian.PutUint32(h, headerSize)
	copy(h[4:], "alac")
	binary.BigEndian.PutUint32(h[12:], frameSize)
	h[17], h[21] = byte(e.sampleSize), byte(channels)
	if e.level != levelRaw {
		h[18], h[19], h[20] = historyFactor, firstHistory, largestRice
	}
	binary.BigEndian.PutUint32(h[24:], uint32(e.largestPacket(frameSize)))
	binary.BigEndian.PutUint32(h[28:], uint32(rate*channels*e.sampleSize))
	binary.BigEndian.PutUint32(h[32:], uint32(rate))
	return h
}

// largestPacket returns the size in bytes of a packet with one element that has no compression.
//
// Parameters:
//   - count: the number of samples in each channel.
func (e *encoder) largestPacket(count int) int {
	size := 23 + 3 + len(e.planes)*e.sampleSize*count
	if count < frameSize {
		size += 32
	}
	return (size + 7) / 8
}

// Parameters returns the format of the packets.
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		return nil
	}
	e.isRaw = e.level == levelRaw
	data := e.encode(frame)
	if len(data) > e.largestPacket(frame.Samples) {
		e.isRaw = true
		data = e.encode(frame)
	}
	var packet avcodec.Packet
	defer packet.Release()
	packet.Allocate(len(data))
	copy(packet.Data, data)
	packet.SetAudioTimes(frame, 0)
	return emit(&packet)
}

// encode writes all elements of a packet. The result is valid until the next call.
//
// Parameters:
//   - frame: the samples.
func (e *encoder) encode(frame *avutil.Frame) []byte {
	e.writer.Truncate(0)
	var numbers [2]uint32 // The number of elements with one channel and with two channels.
	for planes := e.planes; len(planes) > 0; {
		count := 1
		if len(planes) > 1 && planes[1] == planes[0]+1 {
			count = 2
		}
		e.writeElement(frame, planes[:count], numbers[count-1])
		numbers[count-1]++
		planes = planes[count:]
	}
	e.writer.Bits(3, elementEnd)
	return e.writer.Bytes()
}

// writeElement writes one or two channels.
//
// Parameters:
//   - frame: the samples.
//   - planes: the numbers of the channels in the frame.
//   - number: the number of elements before this one that have the same type.
func (e *encoder) writeElement(frame *avutil.Frame, planes []int, number uint32) {
	const single, pair = 0, elementPair
	for i, plane := range planes {
		e.samples[i], e.low[i] = resize(e.samples[i], frame.Samples), resize(e.low[i], frame.Samples)
		if e.sampleSize == 16 {
			for x, v := range avutil.View[int16](frame.Data[plane])[:frame.Samples] {
				e.samples[i][x] = int32(v)
			}
		} else {
			for x, v := range avutil.View[int32](frame.Data[plane])[:frame.Samples] {
				e.samples[i][x] = v >> 8
			}
		}
	}

	w, extra := &e.writer, 0
	if !e.isRaw {
		extra = e.sampleSize - 16
	}
	w.Bits(3, uint32(single+(len(planes)-1)*pair))
	w.Bits(4, number)
	w.Bits(12, 0)
	w.Flag(frame.Samples < frameSize)
	w.Bits(2, uint32(extra/8))
	w.Flag(e.isRaw)
	if frame.Samples < frameSize {
		w.Bits(32, uint32(frame.Samples))
	}
	if samples := e.samples[:len(planes)]; e.isRaw {
		interleave(w, samples, e.sampleSize)
	} else {
		e.writeCompressed(samples, extra)
	}
}

// interleave writes the first number of each channel, then the second number of each channel, and so on.
//
// Parameters:
//   - w: gets the numbers.
//   - channels: the numbers.
//   - size: the number of bits in each of them.
func interleave(w *bitio.Writer, channels [][]int32, size int) {
	for i := range channels[0] {
		for _, samples := range channels {
			w.Bits(size, uint32(samples[i]))
		}
	}
}

// writeCompressed writes the channels of an element with a prediction. Refer to [decoder.decodeCompressed].
//
// Parameters:
//   - samples: the samples of each channel. The function changes them.
//   - extra: the number of low bits that are not a part of the prediction.
func (e *encoder) writeCompressed(samples [][]int32, extra int) {
	w := &e.writer
	if extra > 0 {
		for ch, list := range samples {
			for i, v := range list {
				e.low[ch][i], list[i] = v&(1<<extra-1), v>>extra
			}
		}
	}
	var mix mixing
	if len(samples) == 2 {
		mix = selectMixing(samples[0], samples[1])
		mix.apply(samples[0], samples[1])
	}
	w.Bits(8, mix.shift)
	w.Bits(8, mix.weight)

	var predictors [2]predictor
	for ch, list := range samples {
		p := &predictors[ch]
		e.selectWeights(p, list)
		w.Bits(4, 0) // The usual type of prediction.
		w.Bits(4, uint32(p.shift))
		w.Bits(3, riceFactor)
		w.Bits(5, uint32(len(p.weights)))
		for i := len(p.weights) - 1; i >= 0; i-- {
			w.Bits(16, uint32(p.weights[i]))
		}
	}
	if extra > 0 {
		interleave(w, e.low[:len(samples)], extra)
	}
	size := e.sampleSize - extra + len(samples) - 1
	for ch, list := range samples {
		e.residual = resize(e.residual, len(list))
		predictors[ch].subtract(list, e.residual, size)
		writeResidual(w, e.residual, size)
	}
}

// mixing tells how the two channels of an element replace the left and the right channel. If the weight is not zero, the second one
// has the difference between them.
type mixing struct{ shift, weight uint32 }

// These are the values of [mixing].
var (
	separate  = mixing{}
	leftSide  = mixing{shift: 0, weight: 1}  // The first channel is the left one.
	rightSide = mixing{shift: 31, weight: 1} // The first channel is the right one.
	average   = mixing{shift: 1, weight: 1}  // The first channel is the average.
)

// selectMixing estimates which channels need the smallest number of bits.
//
// Parameters:
//   - left, right: the channels.
func selectMixing(left, right []int32) mixing {
	var sumLeft, sumRight, sumMiddle, sumSide uint64 // The absolute errors of a simple prediction.
	magnitude := func(v int32) uint64 { return uint64(max(v, -v)) }
	for i := 2; i < len(left); i++ {
		l := left[i] - 2*left[i-1] + left[i-2]
		r := right[i] - 2*right[i-1] + right[i-2]
		sumLeft += magnitude(l)
		sumRight += magnitude(r)
		sumMiddle += magnitude((l + r) >> 1)
		sumSide += magnitude(l - r)
	}
	best, least := separate, sumLeft+sumRight
	for _, c := range []struct {
		mixing
		score uint64
	}{{leftSide, sumLeft + sumSide}, {rightSide, sumRight + sumSide}, {average, sumMiddle + sumSide}} {
		if c.score < least {
			best, least = c.mixing, c.score
		}
	}
	return best
}

// apply replaces the channels.
//
// Parameters:
//   - left, right: the channels.
func (m mixing) apply(left, right []int32) {
	if m == separate {
		return
	}
	for i, l := range left {
		side := l - right[i]
		// This is the opposite of the calculation in [decoder.decodeCompressed].
		left[i], right[i] = right[i]+side*int32(m.weight)>>m.shift, side
	}
}

// selectWeights selects the first weights for a channel.
//
// Parameters:
//   - p: gets the weights.
//   - samples: the samples.
func (e *encoder) selectWeights(p *predictor, samples []int32) {
	weights := []int32{160, -190, 170, -130, 80, -25}
	p.shift = 6
	if e.level == levelBest {
		order := e.analyzer.Analyze(samples, &e.settings, &e.filters)
		weights, p.shift = e.filters.Values[order-1][:order], e.filters.Shift[order-1]
	}
	p.weights = p.memory[:len(weights)]
	for i, v := range weights {
		p.weights[len(weights)-1-i] = v // The last weight is for the sample directly before the next one.
	}
}

// subtract calculates the differences between the samples and their predictions. It changes the weights after each sample. It is the
// opposite of [predictor.predict].
//
// Parameters:
//   - samples: the samples.
//   - residual: the function fills it.
//   - size: the number of bits in a sample.
func (p *predictor) subtract(samples, residual []int32, size int) {
	order := len(p.weights)
	residual[0] = samples[0]
	for i := 1; i < min(order+1, len(samples)); i++ {
		residual[i] = signExtend(samples[i]-samples[i-1], size)
	}
	for i := order + 1; i < len(samples); i++ {
		history := samples[i-order-1 : i]
		left := signExtend(samples[i]-p.next(history), size)
		residual[i] = left
		p.adapt(history, left)
	}
}

// writeNumber writes one Rice code. Refer to [decoder.readNumber].
//
// Parameters:
//   - w: gets the bits.
//   - v: the number.
//   - k: the parameter of the code.
//   - size: the number of bits in a number that has no Rice code.
func writeNumber(w *bitio.Writer, v uint32, k, size int) {
	const longest = 9
	divisor := uint32(1)<<k - 1
	quotient, rest := v/divisor, v%divisor
	if quotient >= longest {
		w.Bits(longest, 1<<longest-1)
		w.Bits(size, v)
		return
	}
	w.Bits(int(quotient)+1, 1<<(quotient+1)-2)
	switch {
	case k == 1:
	case rest > 0:
		w.Bits(k, rest+1)
	default:
		w.Bits(k-1, 0)
	}
}

// writeResidual writes the differences to the prediction. Refer to [decoder.readResidual].
//
// Parameters:
//   - w: gets the bits.
//   - residual: the differences.
//   - size: the number of bits in a sample.
func writeResidual(w *bitio.Writer, residual []int32, size int) {
	const factor = riceFactor * historyFactor / 4
	history, correction := uint32(firstHistory), uint32(0)
	for i := 0; i < len(residual); i++ {
		x := bitio.Zigzag(residual[i])
		writeNumber(w, x-correction, min(log2(history>>9+3), largestRice), size)
		correction = 0
		if x > math.MaxUint16 {
			history = math.MaxUint16
		} else {
			history += x*factor - history*factor>>9
		}
		if history >= 128 || i+1 == len(residual) {
			continue
		}
		// The samples are small, thus the number of zeros follows.
		k := 7 - log2(history) + int(history+16)>>6
		zeros := 0
		for i+1 < len(residual) && residual[i+1] == 0 {
			zeros++
			i++
		}
		writeNumber(w, uint32(zeros), min(k, largestRice), 16)
		correction, history = 1, 0
	}
}
