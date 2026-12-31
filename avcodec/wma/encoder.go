// Windows Media Audio encoder
// Copyright (c) 2007 Michael Niedermayer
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

// Ported to Go from libavcodec/wmaenc.c in FFmpeg 9.1.

package wma

import (
	"errors"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/aac"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/tx"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/kernels/ffmpeg/audiodsp"
)

func init() {
	for version, name := range map[int]string{1: "Windows Media Audio 1", 2: "Windows Media Audio 2"} {
		id := avcodec.ID([]string{"wmav1", "wmav2"}[version-1])
		avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
			Descriptor:    avcodec.Descriptor{Name: string(id), LongName: name, ID: id, Type: avcodec.Audio, Options: []string{"b"}},
			SampleFormats: []avutil.SampleFormat{avutil.SampleFloatPlanar},
			New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
				return newEncoder(id, version, frames, options)
			},
		})
	}
}

const (
	highestRate    = 48000
	lowestBitRate  = 24000
	largestGain    = 128
	flagHasCodes   = 1   // A flag in the header: the exponents have variable-length codes.
	paddingByte    = 'N' // The rest of a packet has this value.
	encodeExponent = 20  // The exponent of all bands. Thus the encoder does not use the properties of the ear.
)

// encodeScale is the factor for encodeExponent.
var encodeScale = float32(libm.Exp10(encodeExponent / 16.0))

// These errors stop the encoder.
var (
	errInput   = errors.New("the WMA encoder cannot use samples that are not numbers")
	errBitRate = errors.New("the bit rate is too low for these samples")
)

