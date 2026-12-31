// Bluetooth low-complexity, subband codec (SBC)
// Copyright (c) 2017 Aurelien Jacobs <aurel@gnuage.org>
// Copyright (c) 2012-2013 Intel Corporation
// Copyright (c) 2008-2010 Nokia Corporation
// Copyright (c) 2004-2010 Marcel Holtmann <marcel@holtmann.org>
// Copyright (c) 2004-2005 Henryk Ploetz <henryk@ploetzli.ch>
// Copyright (c) 2005-2008 Brad Midgley <bmidgley@xmission.com>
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

// Ported to Go from libavcodec/sbcenc.c, libavcodec/sbcdsp.c and libavcodec/sbcdsp_data.c in FFmpeg 9.1.

package sbc

import (
	"errors"
	"math"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// speechProfile is the number of the profile mSBC.
const speechProfile = 1

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "sbc", LongName: "SBC (low-complexity subband codec)", ID: "sbc", Type: avcodec.Audio,
			Options: []string{"b", "q", "global_quality", "sbc_delay", "msbc", "profile"},
		},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS16},
		SampleRates:   sampleRates[:], Layouts: []avutil.ChannelLayout{avutil.Mono, avutil.Stereo},
		SmallLastFrame: true,
		New:            newEncoder,
	})
}

// encoder is the encoder for SBC.
type encoder struct {
	audioenc.Base
	header
	isSpeech bool // The variant mSBC.
	scales   [2][maxBands]int
	samples  [maxBlocks][2][maxBands]int32
	filters  [2]analysis
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	e := &encoder{Base: audioenc.NewBase("sbc", frames, options)}
	e.isSpeech = options.Bool("msbc", false)
	if options.NamedInt("profile", 0, math.MinInt32, math.MaxInt32, map[string]int{"msbc": speechProfile}) == speechProfile {
		e.isSpeech = true
	}
	quality := avcodec.ReadQuality(options)
	delay := options.Duration("sbc_delay", 13_000)
	switch {
	case delay < 1000 || delay > 13_000:
		return nil, errors.New("the option sbc_delay must be from 1 to 13 milliseconds")
	case !e.isSpeech:
		if err := e.selectHeader(delay, quality); err != nil {
			return nil, err
		}
	case frames.Layout.Channels != 1 || frames.SampleRate != sampleRates[0]:
		return nil, errors.New("mSBC requires one channel with a sample rate of 16 kHz")
	default:
		e.header, _ = readHeader([]byte{speechByte, 0, 0, 0})
	}
	e.Stream.FrameSize = e.bands * e.blocks
	return e, nil
}

