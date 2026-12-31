// RoQ audio encoder
// Copyright (c) 2005 Eric Lasota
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

// Ported to Go from libavcodec/roqaudioenc.c in FFmpeg 9.1.

package dpcm

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audioenc"
)

const (
	roqRate   = 22050
	roqFrame  = 735 // The number of samples in a frame.
	roqHeader = 8
	roqFirst  = 8 // The number of frames in the first packet.
)

func init() {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor:    avcodec.Descriptor{Name: "roq_dpcm", LongName: "id RoQ DPCM", ID: "roq_dpcm", Type: avcodec.Audio},
		SampleFormats: []avutil.SampleFormat{avutil.SampleS16},
		New:           newRoqEncoder,
	})
}

// roqEncoder converts frames to the packets of id RoQ. The first packet has the samples of 8 frames, because a player must have
// some sound before the first picture.
type roqEncoder struct {
	audioenc.Base
	last      [2]int32 // The last sample of each channel, as the decoder gets it.
	start     []int16  // The samples of the first packet.
	startPTS  int64
	isStarted bool // The first packet is complete.
}

// newRoqEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func newRoqEncoder(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
	channels := frames.Layout.Channels
	if channels < 1 || channels > 2 || frames.SampleRate != roqRate {
		return nil, fmt.Errorf("id RoQ permits only mono or stereo with %d Hz: %w", roqRate, avutil.ErrUnsupported)
	}
	e := &roqEncoder{Base: audioenc.NewBase("roq_dpcm", frames, options)}
	e.Stream.FrameSize = roqFrame
	e.Stream.BitRate = int64((roqHeader + roqFrame*channels) * (roqRate / roqFrame) * 8)
	return e, nil
}

// Encode implements [avcodec.Encoder].
func (e *roqEncoder) Encode(frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	var samples []int16
	if frame != nil {
		samples = avutil.View[int16](frame.Data[0])[:frame.Samples*e.Channels()]
	}
	if e.isStarted {
		return e.send(samples, frame, emit)
	}
	if frame != nil {
		if len(e.start) == 0 {
			e.startPTS = frame.PTS
		}
		if e.start = append(e.start, samples...); len(e.start) < roqFirst*roqFrame*e.Channels() {
			return nil
		}
	}
	e.isStarted = true
	return e.send(e.start, nil, emit)
}

// send makes a packet. Without samples, it does nothing.
//
// Parameters:
//   - samples: the samples. The channels alternate.
//   - frame: the frame that has the time of the packet, or nil for the first packet.
//   - emit: the receiver of the packet.
func (e *roqEncoder) send(samples []int16, frame *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if len(samples) == 0 {
		return nil
	}
	write := func(dst []byte, _ *avutil.Frame) ([]byte, error) { return e.append(dst, samples), nil }
	return e.Send(frame, emit, write, func(p *avcodec.Packet) {
		p.PTS = e.startPTS
		if frame != nil {
			p.PTS = frame.PTS
		}
		p.DTS, p.Duration = p.PTS, int64(len(samples)/e.Channels())
	})
}

// append writes a packet.
//
// Parameters:
//   - dst: the bytes before the packet.
//   - samples: the samples. The channels alternate.
func (e *roqEncoder) append(dst []byte, samples []int16) []byte {
	other := e.Channels() - 1 // The number of the second channel.
	dst = append(dst, byte(0x20+other), 0x10)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(samples)))
	if other == 0 {
		dst = binary.LittleEndian.AppendUint16(dst, uint16(e.last[0]))
	} else {
		e.last[0] &^= 0xff
		e.last[1] &^= 0xff
		dst = append(dst, byte(e.last[1]>>8), byte(e.last[0]>>8))
	}
	for i, v := range samples {
		dst = append(dst, roqCode(&e.last[i&other], int32(v)))
	}
	return dst
}

// roqCode returns the code for the best step to a sample. The size of a step is a square.
//
// Parameters:
//   - last: the sample before it. The function changes it to the result of the step.
//   - sample: the sample.
func roqCode(last *int32, sample int32) byte {
	const largest = 127
	sign, code := int32(1), byte(0)
	step := sample - *last
	if step < 0 {
		sign, code, step = -1, 0x80, -step
	}
	root := int32(largest)
	if step < largest*largest {
		root = int32(math.Sqrt(float64(step)))
		if step > root*root+root {
			root++
		}
	}
	next := *last + sign*root*root
	for next != int32(int16(next)) {
		root--
		next = *last + sign*root*root
	}
	*last = next
	return code | byte(root)
}