// encoder makes the packets of a stream. Each packet has one frame with one block, and all packets have the same size.
type encoder struct {
	audioenc.Base
	*layout
	transform    *tx.Transform[float32]
	last         [maxChannels][largestBlock]float32 // The samples of the last frame, after the window.
	coefficients [maxChannels][largestBlock]float32
	values       [maxChannels][largestBlock]int32 // The coefficients in the packet.
	samples      [2 * largestBlock]float32
	writer       bitio.Writer // The last block that the encoder tried.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - id: the codec.
//   - version: 1 or 2.
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(id avcodec.ID, version int, frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{Base: audioenc.NewBase(id, frames, options)}
	rate, bitRate := frames.SampleRate, e.Stream.BitRate
	switch {
	case e.Channels() > maxChannels:
		return nil, errors.New("the WMA encoder permits one or two channels")
	case rate > highestRate:
		return nil, errors.New("the WMA encoder permits a sample rate of 48000 Hz or less")
	case bitRate < lowestBitRate:
		return nil, errors.New("the WMA encoder needs a bit rate of 24000 bit/s or more")
	}
	var err error
	if e.layout, err = newLayout(version, rate, e.Channels(), bitRate, flagHasCodes, true, false); err != nil {
		return nil, err
	}
	block := 1 << e.frameBits
	if e.transform, err = tx.New[float32](tx.MDCT, block, false, 1, 0); err != nil {
		return nil, err
	}
	if version == 1 {
		e.Stream.Extradata = []byte{0, 0, flagHasCodes, 0}
	} else {
		e.Stream.Extradata = []byte{0, 0, 0, 0, flagHasCodes, 0, 0, 0, 0, 0}
	}
	e.Stream.BlockAlign = int(min(bitRate*int64(block)/int64(rate*8), largestSuperframe))
	e.Stream.FrameSize, e.Stream.InitialPadding = block, block
	return e, nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if frame == nil {
		return nil
	}
	return e.Send(frame, emit, e.append, func(p *avcodec.Packet) { p.SetAudioTimes(frame, e.Stream.InitialPadding) })
}

// append implements [audioenc.AppendFunc]. It searches for the smallest gain for which the block is not too large.
func (e *encoder) append(dst []byte, frame *avutil.Frame) ([]byte, error) {
	if !e.transformFrame(frame) {
		return nil, errInput
	}
	gain, isGood := largestGain, false
	for step := largestGain / 2; step > 0; step >>= 1 {
		if isGood = e.writeBlock(gain - step); isGood {
			gain -= step
		}
	}
	// If the last block of the search was too large, make the best one again.
	for ; !isGood; gain++ {
		if gain > largestGain {
			return nil, errBitRate
		}
		isGood = e.writeBlock(gain)
	}
	dst = append(dst, e.writer.Bytes()...)
	for len(dst) < e.Stream.BlockAlign {
		dst = append(dst, paddingByte)
	}
	return dst, nil
}

// transformFrame calculates the coefficients of a block. It returns false if the samples are not numbers.
//
// Parameters:
//   - frame: the samples.
func (e *encoder) transformFrame(frame *avutil.Frame) bool {
	block, window := 1<<e.frameBits, e.sizes[0].window
	scale := float32(2 * 32768 / float64(block))
	for ch := range e.Channels() {
		last := e.last[ch][:block]
		copy(e.samples[:], last)
		for i, v := range avutil.View[float32](frame.Data[ch])[:block] {
			v *= scale
			last[i] = v * window[i]
			e.samples[block+i] = v * window[block-1-i]
		}
		e.transform.Real(e.coefficients[ch][:block], e.samples[:2*block], 1)
		if v := float64(e.coefficients[ch][0]); math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	if e.Channels() == 2 {
		for ch := range e.coefficients {
			for i := range e.coefficients[ch][:block] {
				e.coefficients[ch][i] *= 0.5
			}
		}
		audiodsp.Butterfly.Best(e.coefficients[0][:block], e.coefficients[1][:block])
	}
	return true
}

// writeBlock writes the block with a gain. It returns false if the result is too large.
//
// Parameters:
//   - gain: the gain. With a larger gain, the coefficients in the packet are smaller.
func (e *encoder) writeBlock(gain int) bool {
	const longGain = 127
	size, channels := &e.sizes[0], e.Channels()
	block, count := 1<<size.bits, size.end-e.start
	divisor := encodeScale * (float32(libm.Exp10(float64(gain)*0.05)/float64(encodeScale)) * e.scaleOf(block))
	for ch := range channels {
		if !quantize(e.values[ch][:count], e.coefficients[ch][e.start:], divisor) {
			return false
		}
	}

	w := bitio.NewWriter(e.writer.Bytes())
	defer func() { e.writer = w }()
	if channels == 2 {
		w.Flag(true) // The channels are the sum and the difference.
	}
	for range channels {
		w.Flag(true) // The channel has data.
	}
	rest := gain - 1
	for ; rest >= longGain; rest -= longGain {
		w.Bits(7, longGain)
	}
	w.Bits(7, uint32(rest))
	if e.hasNoise {
		for range channels * len(size.highBands) {
			w.Flag(false)
		}
	}
	for range channels {
		e.writeExponents(&w, size)
	}
	for ch := range channels {
		if !e.books[ch].write(&w, e.values[ch][:count], gainBits(gain), e.frameBits) {
			return false
		}
		if e.version == 1 && channels == 2 {
			w.Align()
		}
	}
	return (w.Len()+7)/8 <= e.Stream.BlockAlign
}

// writeExponents writes the exponents of a channel, which are the same for all bands.
//
// Parameters:
//   - w: the writer.
//   - size: the parameters for the size of the block.
func (e *encoder) writeExponents(w *bitio.Writer, size *blockSize) {
	last, position := firstVersion2, 0
	for i, width := range size.bands {
		if position >= 1<<size.bits {
			break
		}
		if i == 0 && e.version == 1 {
			w.Bits(5, encodeExponent-smallestVersion1)
		} else {
			aac.WriteScale(w, encodeExponent-last)
		}
		last = encodeExponent
		position += width
	}
}

// quantize divides coefficients and rounds the results. It returns false if a result is too large.
//
// Parameters:
//   - dst: the results.
//   - src: the coefficients.
//   - divisor: the divisor.
func quantize(dst []int32, src []float32, divisor float32) bool {
	for i, v := range src[:len(dst)] {
		v /= divisor
		if v < math.MinInt16 || v > math.MaxInt16 {
			return false
		}
		dst[i] = int32(math.RoundToEven(float64(v)))
	}
	return true
}
