// Demuxer for Standard MIDI files
//
// Copyright (C) 2007 Rémi Denis-Courmont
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

// Ported to Go from modules/demux/smf.c in VLC 4.0.

package midi

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/charset"
)

func init() {
	avformat.RegisterDemuxer(&avformat.DemuxerDescriptor{
		Descriptor: avformat.Descriptor{
			Name: "midi", LongName: "Standard MIDI file", Extensions: []string{"mid", "midi", "kar", "rmi"},
		},
		Probe: probeStandard, Open: openStandard,
	})
}

// These are the first bytes of the messages that are not for one channel.
const (
	exclusiveStart    = 0xF0
	positionMessage   = 0xF2
	tuneMessage       = 0xF6
	exclusiveContinue = 0xF7
	firstRealTime     = 0xF8
	metaEvent         = 0xFF
)

// errStandard is the error for a file with incorrect events.
var errStandard = fmt.Errorf("the MIDI file is not correct: %w", avutil.ErrInvalidData)

// track is a list of events. The tracks play at the same time.
type track struct {
	start  int // The position in the file.
	size   int // The number of bytes from the header. It can be too large.
	rest   []byte
	next   int64 // The time of the next event in pulses, or trackEnd.
	status byte  // The first byte of the last message. An event without this byte uses it.
}

const trackEnd = math.MaxInt64

// standard is the music in a Standard MIDI file.
type standard struct {
	file       []byte
	resolution int64 // Pulses in a quarter note.
	tracks     []track
	pulse      int64
	title      string
	copyright  string
}

const (
	standardHeader = "MThd\x00\x00\x00\x06"
	chunkHeader    = 8
)

func probeStandard(start []byte) int {
	if bytes.HasPrefix(start, []byte(standardHeader)) || len(start) >= 12 && string(start[:4]) == "RIFF" && string(start[8:12]) == "RMID" {
		return avformat.ProbeScoreMax
	}
	return 0
}

// openStandard reads the header and finds the tracks.
//
// Parameters:
//   - in: the input.
func openStandard(in *avformat.Input, _ *avutil.Options) (avformat.Demuxer, error) {
	file, err := readFile(in)
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(file, []byte("RIFF")) {
		file = findRIFFData(file)
	}
	const headerSize = chunkHeader + 6
	if len(file) < headerSize || !bytes.HasPrefix(file, []byte(standardHeader)) {
		return nil, errStandard
	}
	kind, count := binary.BigEndian.Uint16(file[8:]), binary.BigEndian.Uint16(file[10:])
	resolution := binary.BigEndian.Uint16(file[12:])
	switch {
	case kind > 1:
		return nil, fmt.Errorf("MIDI files of type %d: %w", kind, avutil.ErrUnsupported)
	case kind == 0 && count != 1 || resolution == 0:
		return nil, errStandard
	case resolution&0x8000 != 0:
		return nil, fmt.Errorf("MIDI files with SMPTE times: %w", avutil.ErrUnsupported)
	}
	m := &standard{file: file, resolution: int64(resolution), tracks: make([]track, count)}
	position := headerSize
	for i := range m.tracks {
		for isTrack := false; !isTrack; {
			if position+chunkHeader > len(file) {
				return nil, errStandard
			}
			isTrack = string(file[position:position+4]) == "MTrk"
			size := int(binary.BigEndian.Uint32(file[position+4:]))
			position += chunkHeader
			if isTrack {
				m.tracks[i].start, m.tracks[i].size = position, size
			}
			position += size
		}
	}
	d, err := open(in, m, true)
	if m.title != "" {
		in.Metadata.Set("title", m.title)
	}
	if m.copyright != "" {
		in.Metadata.Set("copyright", m.copyright)
	}
	return d, err
}

// findRIFFData returns the MIDI file in a RIFF file. The result is nil if there is none.
//
// Parameters:
//   - file: the RIFF file.
func findRIFFData(file []byte) []byte {
	for rest := file[min(12, len(file)):]; len(rest) >= chunkHeader; {
		size := int(binary.LittleEndian.Uint32(rest[4:]))
		name := string(rest[:4])
		rest = rest[chunkHeader:]
		if name == "data" {
			return rest
		}
		rest = rest[min(size, len(rest)):]
	}
	return nil
}

// restart implements [music].
func (m *standard) restart(c *clock) error {
	const usualQuarters = 2 // The number of quarter notes in a second.
	*c, m.pulse = clock{rate: m.resolution * usualQuarters, divider: 1}, 0
	for i := range m.tracks {
		t := &m.tracks[i]
		start := min(t.start, len(m.file))
		// The first event cannot use the previous status. The status for a tuning has no data, which causes an error.
		t.rest, t.next, t.status = m.file[start:min(start+t.size, len(m.file))], 0, tuneMessage
		if err := t.readDelay(); err != nil {
			return err
		}
	}
	return nil
}

