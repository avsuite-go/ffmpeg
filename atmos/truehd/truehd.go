// Copyright 2025-2026 Rainbaby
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

// Ported to Go from truehd/src/structs/access_unit.rs, truehd/src/structs/extra_data.rs and truehd/src/process/decode.rs in
// truehd 0.9.0.

// Package truehd decodes TrueHD streams with Dolby Atmos. The decoder in the core gives the usual presentations, which have 2, 6
// or 8 channels. This decoder also gives the presentation that has the objects. Its frames have up to 16 channels: the bed, which
// has loudspeakers, and the objects, which do not. The frames also have the positions of the objects as an [oamd.List].
package truehd

import (
	"encoding/binary"
	"slices"

	"github.com/avsuite-go/ffmpeg/atmos/emdf"
	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
)

func init() {
	audiodec.Register(audiodec.Codec{Name: "truehd_atmos", ID: avcodec.TrueHD, LongName: "TrueHD with Dolby Atmos objects",
		Options: []string{"presentation"}, ChannelsFromData: true, New: newDecoder})
}

// decoder converts access units to frames.
type decoder struct {
	audiodec.Base
	limit int // The best presentation that the user wants.

	header       *header // The last major header, or nil if the decoder must wait for one.
	presentation int
	outputs      int   // The number of channels for which order is correct.
	order        []int // The position in the stream for each channel of a frame.

	unit       unit
	substreams [presentationCount]substream
}

// newDecoder makes a decoder.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the decoder. The option presentation is the number of the presentation to decode, from 0 to 3. If the
//     stream does not have it, the decoder uses the next smaller one.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	limit := options.Int("presentation", presentationObjects, presentationStereo, presentationObjects)
	if err := options.Err(); err != nil {
		return nil, err
	}
	d := &decoder{Base: audiodec.NewBase(stream, avutil.SampleS32), limit: limit}
	d.Stream.BitsPerRawSample = 24
	return d, nil
}

// Flush removes the effect of the packets before the next one.
func (d *decoder) Flush() { d.header = nil }

// Decode makes a frame from each access unit in a packet.
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	return d.Run(packet, emit, d.decodeUnit)
}

// decodeUnit decodes an access unit. It does not make a frame before the first major header. After an error, it waits for the next
// major header.
//
// Parameters:
//   - data: the access unit, and the ones after it.
func (d *decoder) decodeUnit(data []byte) (used int, err error) {
	defer func() {
		if err != nil {
			d.header = nil
		}
	}()
	const startSize = 4
	if len(data) < startSize {
		return 0, audiodec.ErrPacket
	}
	size := int(binary.BigEndian.Uint16(data)&0xFFF) * 2
	if size < startSize || size > len(data) {
		return 0, audiodec.ErrPacket
	}
	data = data[:size]
	position, isKey := startSize, false
	if size >= 2*startSize && binary.BigEndian.Uint32(data[startSize:]) == syncWord {
		h, err := parseHeader(data[startSize:])
		if err != nil {
			return 0, err
		}
		d.setHeader(h)
		position, isKey = position+h.size, true
	}
	if d.header == nil {
		return size, nil
	}
	parts, rest, err := d.split(data, position)
	if err != nil {
		return 0, err
	}

	d.unit.size = d.header.unitSize
	mask, top := d.header.masks[d.presentation], d.header.top(d.presentation)
	for i, part := range parts[:top+1] {
		if mask>>i&1 == 0 {
			continue
		}
		isNew, err := d.substreams[i].decode(&d.unit, part.data, part.isChecked, i == top)
		if err != nil {
			return 0, err
		}
		if !isNew {
			return size, nil
		}
	}
	d.write(&d.substreams[top], isKey, rest)
	return size, nil
}

