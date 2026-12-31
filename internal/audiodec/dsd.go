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

package audiodec

import (
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/dsd"
)

// SampleFormatOption is the option for the sample format that the user prefers. Only decoders for Direct Stream Digital audio
// read it. Their usual samples are floating-point numbers.
const SampleFormatOption = "request_sample_fmt"

// BitWriter puts the bits of Direct Stream Digital audio into frames. It converts them to floating-point numbers, or keeps them
// in the format [avutil.SampleDSD].
type BitWriter struct {
	Format avutil.SampleFormat // The format of the frames.

	converters []dsd.Converter
	floats     []float32
}

// NewBitWriter makes a writer.
//
// Parameters:
//   - o: the options of the decoder.
//   - usual: the format for a user without a preference: [avutil.SampleFloat] or [avutil.SampleFloatPlanar].
func NewBitWriter(o *avutil.Options, usual avutil.SampleFormat) *BitWriter {
	if o.String(SampleFormatOption, "") == avutil.SampleDSD.String() {
		usual = avutil.SampleDSD
	}
	return &BitWriter{Format: usual}
}

// Reset removes the effect of the bits before the next ones.
func (w *BitWriter) Reset() { w.converters = nil }

// Write writes the samples of one channel.
//
// Parameters:
//   - f: the frame. Its format is that of the writer.
//   - channel: the number of the channel.
//   - data: the bits. The first bit is the most significant one.
func (w *BitWriter) Write(f *avutil.Frame, channel int, data []byte) {
	channels := f.Layout.Channels
	if w.Format == avutil.SampleDSD {
		interleave(f.Data[0], data, channel, channels)
		return
	}
	if len(w.converters) != channels {
		w.converters = make([]dsd.Converter, channels)
	}
	if w.Format.Planar() {
		w.converters[channel].Convert(avutil.View[float32](f.Data[channel]), data)
		return
	}
	w.floats = append(w.floats[:0], make([]float32, len(data))...)
	w.converters[channel].Convert(w.floats, data)
	interleave(avutil.View[float32](f.Data[0]), w.floats, channel, channels)
}

// interleave writes the samples of one channel between those of the other channels.
//
// Parameters:
//   - dst: the samples of all channels.
//   - src: the samples of the channel.
//   - channel, channels: the number of the channel, and the number of all channels.
func interleave[T any](dst, src []T, channel, channels int) {
	for i, v := range src {
		dst[i*channels+channel] = v
	}
}