// selectHeader selects the parameters of all frames.
//
// Parameters:
//   - delay: the longest permitted delay in microseconds.
//   - quality: the bitpool, multiplied by [avcodec.QualityScale]. It is zero to use the bit rate.
func (e *encoder) selectHeader(delay int64, quality int) error {
	rate, bitRate := int64(e.Stream.SampleRate), e.Stream.BitRate
	h := header{mode: mono, channels: e.Channels(), bands: 8}
	for i, v := range sampleRates {
		if v == e.Stream.SampleRate {
			h.rate = i
		}
	}
	shortDelay, highRate := int64(3000), int64(270_000)
	jointBits := int64(0)
	if h.channels == 2 {
		h.mode, shortDelay, highRate = stereo, 4000, 420_000
		if bitRate < 180_000 || bitRate > highRate {
			h.mode = jointStereo
		}
	}
	if delay <= shortDelay || bitRate > highRate {
		h.bands = 4
	}
	if h.mode == jointStereo {
		jointBits = int64(h.bands)
	}
	// The delay of the codec in samples is (blocks + 10) * bands - 2.
	h.blocks = int(min(max((delay*rate+2)/int64(1_000_000*h.bands)-10, 4), maxBlocks)) &^ 3
	bands, blocks := int64(h.bands), int64(h.blocks)
	pool := (bitRate*bands*blocks/rate - 4*bands*int64(h.channels) - jointBits - headerBytes*8 + blocks/2) / blocks
	if quality > 0 {
		pool = int64(quality / avcodec.QualityScale)
	}
	h.bitpool = int(pool)
	if h.bitpool < 0 || h.bitpool > min(h.maxPool(), math.MaxUint8) {
		return errors.New("the bit rate or the quality is not possible for these parameters")
	}
	e.header = h
	return nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append writes a packet. If the last frame is too short, there is no packet.
//
// Parameters:
//   - dst: the memory for the packet.
//   - f: the frame.
func (e *encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	if f.Samples < e.bands*e.blocks {
		return nil, nil
	}
	samples := avutil.View[int16](f.Data[0])
	for i := range e.channels {
		filter := &e.filters[i]
		filter.add(samples[i:], e.channels, e.bands*e.blocks, e.bands)
		for block := range e.blocks {
			filter.analyze(&e.samples[block][i], (e.blocks-1-block)*e.bands, e.bands)
		}
		for band := range e.bands {
			e.scales[i][band] = e.scale(i, band)
		}
	}
	w := bitio.NewWriter(dst)
	e.writeHeader(&w)
	if e.mode == jointStereo {
		w.Bits(e.bands, e.joinChannels())
	}
	for i := range e.channels {
		for _, scale := range e.scales[i][:e.bands] {
			w.Bits(4, uint32(scale))
		}
	}
	headerBits := w.Len()
	e.writeSamples(&w)
	w.Align()
	data := w.Bytes()
	data[fixedBytes] = checksum(data, headerBits)
	return data, nil
}

// writeHeader writes the parameters of the frame and the space for the checksum.
//
// Parameters:
//   - w: the writer.
func (e *encoder) writeHeader(w *bitio.Writer) {
	if e.isSpeech {
		w.Bits(32, speechByte<<24)
		return
	}
	w.Bits(8, syncByte)
	w.Bits(2, uint32(e.rate))
	w.Bits(2, uint32(e.blocks/4-1))
	w.Bits(2, uint32(e.mode))
	w.Bits(1, 0) // The bit allocation uses the sensitivity of the ear.
	w.Bits(1, uint32(e.bands/8))
	w.Bits(16, uint32(e.bitpool)<<8)
}

// writeSamples writes the samples of the bands. It is the opposite of [decoder.readSamples].
//
// Parameters:
//   - w: the writer.
func (e *encoder) writeSamples(w *bitio.Writer) {
	sizes := e.allocate(&e.scales)
	var factors, offsets [2][maxBands]uint32
	for i := range e.channels {
		for band, n := range sizes[i][:e.bands] {
			scale := e.scales[i][band] + sampleBits
			factors[i][band], offsets[i][band] = (1<<n-1)<<(30-scale), 1<<(scale+1)
		}
	}
	for block := range e.samples[:e.blocks] {
		for i := range e.channels {
			for band, n := range sizes[i][:e.bands] {
				if n > 0 {
					v := offsets[i][band] + uint32(e.samples[block][i][band])
					w.Bits(n, uint32(uint64(factors[i][band])*uint64(v)>>32))
				}
			}
		}
	}
}

// sampleBits is the number of bits of a sample if the scale factor is zero.
const sampleBits = 15

// scaleOf returns the scale factor for some samples.
//
// Parameters:
//   - used: the bits that one or more of the samples use. Refer to [magnitude].
func scaleOf(used uint32) int { return bits.Len32(used|1<<sampleBits) - 1 - sampleBits }

// magnitude returns a number that has the same length in bits as the size of a sample. A power of two is one bit shorter.
//
// Parameters:
//   - v: the sample.
func magnitude(v int32) uint32 {
	if v == 0 {
		return 0
	}
	return uint32(max(v, -v)) - 1
}

// scale returns the scale factor of a band.
//
// Parameters:
//   - channel, band: the band.
func (e *encoder) scale(channel, band int) int {
	used := uint32(0)
	for block := range e.samples[:e.blocks] {
		used |= magnitude(e.samples[block][channel][band])
	}
	return scaleOf(used)
}

// joinChannels replaces the channels by their mean and half of their difference in each band where the scale factors become
// smaller. The highest bit of the result is for the first band.
func (e *encoder) joinChannels() (joint uint32) {
	for band := range e.bands - 1 { // The last band cannot be a joint one.
		var joined [maxBlocks][2]int32
		var used [2]uint32
		for block := range e.samples[:e.blocks] {
			left, right := e.samples[block][0][band]>>1, e.samples[block][1][band]>>1
			joined[block] = [2]int32{left + right, left - right}
			used[0] |= magnitude(left + right)
			used[1] |= magnitude(left - right)
		}
		first, second := scaleOf(used[0]), scaleOf(used[1])
		if e.scales[0][band]+e.scales[1][band] <= first+second {
			continue
		}
		joint |= 1 << (e.bands - 1 - band)
		e.scales[0][band], e.scales[1][band] = first, second
		for block := range e.samples[:e.blocks] {
			e.samples[block][0][band], e.samples[block][1][band] = joined[block][0], joined[block][1]
		}
	}
	return joint
}

// analysis makes the samples of the bands from the samples of a channel. It is the opposite of [filter].
type analysis struct {
	memory [maxBands * (maxBlocks + taps - 1)]int32 // The last samples, with the newest one first.
}

// add puts the samples of a frame into the memory.
//
// Parameters:
//   - samples: the samples. The channels alternate.
//   - channels: the number of channels.
//   - count: the number of samples in a channel.
//   - bands: the number of bands.
func (a *analysis) add(samples []int16, channels, count, bands int) {
	copy(a.memory[count:], a.memory[:(taps-1)*bands])
	for i := range count {
		a.memory[count-1-i] = int32(samples[i*channels])
	}
}

// analyze calculates one sample for each band.
//
// Parameters:
//   - out: the samples of the bands.
//   - age: the number of samples in the memory that are newer than the last one of this block.
//   - bands: the number of bands.
func (a *analysis) analyze(out *[maxBands]int32, age, bands int) {
	window, cosines := window4[:], cosines4[:]
	if bands == 8 {
		window, cosines = window8[:], cosines8[:]
	}
	past := a.memory[age:][:len(window)]
	window = window[:len(past)]
	var sums [maxBands]int32
	for i := range 2 * bands {
		// The window and the cosines have a symmetry, thus two inputs of the transform frequently have the same factors.
		index := min(i, bands-i)
		if i > bands {
			if index = min(i-bands, 2*bands-i); index == bands/2 {
				continue // The window is zero.
			}
			index += bands / 2
		}
		sum := int32(0)
		for j := i; j < len(past); j += 2 * bands {
			sum += past[j] * window[j]
		}
		sums[index] += sum
	}
	inputs := sums[:bands]
	for i := range inputs {
		inputs[i] = (inputs[i] + 1<<15) >> 16
	}
	for i := range out[:bands] {
		out[i] = product(cosines[i*bands:][:bands], inputs)
	}
}
