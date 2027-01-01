// The supplemental messages in the stream of the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/sei.h and encoder/sei.cpp in x265 4.2, commit e444744c.

package x265

import (
	"encoding/binary"
	"fmt"
)

// These are the types of the messages.
const (
	messageBufferingPeriod   = 0
	messagePictureTiming     = 1
	messageRegistered        = 4 // Data with the format of the recommendation ITU-T T.35.
	messageUnregistered      = 5 // Data with an identifier of 16 bytes.
	messageRecoveryPoint     = 6
	messageActiveSets        = 129
	messagePictureHash       = 132
	messageMasteringDisplay  = 137
	messageContentLight      = 144
	messageTransferPreferred = 147
)

// messageID is the identifier of the messages with the settings of the encoder and with data from the caller.
var messageID = [16]byte{0x2C, 0xA2, 0xDE, 0x09, 0xB5, 0x17, 0x47, 0xDB, 0xBB, 0x55, 0xA4, 0xFE, 0x7F, 0xC2, 0xFC, 0x4E}

// bufferingPeriod has the delays at the start of a sequence.
type bufferingPeriod struct {
	concatenation bool
	delayDelta    int
	delay         int
	offset        int
}

// pictureTiming has the time of a picture.
type pictureTiming struct {
	structure    int
	progressive  bool
	removalDelay int
	outputDelay  int
}

// streamWriter writes the units and the messages of one picture.
type streamWriter struct {
	list   unitList
	bits   bitstream
	single bool // Put all messages before the picture into one unit.
}

// message writes a message.
//
// Parameters:
//   - unitKind: The type of the unit for the message.
//   - layer: The number of the temporal layer plus 1.
//   - kind: The type of the message.
//   - write: The function that writes the data of the message.
func (w *streamWriter) message(unitKind, layer, kind int, write func(b *bitstream)) {
	var data bitstream
	write(&data)
	if data.count != 0 {
		data.align()
	}
	if !w.single {
		w.bits.reset()
	}
	for _, v := range [2]int{kind, len(data.bytes)} {
		for ; v >= 255; v -= 255 {
			w.bits.write(255, 8)
		}
		w.bits.write(uint32(v), 8)
	}
	w.bits.bytes = append(w.bits.bytes, data.bytes...)
	if !w.single {
		w.bits.align()
		w.list.add(unitKind, w.bits.bytes, layer)
	}
}

// prefix writes a message that goes before the picture.
//
// Parameters:
//   - layer, kind, write: Refer to message.
func (w *streamWriter) prefix(layer, kind int, write func(b *bitstream)) {
	w.message(nalPrefixSEI, layer, kind, write)
}

// unit writes a unit that is not a message.
//
// Parameters:
//   - kind: The type of the unit.
//   - write: The function that writes the data.
func (w *streamWriter) unit(kind int, write func(b *bitstream)) {
	w.bits.reset()
	write(&w.bits)
	w.bits.align()
	w.list.add(kind, w.bits.bytes, 1)
}

// addBytes adds complete bytes.
//
// Parameters:
//   - data: The bytes. The bits before them must fill complete bytes.
func (b *bitstream) addBytes(data []byte) { b.bytes = append(b.bytes, data...) }

// writeActiveSets writes the message about the parameter sets that the pictures use.
func (b *bitstream) writeActiveSets() {
	b.write(0, 4)
	b.flag(true)
	b.flag(true)
	b.unsigned(0)
	b.unsigned(0)
}

// writeBufferingPeriod writes the message about the delays at the start of a sequence.
//
// Parameters:
//   - m: The delays.
//   - r: The description of the buffer of the decoder.
func (b *bitstream) writeBufferingPeriod(m *bufferingPeriod, r *bufferInfo) {
	b.unsigned(0)
	b.flag(false)
	b.flag(m.concatenation)
	b.write(uint32(m.delayDelta-1), r.removalLength)
	b.write(uint32(m.delay), r.initialRemovalLength)
	b.write(uint32(m.offset), r.initialRemovalLength)
}

// writePictureTiming writes the message about the time of a picture.
//
// Parameters:
//   - m: The time.
//   - d: The data that tells a decoder how to show the pictures.
func (b *bitstream) writePictureTiming(m *pictureTiming, d *displayInfo) {
	if d.fieldInfoPresent {
		b.write(uint32(m.structure), 4)
		b.write(uint32(toInt(m.progressive)), 2)
		b.flag(false)
	}
	if d.bufferPresent {
		b.write(uint32(m.removalDelay-1)&(1<<d.buffer.removalLength-1), d.buffer.removalLength)
		b.write(uint32(m.outputDelay)&(1<<d.buffer.outputLength-1), d.buffer.outputLength)
	}
}

// writeRecoveryPoint writes the message about a picture where a decoder can start.
func (b *bitstream) writeRecoveryPoint() {
	b.signed(0)
	b.flag(true)
	b.flag(false)
}

// writeContentLight writes the message about the brightness of the pictures.
//
// Parameters:
//   - p: The settings.
func (b *bitstream) writeContentLight(p *Parameters) {
	b.write(uint32(p.MaxCLL)&0xffff, 16)
	b.write(uint32(p.MaxFALL)&0xffff, 16)
}

// masteringDisplay has the values of the display that the makers of the video used.
type masteringDisplay struct {
	primaries [3][2]uint16 // Green, blue and red.
	white     [2]uint16
	high, low uint32
}

// parse reads the values from a text. It returns false if the text is not correct.
//
// Parameters:
//   - text: The text.
func (m *masteringDisplay) parse(text string) bool {
	var v [10]uint64
	n, _ := fmt.Sscanf(text, "G(%d,%d)B(%d,%d)R(%d,%d)WP(%d,%d)L(%d,%d)",
		&v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7], &v[8], &v[9])
	// A larger value loses its high bits, as in the C program.
	for i := range m.primaries {
		m.primaries[i] = [2]uint16{uint16(v[2*i]), uint16(v[2*i+1])}
	}
	m.white, m.high, m.low = [2]uint16{uint16(v[6]), uint16(v[7])}, uint32(v[8]), uint32(v[9])
	return n == 10
}

// writeMasteringDisplay writes the message about the display of the makers of the video.
//
// Parameters:
//   - m: The values.
func (b *bitstream) writeMasteringDisplay(m *masteringDisplay) {
	data := make([]byte, 24)
	binary.Encode(data, binary.BigEndian, m)
	b.addBytes(data)
}
