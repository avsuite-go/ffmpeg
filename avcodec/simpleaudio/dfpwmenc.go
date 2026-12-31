// DFPWM encoder
// Copyright (c) 2022 Jack Bruienne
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

// Ported to Go from libavcodec/dfpwmenc.c in FFmpeg 9.1.

package simpleaudio

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
)

// dfpwmFrame is the number of samples in a frame.
const dfpwmFrame = 4096

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:    avcodec.Descriptor{Name: "dfpwm", LongName: "DFPWM1a audio", ID: "dfpwm", Type: avcodec.Audio},
		SampleFormats: []avutil.SampleFormat{avutil.SampleU8},
		New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
			e := &dfpwmEncoder{Base: audioenc.NewBase("dfpwm", frames, options), state: dfpwmState{target: -128}}
			e.Stream.BitsPerCodedSample = 1
			if size := e.Stream.FrameSize; size <= 0 || size*e.Channels()%8 != 0 { // A byte has 8 samples.
				e.Stream.FrameSize = dfpwmFrame
			}
			return e, nil
		},
	})
}

// dfpwmEncoder writes one bit for each sample: the end of the range that is nearer to the sample as seen from the charge.
type dfpwmEncoder struct {
	audioenc.Base
	state dfpwmState
}

// PadSamples implements [avcodec.Padder]. The samples of all channels must fill the last byte.
func (e *dfpwmEncoder) PadSamples() int {
	channels := e.Channels()
	return 8 / min(channels&-channels, 8)
}

// Encode implements [avcodec.Encoder].
func (e *dfpwmEncoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append writes a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame.
func (e *dfpwmEncoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	for samples := f.Data[0][:f.Samples*e.Channels()]; len(samples) >= 8; samples = samples[8:] {
		var data byte
		for i, sample := range samples[:8] {
			v := int32(sample) - 128
			var bit byte
			if v > e.state.charge || v == e.state.charge && v == 127 {
				bit = 1
			}
			e.state.move(bit)
			data |= bit << i
		}
		dst = append(dst, data)
	}
	return dst, nil
}
