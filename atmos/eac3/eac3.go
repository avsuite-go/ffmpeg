// Copyright 2026 chyinan and the contributors of OpenJOC
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Ported to Go from openjoc-eac3/src/lib.rs, openjoc-scene/src/payload_decoder.rs and openjoc-joc/src/timeline.rs in OpenJOC
// 0.23.0.

// Package eac3 decodes Dolby Digital Plus streams (E-AC-3) with Dolby Atmos. The decoder in the core gives the channels, for
// example 5.1. This decoder also calculates the objects from these channels. The frames have the channel for low frequencies and
// the objects. The frames also have the positions of the objects as an [oamd.List].
package eac3

import (
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/avsuite-go/ffmpeg/atmos/emdf"
	"github.com/avsuite-go/ffmpeg/atmos/joc"
	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/ac3"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

func init() {
	audiodec.Register(audiodec.Codec{Name: "eac3_atmos", ID: avcodec.EAC3, LongName: "E-AC-3 with Dolby Atmos objects",
		Options: []string{"drc_scale", "target_level"}, ChannelsFromData: true, New: newDecoder})
}

// profileObjects is the profile of the stream if its headers tell that there are objects.
const profileObjects = 30

// These are the channels for low frequencies.
const (
	channelLow       = avutil.Channel(3)
	channelLowSecond = avutil.Channel(35)
)

// decoder converts packets to frames.
type decoder struct {
	audiodec.Base
	core     avcodec.Decoder
	metadata metadata // From the present frame of the core decoder.

	objects  *joc.Decoder
	isActive bool // The decoder had data for the objects.
	data     joc.Frame
	program  *oamd.Program // The last meaning of the channels. It can be nil.

	input input
	// The output of objects is late, thus the decoder keeps the last frame until the next one is there.
	last output
	next [][]float32
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the decoder. They are the same as for the decoder eac3 of the core, but the default of drc_scale is 0.
//     Thus the decoder does not change the levels.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	core := avutil.NewOptions(map[string]string{
		"drc_scale":    options.String("drc_scale", "0"),
		"target_level": options.String("target_level", "0"),
	})
	d := &decoder{Base: audiodec.NewBase(stream, avutil.SampleFloatPlanar)}
	var err error
	if d.core, err = ac3.NewWithMetadata(stream, core, d.metadata.add); err != nil {
		return nil, err
	}
	if err = core.Err(); err != nil {
		return nil, err
	}
	d.objects, err = joc.NewDecoder()
	d.last.samples, d.next = newPlanes(joc.MaxObjects), newPlanes(joc.MaxObjects)
	return d, err
}

// newPlanes makes the memory for a frame.
//
// Parameters:
//   - count: the number of channels.
func newPlanes(count int) [][]float32 {
	planes := make([][]float32, count)
	for i := range planes {
		planes[i] = make([]float32, joc.FrameSize)
	}
	return planes
}

// Flush removes the effect of the packets before the next one.
func (d *decoder) Flush() {
	d.core.(avcodec.Flusher).Flush()
	d.metadata, d.input.count = metadata{}, 0
	d.isActive, d.last.isFull = false, false
}

// Decode makes frames from a packet.
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	d.metadata = metadata{}
	err := d.core.Decode(packet, func(f *avutil.Frame) error { return d.decodeFrame(f, emit) })
	switch {
	case err != nil || packet != nil:
		return err
	case d.input.count > 0:
		return d.sendChannels(emit)
	}
	return d.finish(emit)
}

// decodeFrame uses a frame of the core decoder.
//
// Parameters:
//   - f: the frame.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) decodeFrame(f *avutil.Frame, emit func(*avutil.Frame) error) error {
	payloads := d.metadata.payloads()
	d.metadata = metadata{}
	d.input.add(f)
	if list := oamd.FromPayloads(payloads); list != nil {
		d.input.objects = list
	}
	index := slices.IndexFunc(payloads, func(p emdf.Payload) bool { return p.ID == emdf.JointCoding })
	if index < 0 && d.input.count < joc.FrameSize {
		return nil // The data for the objects is at the end of a frame that has more samples.
	}
	isComplete := d.input.count == joc.FrameSize // If not, the decoder started in the middle of a frame.
	switch {
	case isComplete && index >= 0:
		return d.decodeObjects(&payloads[index], emit)
	case isComplete && d.isActive && d.core.Parameters().Profile == avcodec.KnownGrade(profileObjects):
		return d.decodeObjects(nil, emit)
	}
	return d.sendChannels(emit)
}