// readNumber removes a number with a variable length from the start of the data.
//
// Parameters:
//   - data: the data.
func readNumber(data *[]byte) (number int, ok bool) {
	for i, v := range (*data)[:min(4, len(*data))] {
		number = number<<7 | int(v&0x7F)
		if v&0x80 == 0 {
			*data = (*data)[i+1:]
			return number, true
		}
	}
	return 0, false
}

// readDelay reads the time until the next event.
func (t *track) readDelay() error {
	if len(t.rest) == 0 {
		t.next = trackEnd
		return nil
	}
	delay, ok := readNumber(&t.rest)
	if !ok {
		return errStandard
	}
	t.next += int64(delay)
	return nil
}

// step implements [music].
func (m *standard) step(c *clock, emit func(message []byte)) error {
	next := int64(trackEnd)
	for i := range m.tracks {
		t := &m.tracks[i]
		for t.next <= m.pulse {
			if err := m.readEvent(t, c, emit); err != nil {
				return err
			}
			if err := t.readDelay(); err != nil {
				return err
			}
		}
		next = min(next, t.next)
	}
	if next == trackEnd {
		return io.EOF
	}
	c.advance(next - m.pulse)
	m.pulse = next
	return nil
}

// readEvent reads an event of a track.
//
// Parameters:
//   - t: the track.
//   - c: the clock.
//   - emit: the function gets the MIDI message, if the event contains one.
func (m *standard) readEvent(t *track, c *clock, emit func(message []byte)) error {
	if len(t.rest) == 0 {
		return errStandard
	}
	status, hasStatus := t.rest[0], t.rest[0]&0x80 != 0
	if hasStatus {
		t.rest = t.rest[1:]
	} else {
		status = t.status
	}
	size := 2
	switch {
	case status == metaEvent, status == exclusiveStart, status == exclusiveContinue:
		if !hasStatus {
			t.rest = t.rest[1:] // The original ignores this byte.
		}
		return m.readLongEvent(t, status, c, emit)
	case status >= 0xF0 && status != positionMessage:
		if size = 0; status == 0xF1 || status == 0xF3 {
			size = 1
		}
	case status&0xF0 == 0xC0, status&0xF0 == 0xD0:
		size = 1
	}
	if len(t.rest) < size || !hasStatus && size == 0 {
		return errStandard
	}
	emit(append([]byte{status}, t.rest[:size]...))
	t.rest = t.rest[size:]
	if status < firstRealTime {
		t.status = status
	}
	return nil
}

// readLongEvent reads an event that contains the number of its bytes.
//
// Parameters:
//   - t: the track.
//   - status: the first byte.
//   - c: the clock.
//   - emit: the function gets the MIDI message, if the event contains one.
func (m *standard) readLongEvent(t *track, status byte, c *clock, emit func(message []byte)) error {
	kind := byte(0)
	if status == metaEvent {
		if len(t.rest) == 0 {
			return errStandard
		}
		kind, t.rest = t.rest[0], t.rest[1:]
	}
	size, ok := readNumber(&t.rest)
	if !ok || size > len(t.rest) {
		return errStandard
	}
	data := t.rest[:size]
	t.rest = t.rest[size:]
	if status == metaEvent {
		return m.useMetaEvent(t, kind, data, c)
	}
	t.status = status
	emit(append([]byte{status}, data...))
	return nil
}

// useMetaEvent uses an event that has no message for the synthesizer.
//
// Parameters:
//   - t: the track.
//   - kind: the type of the event.
//   - data: the data.
//   - c: the clock.
func (m *standard) useMetaEvent(t *track, kind byte, data []byte, c *clock) error {
	const (
		copyrightNotice = 0x02
		trackName       = 0x03
		endOfTrack      = 0x2F
		tempo           = 0x51
		smpteOffset     = 0x54
		timeSignature   = 0x58
	)
	isCorrect := true
	switch kind {
	case copyrightNotice:
		if m.copyright == "" {
			m.copyright = eventText(data)
		}
	case trackName:
		if t == &m.tracks[0] && m.title == "" { // The name of the first track is the name of the music.
			m.title = eventText(data)
		}
	case endOfTrack:
		isCorrect = len(t.rest) == 0
	case tempo:
		if isCorrect = len(data) == 3; isCorrect {
			const slowest, fastest = 20, 250
			quarter := int64(data[0])<<16 | int64(data[1])<<8 | int64(data[2])
			c.change(m.resolution*min(max(60_000_000/max(quarter, 1), slowest), fastest), 60)
		}
	case smpteOffset:
		isCorrect = len(data) == 5
	case timeSignature:
		isCorrect = len(data) == 4
	}
	if !isCorrect {
		return errStandard
	}
	return nil
}

// eventText returns the text of an event. The standard has no rule for the characters. If the text is not UTF-8, the function uses
// ISO 8859-1.
//
// Parameters:
//   - data: the text.
func eventText(data []byte) string {
	if !utf8.Valid(data) {
		if text, err := charset.Decode("ISO-8859-1", data); err == nil {
			return strings.Trim(text, " \x00")
		}
	}
	return strings.Trim(string(data), " \x00")
}
