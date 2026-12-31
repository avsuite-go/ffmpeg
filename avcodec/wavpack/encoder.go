// WavPack lossless audio encoder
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

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "wavpack", LongName: "WavPack", ID: "wavpack", Type: avcodec.Audio,
			Options: []string{"compression_level", "frame_size", "joint_stereo", "optimize_mono"},
		},
		SampleFormats: []avutil.SampleFormat{
			avutil.SampleU8Planar, avutil.SampleS16Planar, avutil.SampleS32Planar, avutil.SampleFloatPlanar,
		},
		SmallLastFrame: true,
		New:            newEncoder,
	})
}

const (
	streamVersion = 0x410 // The encoder uses this version of the format.
	flagCross     = 0x20  // The prediction can use the other channel.
	flagInteger   = 0x100 // The block has a part for integers.
	flagFirst     = 0x800
	flagLast      = 0x1000
	bitCountShift = 18 // The position of the number of bits in the flags.
	rateShift     = 23 // The position of the code for the sample rate.
	headerFields  = 8  // The size of the header before the first number that belongs to the contents.
)

// encoder makes the packets of a stream. A packet has one block for one or two channels.
type encoder struct {
	audioenc.Base
	*search
	words       wordWriter
	scan        scanner
	sampleBytes int // The number of bytes in a sample.
	isFloat     bool
	findsMono   bool // The encoder examines if both channels are the same.
	wasMono     bool // Both channels were the same in the last block.
	lastSame    int  // The result of [scanner.same] for the last block.
	position    uint32
	samples     pair
	original    pair // The samples before the change of the format.
	differences pair
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	const mostChannels, smallestFrame, usualSize = 255, 128, 40000
	e := &encoder{Base: audioenc.NewBase("wavpack", frames, options)}
	channels := e.Channels()
	if channels > mostChannels {
		return nil, fmt.Errorf("%d channels are too many for WavPack", channels)
	}
	size := options.Int("frame_size", frames.FrameSize, 0, math.MaxInt32)
	switch {
	case size == 0:
		if size = frames.SampleRate; size&1 == 0 {
			size /= 2
		}
		for size*channels > maxSamples {
			size /= 2
		}
		for size*channels < usualSize {
			size *= 2
		}
	case size < smallestFrame || size > maxSamples:
		return nil, fmt.Errorf("the size of a WavPack block must be from %d to %d", smallestFrame, maxSamples)
	}
	e.Stream.FrameSize = size

	e.sampleBytes, e.isFloat = frames.SampleFormat.Size(), frames.SampleFormat == avutil.SampleFloatPlanar
	if frames.SampleFormat == avutil.SampleS32Planar && frames.BitsPerRawSample <= 24 {
		e.sampleBytes = 3
	}
	e.findsMono = options.Bool("optimize_mono", false)
	level := options.Int("compression_level", -1, math.MinInt32, math.MaxInt32)
	most := min(channels, 2)
	e.search = newSearch(level, most, size)
	e.channelChoice = options.AutoBool("joint_stereo")
	e.samples, e.original, e.differences = newPair(most, size), newPair(most, size), newPair(most, size)
	return e, nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append implements [audioenc.AppendFunc].
func (e *encoder) append(dst []byte, frame *avutil.Frame) ([]byte, error) {
	for first := 0; first < e.Channels(); first += 2 {
		samples := e.samples.slice(min(e.Channels()-first, 2), frame.Samples)
		for ch, s := range samples {
			e.load(s, frame.Data[first+ch])
		}
		dst = e.block(dst, samples, first)
	}
	e.position += uint32(frame.Samples)
	return dst, nil
}

// load reads the samples of a channel.
//
// Parameters:
//   - dst: the result. It has the bits of floating-point samples.
//   - src: the samples in the frame.
func (e *encoder) load(dst []int32, src []byte) {
	switch e.sampleBytes {
	case 1:
		for i, v := range src[:len(dst)] {
			dst[i] = int32(v) - 0x80
		}
	case 2:
		for i, v := range avutil.View[int16](src)[:len(dst)] {
			dst[i] = int32(v)
		}
	case 3:
		for i, v := range avutil.View[int32](src)[:len(dst)] {
			dst[i] = v >> 8
		}
	default:
		copy(dst, avutil.View[int32](src))
	}
}

// block writes one block.
//
// Parameters:
//   - dst: the bytes before the block.
//   - samples: the samples of one or two channels.
//   - first: the index of the first channel.
func (e *encoder) block(dst []byte, samples pair, first int) []byte {
	flags := uint32(e.sampleBytes-1) | flagCross
	if len(samples) == 1 {
		flags = uint32(e.sampleBytes-1) | flagMono
		e.words = wordWriter{}
	} else if e.findsMono {
		isMono := !samples.isZero() && slices.Equal(samples[0], samples[1])
		if isMono {
			flags = flags&^flagCross | flagFalseStereo
			samples = samples[:1]
		}
		if isMono != e.wasMono {
			e.wasMono, e.count, e.words = isMono, 0, wordWriter{}
		}
	}

	original := e.original.slice(len(samples), len(samples[0]))
	hasExtra := false
	if e.isFloat {
		flags |= flagFloat
		original.copyFrom(samples)
		hasExtra = e.scan.floats(samples)
	} else {
		if e.sampleBytes == 4 {
			original.copyFrom(samples)
		}
		hasExtra = e.scan.integers(samples, 8*e.sampleBytes-1)
		if e.scan.same()+e.scan.extraBits > 0 {
			flags |= flagInteger
		}
	}
	// The prediction of the last block is not useful for a different format.
	if e.sampleBytes == 4 {
		e.count = 0
	} else if same := e.scan.same(); same != e.lastSame {
		e.lastSame, e.count = same, 0
	}

	check := checkSamples(samples)
	if e.predict(samples) {
		flags |= flagJoint
	}
	return e.write(dst, samples, original, flags, check, first, hasExtra)
}

// checkSamples calculates the check of the samples before the prediction.
//
// Parameters:
//   - samples: the samples.
func checkSamples(samples pair) uint32 {
	check := ^uint32(0)
	if len(samples) == 1 {
		for _, v := range samples[0] {
			check = check*3 + uint32(v)
		}
		return check
	}
	for i, v := range samples[0] {
		check = check*9 + uint32(v)*3 + uint32(samples[1][i])
	}
	return check
}

// predict selects the prediction for a block and the first limits of the codes. If the encoder makes a new prediction for each
// block, it also replaces the samples by the differences. It returns true if these are for the sum and the difference of the
// channels.
//
// Parameters:
//   - samples: the samples.
func (e *encoder) predict(samples pair) (isJoint bool) {
	isNew := e.count == 0
	e.isWide = len(samples) == 1 || e.scan.bitCount >= 16
	if e.passes == 0 && !isNew {
		return false
	}
	if samples.isZero() {
		e.count, e.words.channels = 0, [2]entropy{}
		return false
	}
	result, forCodes := e.find(samples, e.scan.bitCount, isNew)
	presetJoint := e.presets[e.best].isJoint
	if e.hasSearch || isNew || len(samples) == 2 && presetJoint != e.presetJoint {
		e.words.learn(forCodes)
	}
	if len(samples) == 2 {
		e.presetJoint = presetJoint
	}
	if e.passes > 0 {
		samples.copyFrom(result)
	}
	return e.usesJoint
}

// subtract replaces the samples by the differences for the prediction of the last block. It also keeps the state for the next
// block.
//
// Parameters:
//   - samples: the samples.
//   - isJoint: the block has the sum and the difference of the channels.
func (e *encoder) subtract(samples pair, isJoint bool) pair {
	if isJoint {
		join(samples)
	}
	other := e.differences.slice(len(samples), len(samples[0]))
	for i := range e.terms[:e.count] {
		t := &e.terms[i]
		e.run(t, other, samples)
		samples, other = other, samples
	}
	return samples
}

// write writes a block.
//
// Parameters:
//   - dst: the bytes before the block.
//   - samples: the samples, or the differences if the encoder makes a new prediction for each block.
//   - original: the samples before the change of the format.
//   - flags: the flags in the header, without the fields.
//   - check: the check of the samples.
//   - first: the index of the first channel.
//   - hasExtra: the block has extra bits.
func (e *encoder) write(dst []byte, samples, original pair, flags, check uint32, first int, hasExtra bool) []byte {
	rate := slices.Index(sampleRates[:], e.Stream.SampleRate)
	if rate < 0 {
		rate = len(sampleRates)
	}
	flags |= uint32(rate)<<rateShift | uint32(e.scan.bitCount)<<bitCountShift
	if first == 0 {
		flags |= flagFirst
	}
	if first+2 >= e.Channels() {
		flags |= flagLast
	}
	order, start := binary.LittleEndian, len(dst)
	dst = append(dst, "wvpk\x00\x00\x00\x00"...)
	dst = order.AppendUint32(dst, streamVersion)
	dst = order.AppendUint32(dst, 0)
	for _, v := range []uint32{e.position, uint32(len(samples[0])), flags, check} {
		dst = order.AppendUint32(dst, v)
	}
	if layout := e.Stream.Layout; first == 0 && layout != avutil.Mono && layout != avutil.Stereo && layout.Order == "" {
		mask := uint32(0)
		if layout.Mask <= math.MaxUint32 {
			mask = uint32(layout.Mask)
		}
		dst = appendPart(dst, partChannels, order.AppendUint32([]byte{byte(layout.Channels)}, mask))
	}
	if rate == len(sampleRates) {
		size := uint32(e.Stream.SampleRate)
		dst = appendPart(dst, partSampleRate, []byte{byte(size), byte(size >> 8), byte(size >> 16)})
	}
	dst = e.appendPrediction(dst, len(samples))
	if e.isFloat {
		const usualExponent = 127
		dst = appendPart(dst, partFloat, []byte{e.scan.float.flags, e.scan.float.shift, byte(e.scan.float.largestExponent), usualExponent})
	} else if flags&flagInteger != 0 {
		dst = appendPart(dst, partInteger, []byte{
			byte(e.scan.extraBits), byte(e.scan.zeros), byte(e.scan.ones), byte(e.scan.repeated),
		})
	}

	if e.passes == 0 {
		samples = e.subtract(samples, flags&flagJoint != 0)
	}
	e.words.LittleWriter = bitio.NewLittleWriter(e.words.Bytes())
	for i := range samples[0] {
		for ch := range samples {
			e.words.sample(ch, samples[ch][i])
		}
	}
	e.words.flush()
	dst = appendLongPart(dst, partSamples, nil, e.words.Bytes())
	if hasExtra {
		w := bitio.NewLittleWriter(e.words.Bytes())
		if e.isFloat {
			e.scan.float.writeExtra(&w, original)
		} else {
			e.scan.writeExtra(&w, original)
		}
		dst = appendLongPart(dst, partExtraBits, order.AppendUint32(nil, e.scan.check), w.Bytes())
		e.words.LittleWriter = w
	}
	order.PutUint32(dst[start+4:], uint32(len(dst)-start-headerFields))
	return dst
}

// appendPrediction writes the steps of the prediction and the first limits of the codes. The encoder then continues with the
// values that the decoder gets.
//
// Parameters:
//   - dst: the bytes before.
//   - channels: the number of channels in the data.
func (e *encoder) appendPrediction(dst []byte, channels int) []byte {
	const kindOffset = 5
	var kinds, weights, history, limits []byte
	size := 0 // The size without the weights at the end that are zero.
	appendSample := func(v *int32) {
		short := shortSample(*v)
		*v = exp(short)
		history = binary.LittleEndian.AppendUint16(history, uint16(short))
	}
	for i := range e.terms[:e.count] {
		t := &e.terms[i]
		kinds = append(kinds, byte(t.kind+kindOffset)&0x1F|byte(t.delta)<<5)
		for ch := range channels {
			short := shortWeight(t.weights[ch])
			if weights = append(weights, byte(short)); short != 0 {
				size = channels * (i + 1)
			}
			t.weights[ch] = longWeight(short)
		}
		if i > 0 {
			t.history = [2][maxDistance]int32{}
			continue
		}
		count := t.kind
		switch {
		case t.kind > maxDistance:
			for ch := range channels {
				appendSample(&t.history[ch][0])
				appendSample(&t.history[ch][1])
			}
			count = 0
		case t.kind < 0:
			count = 1
		}
		for j := range count {
			for ch := range channels {
				appendSample(&t.history[ch][j])
			}
		}
	}
	for i := size / channels; i < e.count; i++ {
		e.terms[i].weights = [2]int32{} // This is important if the next block has more channels.
	}
	for ch := range channels {
		for i := range e.words.channels[ch].medians {
			median := &e.words.channels[ch].medians[i]
			short := uint16(log(uint32(*median)))
			*median = exp(int16(short))
			limits = binary.LittleEndian.AppendUint16(limits, short)
		}
	}
	dst = appendPart(dst, partTerms, kinds)
	dst = appendPart(dst, partWeights, weights[:size])
	dst = appendPart(dst, partHistory, history)
	return appendPart(dst, partEntropy, limits)
}

// appendPart writes a part of a block. The sizes in the stream are in units of 2 bytes.
//
// Parameters:
//   - dst: the bytes before.
//   - id: the type of the part.
//   - data: the contents, which have less than 512 bytes.
func appendPart(dst []byte, id byte, data []byte) []byte {
	if len(data)&1 != 0 {
		id |= partHasOddSize
	}
	dst = append(dst, id, byte((len(data)+1)/2))
	dst = append(dst, data...)
	return append(dst, make([]byte, len(data)&1)...)
}

// appendLongPart writes a part of any size. The part does not tell if its size is odd.
//
// Parameters:
//   - dst: the bytes before.
//   - id: the type of the part.
//   - header, data: the contents.
func appendLongPart(dst []byte, id byte, header, data []byte) []byte {
	size := (len(header) + len(data) + 1) / 2
	dst = append(dst, id|partHasLongSize, byte(size), byte(size>>8), byte(size>>16))
	dst = append(append(dst, header...), data...)
	return append(dst, make([]byte, len(data)&1)...)
}
