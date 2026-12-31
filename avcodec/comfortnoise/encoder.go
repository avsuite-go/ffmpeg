// RFC 3389 comfort noise generator
// Copyright (c) 2012 Martin Storsjo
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

// Ported to Go from libavcodec/cngenc.c in FFmpeg 9.1.

package comfortnoise

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
	"github.com/avsuite-go/ffmpeg/internal/libm"
	"github.com/avsuite-go/ffmpeg/internal/lpc"
)

const (
	encoderOrder = 10 // The number of reflection coefficients in a packet.
	silence      = 127
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "comfortnoise", LongName: "RFC 3389 comfort noise generator", ID: "comfortnoise", Type: avcodec.Audio,
		},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS16},
		Layouts:       []avutil.ChannelLayout{avutil.Mono},
		New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
			e := &encoder{Base: audioenc.NewBase("comfortnoise", frames, options)}
			e.Stream.FrameSize = frameSamples
			return e, nil
		},
	})
}

// encoder measures the volume and the spectrum of each frame.
type encoder struct {
	audioenc.Base
	samples  [frameSamples]int32
	analyzer lpc.Analyzer
}

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	return e.Run(frame, emit, e.append)
}

// append writes a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - f: the frame.
func (e *encoder) append(dst []byte, f *avutil.Frame) ([]byte, error) {
	energy := 0
	for i, v := range avutil.View[int16](f.Data[0])[:frameSamples] {
		e.samples[i] = int32(v)
		energy += int(v) * int(v)
	}
	volume := byte(silence)
	if energy > 0 {
		decibels := 10 * libm.Log10(float64(energy)/frameSamples/fullEnergy)
		volume = byte(min(max(-math.Floor(decibels), 0), silence))
	}
	dst = append(dst, volume)
	var reflection [encoderOrder]float64
	e.analyzer.Reflection(reflection[:], e.samples[:])
	for _, r := range reflection {
		dst = append(dst, byte(float64(r*127)+127))
	}
	return dst, nil
}
