// Direct Stream Digital (DSD) encoder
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

// Ported to Go from libavcodec/dsdenc.c in FFmpeg 9.1.

package dsd

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "dsd_msbf", LongName: "DSD (Direct Stream Digital), most significant bit first", ID: "dsd_msbf", Type: avcodec.Audio,
		},
		SampleFormats: []avutil.SampleFormat{avutil.SampleDSD}, AnyFrameSize: true,
		New: func(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
			const byteBits = 8
			e := &encoder{Base: audioenc.NewBase("dsd_msbf", frames, o)}
			s := &e.Stream
			s.BitsPerCodedSample, s.BlockAlign = byteBits, e.Channels()
			s.BitRate = byteBits * int64(e.Channels()) * int64(s.SampleRate)
			return e, nil
		},
	})
}

// encoder copies the bits of the frames. It implements [avcodec.Encoder].
type encoder struct{ audioenc.Base }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(f, emit, func(dst []byte, f *avutil.Frame) ([]byte, error) {
		return append(dst, f.Data[0][:f.Samples*e.Channels()]...), nil
	})
}
