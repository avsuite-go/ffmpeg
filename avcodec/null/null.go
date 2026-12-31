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

// Package null has the codecs "anull" and "vnull". They discard all frames and all packets. Use them to measure the speed of the
// other parts of a program.
package null

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	register(avcodec.Descriptor{Name: "vnull", LongName: "null video", ID: "vnull", Type: avcodec.Video})
	register(avcodec.Descriptor{Name: "anull", LongName: "null audio", ID: "anull", Type: avcodec.Audio},
		avutil.SampleU8, avutil.SampleU8Planar, avutil.SampleS16, avutil.SampleS16Planar, avutil.SampleS32, avutil.SampleS32Planar,
		avutil.SampleS64, avutil.SampleS64Planar, avutil.SampleFloat, avutil.SampleFloatPlanar, avutil.SampleDouble,
		avutil.SampleDoublePlanar)
}

// register adds the decoder and the encoder of a codec.
//
// Parameters:
//   - d: the description of the codec.
//   - formats: the sample formats that an audio encoder accepts.
func register(d avcodec.Descriptor, formats ...avutil.SampleFormat) {
	avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{
		Descriptor: d,
		New: func(stream *avcodec.Parameters, _ *avutil.Options) (avcodec.Decoder, error) {
			return &codec{*stream}, nil
		},
	})
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: d, SampleFormats: formats, AnyFrameSize: true,
		New: func(frames *avcodec.Parameters, _ *avutil.Options) (avcodec.Encoder, error) {
			packets := *frames
			packets.ID, packets.Tag = d.ID, 0
			return &codec{packets}, nil
		},
	})
}

// codec is a decoder and an encoder without output.
type codec struct {
	parameters avcodec.Parameters
}

// Parameters implements [avcodec.Decoder] and [avcodec.Encoder].
func (c *codec) Parameters() *avcodec.Parameters { return &c.parameters }

// Decode implements [avcodec.Decoder]. It discards the packet.
func (c *codec) Decode(*avcodec.Packet, func(*avutil.Frame) error) error { return nil }

// Encode implements [avcodec.Encoder]. It discards the frame.
func (c *codec) Encode(*avutil.Frame, func(*avcodec.Packet) error) error { return nil }
