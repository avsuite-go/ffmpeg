// TTA (The Lossless True Audio) encoder
// Copyright (c) 2006 Alex Beregszaszi
// Copyright (c) 2013 James Almer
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

// Ported to Go from libavcodec/ttaenc.c and libavcodec/ttaencdsp.c in FFmpeg 9.1.

package tta

import (
	"encoding/binary"
	"errors"
	"hash/crc32"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:     avcodec.Descriptor{Name: "tta", LongName: "TTA (True Audio)", ID: "tta", Type: avcodec.Audio},
		SampleFormats:  []avutil.SampleFormat{avutil.SampleU8, avutil.SampleS16, avutil.SampleS32},
		SmallLastFrame: true,
		New:            newEncoder,
	})
}

// encoder converts frames to packets.
type encoder struct {
	audioenc.Base
	sampleSize    int // The number of bytes in a sample.
	channelStates []channel
	samples       []int32 // One sample for each channel.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	const maxRate = 0x7FFFFF
	if frames.SampleRate > maxRate {
		return nil, errors.New("sample rate too large")
	}
	e := &encoder{Base: audioenc.NewBase("tta", frames, options), sampleSize: min(frames.SampleFormat.Size(), 3)}
	e.Stream.BitsPerRawSample, e.Stream.FrameSize = 8*e.sampleSize, 256*frames.SampleRate/245
	e.channelStates = make([]channel, e.Channels())
	e.samples = make([]int32, e.Channels())
	return e, nil
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append writes a packet.
//
// Parameters:
//   - dst: the memory for the packet.
//   - f: the frame.
func (e *encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	w := bitio.NewLittleWriter(dst)
	shift, lastShift := shifts(e.sampleSize)
	for i := range e.channelStates {
		e.channelStates[i] = newChannel(shift, &[order]int32{})
	}
	channels := len(e.samples)
	for i := range f.Samples {
		e.load(f, i*channels)
		if channels > 1 {
			separateChannels(e.samples)
		}
		for ch, v := range e.samples {
			c := &e.channelStates[ch]
			rest := v - c.scaledLast(lastShift)
			c.last = v
			code := rest - c.predict(shift)
			c.remember(rest, code)
			c.write(&w, code)
		}
	}
	w.Align()
	data := w.Bytes()
	return binary.LittleEndian.AppendUint32(data, crc32.ChecksumIEEE(data)), nil
}

// load reads one sample of each channel.
//
// Parameters:
//   - f: the frame.
//   - position: the index of the first sample.
func (e *encoder) load(f *avutil.Frame, position int) {
	switch e.sampleSize {
	case 1:
		for i, v := range f.Data[0][position:][:len(e.samples)] {
			e.samples[i] = int32(v) - 0x80
		}
	case 2:
		for i, v := range avutil.View[int16](f.Data[0])[position:][:len(e.samples)] {
			e.samples[i] = int32(v)
		}
	default:
		for i, v := range avutil.View[int32](f.Data[0])[position:][:len(e.samples)] {
			e.samples[i] = v >> 8
		}
	}
}

// separateChannels replaces the samples by the differences between the channels. It is the opposite of [joinChannels].
//
// Parameters:
//   - samples: one sample for each channel.
func separateChannels(samples []int32) {
	last := len(samples) - 1
	for i := range last {
		samples[i] = samples[i+1] - samples[i]
	}
	samples[last] -= samples[last-1] / 2
}

// write writes one code.
//
// Parameters:
//   - w: the writer.
//   - code: the code.
func (c *channel) write(w *bitio.LittleWriter, code int32) {
	v := uint32(-code) << 1
	if code > 0 {
		v = uint32(code)<<1 - 1
	}
	k, high := c.low.k, uint32(0)
	c.low.update(v)
	if limit := uint32(1) << min(k, 31); v >= limit {
		v -= limit
		k = c.high.k
		c.high.update(v)
		high = 1 + v>>k
	}
	for ; high > 31; high -= 31 {
		w.Bits(31, 1<<31-1)
	}
	w.Bits(int(high)+1, 1<<high-1) // The last bit is zero.
	w.Bits(int(k), v&(1<<k-1))
}
