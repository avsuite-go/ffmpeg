// Demuxer for the music of Doom
//
// Copyright (C) 2017 Rémi Denis-Courmont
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

// Ported to Go from modules/demux/dmxmus.c in VLC 4.0.

package midi

import (
	"encoding/binary"
	"fmt"
	"io"

	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	avformat.RegisterDemuxer(&avformat.DemuxerDescriptor{
		Descriptor: avformat.Descriptor{Name: "mus", LongName: "DMX music (Doom)", Extensions: []string{"mus"}},
		Probe:      probeDoom, Open: openDoom,
	})
}

// These are the types of the events.
const (
	doomRelease = iota
	doomPlay
	doomPitch
	doomControl      // A controller without a value.
	doomControlValue // A controller with a value, or a different program.
	doomMeasureEnd
	doomEnd
	doomUnused
)

const (
	doomMagic      = "MUS\x1A"
	doomHeader     = 16
	doomRate       = 140 // The number of units of time in a second.
	doomDrums      = 9
	mostPrimary    = 8
	mostSecondary  = 5
	firstSecondary = 10
	noControl      = 0xFF
)

// doomControls contains the MIDI controller for each controller with a value. The first controller is the program.
var doomControls = [10]byte{0, noControl, 1, 7, 10, 11, 91, 93, 64, 67}

// doomSwitches contains the MIDI controller for each controller without a value.
var doomSwitches = map[byte]byte{10: 120, 11: 123, 14: 121}

// doom is the music in a file of Doom.
type doom struct {
	events             []byte
	size               int // The number of bytes from the header. It can be larger than the file.
	position           int
	primary, secondary int // The number of channels from 0, and from firstSecondary.
	volumes            [16]byte
}

func probeDoom(start []byte) int {
	if len(start) < doomHeader || string(start[:4]) != doomMagic {
		return 0
	}
	if _, err := readDoomHeader(start); err != nil {
		return 0
	}
	return avformat.ProbeScoreMax
}

// readDoomHeader reads the header. The result has no events.
//
// Parameters:
//   - header: the header.
func readDoomHeader(header []byte) (*doom, error) {
	field := func(i int) int { return int(binary.LittleEndian.Uint16(header[4+2*i:])) }
	size, start, primary, secondary, instruments := field(0), field(1), field(2), field(3), field(4)
	if primary > mostPrimary || secondary > mostSecondary || start < doomHeader+2*instruments {
		return nil, fmt.Errorf("the header of the music is not correct: %w", avutil.ErrInvalidData)
	}
	return &doom{size: size, position: start, primary: primary, secondary: secondary}, nil
}

// openDoom reads the file.
//
// Parameters:
//   - in: the input.
func openDoom(in *avformat.Input, _ *avutil.Options) (avformat.Demuxer, error) {
	file, err := readFile(in)
	if err != nil {
		return nil, err
	}
	if len(file) < doomHeader {
		return nil, io.ErrUnexpectedEOF
	}
	m, err := readDoomHeader(file)
	if err != nil {
		return nil, err
	}
	m.events = file[min(m.position, len(file)):]
	return open(in, m, false)
}

// restart implements [music].
func (m *doom) restart(c *clock) error {
	*c, m.position, m.volumes = clock{rate: doomRate, divider: 1}, 0, [16]byte{}
	return nil
}

// next returns the next byte.
func (m *doom) next() (byte, error) {
	if m.position >= len(m.events) {
		return 0, fmt.Errorf("the end of the music is missing: %w", avutil.ErrInvalidData)
	}
	m.position++
	return m.events[m.position-1], nil
}

// step implements [music]. It reads one event.
func (m *doom) step(c *clock, emit func(message []byte)) error {
	if m.position >= m.size {
		return io.EOF
	}
	first, err := m.next()
	if err != nil {
		return err
	}
	kind := first >> 4 & 7
	var data [2]byte
	if kind != doomMeasureEnd && kind != doomEnd {
		if data[0], err = m.next(); err != nil {
			return err
		}
		if kind == doomControlValue || kind == doomPlay && data[0]&0x80 != 0 {
			if data[1], err = m.next(); err != nil {
				return err
			}
		}
	}
	delay := int64(0)
	for last := first; last&0x80 != 0; {
		if last, err = m.next(); err != nil {
			return err
		}
		delay = (delay<<7 | int64(last&0x7F)) & 0xFFFFFFFF
	}
	if kind == doomEnd {
		return io.EOF
	}
	if message := m.message(kind, m.channel(first&15), data); message != nil {
		emit(message)
	}
	if m.position >= m.size {
		return io.EOF
	}
	c.advance(delay)
	return nil
}

// channel returns the MIDI channel. A channel that the header does not permit is the channel for drums.
//
// Parameters:
//   - number: the channel in the file.
func (m *doom) channel(number byte) byte {
	most := m.primary
	if number >= firstSecondary {
		most = firstSecondary + m.secondary
	}
	if int(number) >= most {
		return doomDrums
	}
	return number
}

// message returns the MIDI message for an event, or nil.
//
// Parameters:
//   - kind: the type of the event.
//   - channel: the MIDI channel.
//   - data: the data of the event.
func (m *doom) message(kind, channel byte, data [2]byte) []byte {
	const noteOff, noteOn, control, program, bend = 0x80, 0x90, 0xB0, 0xC0, 0xE0
	first, second := data[0]&0x7F, data[1]&0x7F
	switch kind {
	case doomRelease:
		return []byte{noteOff | channel, first}
	case doomPlay:
		if data[0]&0x80 != 0 {
			m.volumes[channel] = second
		}
		return []byte{noteOn | channel, first, m.volumes[channel]}
	case doomPitch:
		return []byte{bend | channel, data[0] << 6 & 0x7F, data[0] >> 1}
	case doomControl, doomControlValue:
		if kind == doomControlValue && int(first) < len(doomControls) {
			switch number := doomControls[first]; {
			case first == 0:
				return []byte{program | channel, second}
			case number != noControl:
				return []byte{control | channel, number, second}
			}
			return nil
		}
		if number, ok := doomSwitches[first]; ok {
			return []byte{control | channel, number, 0}
		}
	}
	return nil
}
