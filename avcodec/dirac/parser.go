// The parser for Dirac streams
// Copyright (c) 2007-2008 Marco Gerards <marco@gnu.org>
// Copyright (c) 2008 BBC, Anuradha Suraparaju <asuraparaju@gmail.com>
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

// Ported to Go from libavcodec/dirac_parser.c in FFmpeg 9.1.

package dirac

import (
	"encoding/binary"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	avcodec.RegisterParser(&avcodec.ParserDescriptor{
		Name: "dirac", Codecs: []avcodec.ID{ID}, New: func() avcodec.FrameParser { return &parser{state: 1<<32 - 1} },
	})
}

const (
	unitPrefix  = 0x42424344 // The characters "BBCD".
	afterPrefix = 9          // The number of bytes in the header of a unit after the prefix.
)

// parser joins a picture with the units before it, such as sequence headers. The text "BBCD" can also occur in the data of a picture.
// Thus, the distances in two headers must agree.
type parser struct {
	state  uint32 // The last bytes.
	isOn   bool   // The parser found the first unit.
	needed int    // The number of bytes that the parser reads after the subsequent prefix.
	buffer []byte // The current data and the header after it.
	used   int    // The number of bytes in the buffer that the last frame used.
	size   int    // The size of the complete units that wait for a picture.
}

// Parse implements [avcodec.FrameParser].
func (m *parser) Parse(p *avcodec.Parser, stream *avcodec.Parameters, data []byte) ([]byte, int) {
	if p.Complete {
		return data, len(data)
	}
	end := m.findEnd(data)
	if !m.isOn {
		return nil, len(data)
	}
	if m.used > 0 {
		m.buffer = slices.Delete(m.buffer, 0, m.used)
		if m.used = 0; len(data) == 0 && m.buffer[4] == unitEnd {
			return m.buffer, 0
		}
	}
	if end == avcodec.NotFound {
		m.buffer = append(m.buffer, data...)
		return nil, len(data)
	}
	m.buffer = append(m.buffer, data[:end]...)
	m.needed = afterPrefix
	at := len(m.buffer) - unitHeader
	next, isValid := m.unit(at)
	var current unitInfo
	if isValid {
		current, isValid = m.unit(at - next.previous)
	}
	if !isValid || current.next != next.previous || at < m.size+next.previous {
		m.buffer = m.buffer[:len(m.buffer)-afterPrefix]
		return nil, end - afterPrefix
	}
	start := at - next.previous - m.size
	m.size += current.next
	if current.kind&unitPicture == 0 {
		return nil, end
	}
	if p.PTS == avutil.NoTimestamp && p.DTS == avutil.NoTimestamp && next.previous >= unitHeader {
		// The number of the picture replaces the times.
		p.PTS = int64(binary.BigEndian.Uint32(m.buffer[at-next.previous+unitHeader:]))
		if p.LastPTS == 0 && p.LastDTS == 0 {
			p.DTS = p.PTS - 1
		} else if p.LastDTS != avutil.NoTimestamp {
			p.DTS = p.LastDTS + 1
		}
		if stream.VideoDelay == 0 && current.kind&3 != 0 {
			stream.VideoDelay = 1
		}
	}
	if stream.VideoDelay != 0 && p.PTS == p.DTS {
		p.Picture = avutil.PictureB
	}
	frame := m.buffer[start:][:m.size]
	m.size, m.used = 0, at
	return frame, end
}

// findEnd returns the position after the header of the subsequent unit, or [avcodec.NotFound].
//
// Parameters:
//   - data: the bytes after those of the last call.
func (m *parser) findEnd(data []byte) int {
	at := 0
	for ; !m.isOn && at < len(data); at++ {
		if m.state = m.state<<8 | uint32(data[at]); m.state == unitPrefix {
			m.isOn, m.state, m.needed = true, 1<<32-1, afterPrefix
			break
		}
	}
	for ; m.isOn && at < len(data); at++ {
		if m.state == unitPrefix {
			if len(data)-at >= m.needed {
				m.state = 1<<32 - 1
				return at + m.needed
			}
			m.needed = afterPrefix - (len(data) - at)
			break
		}
		m.state = m.state<<8 | uint32(data[at])
	}
	return avcodec.NotFound
}

// unitInfo has the contents of the header of a unit.
type unitInfo struct {
	kind           byte
	next, previous int // The distances to the subsequent and to the previous unit.
}

// unitKinds lists the correct types of units.
var unitKinds = []byte{0x00, 0x10, 0x20, 0x30, 0x08, 0x48, 0xC8, 0xE8, 0x0A, 0x0C, 0x0D, 0x0E, 0x4C, 0x09, 0xCC, 0x88, 0xCB}

// unit reads the header of a unit. The second result is false if the header is not correct.
//
// Parameters:
//   - at: the position in the buffer.
func (m *parser) unit(at int) (unitInfo, bool) {
	if at < 0 || at > len(m.buffer)-unitHeader {
		return unitInfo{}, false
	}
	header := m.buffer[at:][:unitHeader]
	u := unitInfo{
		kind:     header[4],
		next:     int(int32(binary.BigEndian.Uint32(header[5:]))),
		previous: int(int32(binary.BigEndian.Uint32(header[9:]))),
	}
	if u.kind == unitEnd && u.next == 0 {
		u.next = unitHeader
	}
	isGood := func(distance int) bool { return distance == 0 || distance >= unitHeader }
	return u, slices.Contains(unitKinds, u.kind) && isGood(u.next) && isGood(u.previous)
}