// setHeader starts to use a major header.
//
// Parameters:
//   - h: the major header.
func (d *decoder) setHeader(h *header) {
	if d.header == nil || !h.isSame(d.header) {
		for i := range d.substreams {
			d.substreams[i].isStarted = false
		}
		clear(d.unit.samples[:])
	}
	d.header, d.presentation, d.outputs = h, h.choose(d.limit), 0
	d.Stream.SampleRate, d.Stream.FrameSize = h.sampleRate, h.unitSize
}

// part is the data of a substream in an access unit.
type part struct {
	data      []byte
	isChecked bool // The data ends with two bytes to find errors.
}

// split reads the headers of the substreams.
//
// Parameters:
//   - data: the access unit.
//   - position: the position of the first header.
//
// The function returns the data of each substream, and the data after the last one.
func (d *decoder) split(data []byte, position int) (parts [presentationCount]part, rest []byte, err error) {
	const (
		flagExtraWord = 0x8000
		flagChecks    = 0x2000
	)
	sum := binary.BigEndian.Uint16(data) ^ binary.BigEndian.Uint16(data[2:])
	var ends [presentationCount]int
	list := parts[:d.header.substreams]
	for i := range list {
		for isExtra := false; ; isExtra = true {
			if position+2 > len(data) {
				return parts, nil, audiodec.ErrPacket
			}
			word := binary.BigEndian.Uint16(data[position:])
			position += 2
			sum ^= word
			if !isExtra {
				ends[i], list[i].isChecked = int(word&0xFFF)*2, word&flagChecks != 0
			}
			if isExtra || word&flagExtraWord == 0 {
				break
			}
		}
	}
	sum ^= sum >> 8
	if (sum^sum>>4)&0xF != 0xF {
		return parts, nil, audiodec.ErrPacket
	}
	rest = data[position:]
	start := 0
	for i := range list {
		if ends[i] < start || ends[i] > len(rest) {
			return parts, nil, audiodec.ErrPacket
		}
		list[i].data, start = rest[start:ends[i]], ends[i]
	}
	return parts, rest[start:], nil
}

// write makes a frame.
//
// Parameters:
//   - s: the last substream of the presentation.
//   - isKey: the access unit has a major header.
//   - rest: the data after the last substream.
func (d *decoder) write(s *substream, isKey bool, rest []byte) {
	if s.outputs != d.outputs {
		d.outputs = s.outputs
		d.Stream.Layout, d.order = oamd.Arrange(d.header.channels(d.presentation, s.outputs))
	}
	count := s.position - s.removed
	if count == 0 {
		return
	}
	f := d.NewFrame(count)
	f.Key = isKey
	s.write(avutil.View[int32](f.Data[0]), &d.unit.samples, d.order)
	if d.presentation != presentationObjects || d.header.flags&flagEvolution == 0 {
		return
	}
	if list := readMetadata(rest); list != nil {
		f.SideData = avutil.SetFrameData(f.SideData, list)
	}
}

// readMetadata reads the positions of the objects. The result is nil if there are none. An incorrect payload does not stop the
// decoder, because the samples do not depend on it.
//
// Parameters:
//   - data: the data after the last substream of an access unit.
func readMetadata(data []byte) *oamd.List {
	const headerSize = 4 // The two sizes. The first one is in units of 2 bytes, and the second one is in bytes.
	if len(data) < headerSize {
		return nil
	}
	data = data[2:min(2+int(binary.BigEndian.Uint16(data)&0xFFF)*2, len(data))]
	if len(data) < 2 {
		return nil
	}
	size := int(binary.BigEndian.Uint16(data) & 0xFFF)
	if size == 0 || size+3 > len(data) { // The last byte is a check.
		return nil
	}
	payloads, err := emdf.Parse(data[2 : 2+size])
	if err != nil {
		return nil
	}
	return oamd.FromPayloads(payloads)
}

// isSame tells if the substreams of two streams have the same meaning.
//
// Parameters:
//   - other: the major header of the other stream.
func (h *header) isSame(other *header) bool {
	return h.unitSize == other.unitSize && h.substreams == other.substreams && slices.Equal(h.masks[:], other.masks[:])
}
