// Null codecs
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

// Ported to Go from libavcodec/null.c in FFmpeg 9.1.

// Package simpleaudio decodes small audio codecs that do not have parts in common with other codecs. Most of them come from games
// and from old computers. The package also has the encoder for DFPWM.
package simpleaudio

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

// decoder is the part that the decoders have in common. It gives each packet to a function.
type decoder struct {
	audiodec.Base
	decode audiodec.FrameFunc
}

// newDecoder returns a decoder without a function.
//
// Parameters:
//   - stream: the format of the stream.
//   - samples: the format of the samples.
func newDecoder(stream *avcodec.Parameters, samples avutil.SampleFormat) decoder {
	return decoder{Base: audiodec.NewBase(stream, samples)}
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	return d.Run(packet, emit, d.decode)
}

// clip8 limits a sample to 8 bits without a sign.
//
// Parameters:
//   - v: the sample.
func clip8(v int32) int32 { return min(max(v, 0), 255) }

// clip16 limits a sample to 16 bits.
//
// Parameters:
//   - v: the sample.
func clip16(v int32) int16 { return int16(min(max(v, -1<<15), 1<<15-1)) }
