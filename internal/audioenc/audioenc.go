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

// Package audioenc contains the part that audio encoders have in common: the format of the packets, and the packets of the
// encoders that make one packet from each frame.
//
//	type encoder struct {
//		audioenc.Base
//	}
//
//	func (e *encoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error { return e.Run(f, emit, e.append) }
package audioenc

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// defaultBitRate is the value of the option "b" if the user does not give it.
const defaultBitRate = 128_000

// Base is the part that the encoders have in common.
type Base struct {
	Stream avcodec.Parameters // The format of the frames and of the packets.
	buffer []byte
}

// NewBase returns the part for a stream. The bit rate is that of the option "b". An encoder with a constant bit rate must
// replace it.
//
// Parameters:
//   - id: the codec.
//   - frames: the format of the frames.
//   - options: the options of the encoder.
func NewBase(id avcodec.ID, frames *avcodec.Parameters, options *avutil.Options) Base {
	b := Base{Stream: *frames}
	b.Stream.ID, b.Stream.Tag = id, 0
	b.Stream.BitRate = int64(options.Int("b", defaultBitRate, 0, math.MaxInt64))
	return b
}

// Parameters returns the format of the packets.
func (b *Base) Parameters() *avcodec.Parameters { return &b.Stream }

// Channels returns the number of channels.
func (b *Base) Channels() int { return b.Stream.Layout.Channels }

// AppendFunc writes the packet for one frame after some bytes, and returns all bytes.
type AppendFunc func(dst []byte, frame *avutil.Frame) ([]byte, error)

// Run makes one packet from one frame. At the end of the stream it does nothing.
//
// Parameters:
//   - frame: the frame, or nil at the end of the stream.
//   - emit: the receiver of the packet.
//   - write: the function for the data of the packet. If there is no data, there is no packet.
func (b *Base) Run(frame *avutil.Frame, emit func(*avcodec.Packet) error, write AppendFunc) error {
	if frame == nil {
		return nil
	}
	return b.Send(frame, emit, write, func(p *avcodec.Packet) { p.SetAudioTimes(frame, 0) })
}

// Send makes one packet. Use it for an encoder with a delay.
//
// Parameters:
//   - frame: the frame for the function, or nil at the end of the stream.
//   - emit: the receiver of the packet.
//   - write: the function for the data of the packet. If there is no data, there is no packet.
//   - setTimes: the function that sets the times of the packet. The packet is a key frame if that is true for all of the codec.
func (b *Base) Send(frame *avutil.Frame, emit func(*avcodec.Packet) error, write AppendFunc, setTimes func(*avcodec.Packet)) error {
	data, err := write(b.buffer[:0], frame)
	if err != nil || len(data) == 0 {
		return err
	}
	b.buffer = data
	var packet avcodec.Packet
	defer packet.Release()
	packet.Allocate(len(data))
	copy(packet.Data, data)
	setTimes(&packet)
	packet.Key = b.Stream.ID.Has(avcodec.IntraOnly)
	return emit(&packet)
}

// Layouts returns the layouts with some names.
//
// Parameters:
//   - names: the names, which must be correct.
func Layouts(names ...string) (layouts []avutil.ChannelLayout) {
	for _, name := range names {
		layout, err := avutil.ParseLayout(name)
		if err != nil {
			panic(err)
		}
		layouts = append(layouts, layout)
	}
	return layouts
}