// sendChannels sends the input without a change, because there are no objects.
//
// Parameters:
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) sendChannels(emit func(*avutil.Frame) error) error {
	if err := d.finish(emit); err != nil {
		return err
	}
	in := &d.input
	d.isActive = false
	d.Stream = *d.core.Parameters()
	d.Stream.Layout = in.layout
	f := d.NewFrame(in.count)
	f.SideData = in.sideData
	for i := range in.layout.Channels {
		copy(avutil.View[float32](f.Data[i]), in.planes[i][:in.count])
	}
	in.count = 0
	return d.Send(emit, in.pts, in.duration)
}

// decodeObjects calculates the objects of a complete frame, and sends the frame before it.
//
// Parameters:
//   - payload: the data for the objects. If it is nil or incorrect, the decoder uses the last factors again.
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) decodeObjects(payload *emdf.Payload, emit func(*avutil.Frame) error) error {
	d.input.count = 0
	err := audiodec.ErrPacket
	if payload != nil {
		err = d.data.Parse(payload.Data)
	}
	if err != nil && !d.isActive {
		return err
	}
	carriers, missing := d.input.find(d.data.Carriers())
	if missing {
		return fmt.Errorf("the stream does not have the channels to calculate the objects: %w", avutil.ErrInvalidData)
	}
	if err == nil && !(d.isActive && d.objects.Continues(&d.data)) {
		if err := d.finish(emit); err != nil {
			return err
		}
		timing := joc.TimingDolby
		if payload.HasCodecData || d.data.Downmix%2 == 0 {
			timing = joc.TimingStandard
		}
		d.objects.Reset(&d.data, timing)
		d.isActive, d.program = true, nil
	}
	if err == nil {
		d.objects.Decode(&d.data, d.next, carriers)
	} else {
		d.objects.Repeat(d.next, carriers)
	}
	if err := d.send(emit); err != nil {
		return err
	}
	d.last.samples, d.next = d.next, d.last.samples
	d.keep()
	return nil
}

// finish sends the last frame if no frame continues it.
//
// Parameters:
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) finish(emit func(*avutil.Frame) error) error {
	if d.last.isFull {
		d.objects.Repeat(d.next, nil)
	}
	return d.send(emit)
}

// output is a frame without the samples that are late.
type output struct {
	isFull        bool
	pts, duration int64
	samples       [][]float32 // For each object.
	low           [2][]float32
	metadata      *oamd.List
	channels      []avutil.Channel
}

// keep makes the last frame from the input. The samples of the objects are already there.
func (d *decoder) keep() {
	in, out := &d.input, &d.last
	out.isFull, out.pts, out.duration, out.metadata = true, in.pts, in.duration, in.objects
	for i, c := range []avutil.Channel{channelLow, channelLowSecond} {
		out.low[i] = append(out.low[i][:0], in.channel(c)...)
	}
	if out.metadata != nil {
		payloads := out.metadata.Payloads
		d.program = &payloads[len(payloads)-1].Program
	}
	if out.channels = channelsOf(d.program, d.data.Objects); out.channels == nil {
		out.metadata = nil
		if len(out.low[0]) != 0 {
			out.channels = append(out.channels, channelLow)
		}
		out.channels = append(out.channels, slices.Repeat([]avutil.Channel{avutil.ChannelUnknown}, d.data.Objects)...)
	}
}

// channelsOf returns the meaning of the channels of a frame. The result is nil if the number of objects does not agree.
//
// Parameters:
//   - program: the meaning of the objects, or nil.
//   - count: the number of objects without the channels for low frequencies.
func channelsOf(program *oamd.Program, count int) (channels []avutil.Channel) {
	if program == nil {
		return nil
	}
	for _, s := range program.Speakers() {
		channels = append(channels, s.Channel())
		if !isLow(s.Channel()) {
			count--
		}
	}
	if others := program.Spatial + program.Dynamic; others != count {
		return nil
	}
	return append(channels, slices.Repeat([]avutil.Channel{avutil.ChannelUnknown}, count)...)
}

// isLow tells if a channel is for low frequencies. The objects do not contain these channels.
//
// Parameters:
//   - c: the channel.
func isLow(c avutil.Channel) bool { return c == channelLow || c == channelLowSecond }

// send sends the last frame. The field next contains the samples that are late.
//
// Parameters:
//   - emit: refer to [avcodec.Decoder].
func (d *decoder) send(emit func(*avutil.Frame) error) error {
	last := &d.last
	if !last.isFull {
		return nil
	}
	last.isFull = false
	rate := d.core.Parameters().SampleRate
	d.Stream = *d.core.Parameters()
	layout, order := oamd.Arrange(last.channels)
	d.Stream.Layout, d.Stream.SampleRate, d.Stream.FrameSize = layout, rate, joc.FrameSize
	f := d.NewFrame(joc.FrameSize)
	if last.metadata != nil {
		f.SideData = avutil.SetFrameData(f.SideData, last.metadata)
	}

	planes := make([][]float32, len(order)) // In the order of the stream.
	for i, source := range order {
		planes[source] = avutil.View[float32](f.Data[i])[:joc.FrameSize]
	}
	object, latency := 0, d.objects.Latency()
	for i, c := range last.channels {
		switch {
		case c == channelLow:
			clear(planes[i][copy(planes[i], last.low[0]):])
		case c == channelLowSecond:
			clear(planes[i][copy(planes[i], last.low[1]):])
		default:
			n := copy(planes[i], last.samples[object][latency:])
			copy(planes[i][n:], d.next[object])
			object++
		}
	}
	return d.Send(emit, last.pts, last.duration)
}

// input collects the frames of the core decoder. A frame of an E-AC-3 stream can have fewer samples than are necessary.
type input struct {
	count         int // The number of samples in each channel.
	layout        avutil.ChannelLayout
	planes        [][]float32
	pts, duration int64
	sideData      avutil.FrameDataList
	objects       *oamd.List // The last metadata.
}

// add adds the samples of a frame.
//
// Parameters:
//   - f: the frame.
func (in *input) add(f *avutil.Frame) {
	if in.count+f.Samples > joc.FrameSize || in.layout != f.Layout {
		in.count = 0
	}
	if in.count == 0 {
		in.layout, in.pts, in.duration, in.objects = f.Layout, f.PTS, f.Duration, nil
		for len(in.planes) < f.Layout.Channels {
			in.planes = append(in.planes, make([]float32, joc.FrameSize))
		}
	}
	for i := range f.Layout.Channels {
		copy(in.planes[i][in.count:], avutil.View[float32](f.Data[i])[:f.Samples])
	}
	in.count += f.Samples
	in.sideData = f.SideData
}

// channel returns the samples of a channel, or nil if the input does not have it.
//
// Parameters:
//   - c: the channel.
func (in *input) channel(c avutil.Channel) []float32 {
	if i := slices.Index(in.layout.List(), c); i >= 0 {
		return in.planes[i]
	}
	return nil
}

// find returns the samples of a list of channels.
//
// Parameters:
//   - channels: the channels.
//
// The second result tells if one of the channels is not in the input.
func (in *input) find(channels []avutil.Channel) (planes [][]float32, missing bool) {
	for _, c := range channels {
		plane := in.channel(c)
		planes, missing = append(planes, plane), missing || plane == nil
	}
	return planes, missing
}

// metadata collects the data of the stream that is not for the samples of the core decoder.
type metadata struct {
	data   []byte
	starts []int // The start of each part. A container always starts there, but it can use more than one part.
}

// add adds a part.
//
// Parameters:
//   - part: the data.
func (m *metadata) add(part []byte) {
	m.starts = append(m.starts, len(m.data))
	m.data = append(m.data, part...)
}

// payloads returns the payloads of the first container that has data for objects. It ignores incorrect containers.
func (m *metadata) payloads() []emdf.Payload {
	const (
		syncWord   = 0x5838
		headerSize = 4
	)
	for _, start := range m.starts {
		data := m.data[start:]
		if len(data) < headerSize || binary.BigEndian.Uint16(data) != syncWord {
			continue
		}
		size := int(binary.BigEndian.Uint16(data[2:]))
		if data = data[headerSize:]; size > len(data) {
			continue
		}
		payloads, err := emdf.Parse(data[:size])
		if err == nil && slices.ContainsFunc(payloads, func(p emdf.Payload) bool { return p.ID == emdf.JointCoding }) {
			return payloads
		}
	}
	return nil
}
