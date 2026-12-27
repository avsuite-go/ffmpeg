// System messages
//
// Copyright (C) 2003 Peter Hanappe and others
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

// Ported to Go from src/synth/fluid_synth.c in FluidSynth 2.6.4.

package midisynth

// These are parts of the system messages.
const (
	systemUniversal     = 0x7E
	systemUniversalNow  = 0x7F // The message also changes the notes that play.
	systemRoland        = 0x41
	systemYamaha        = 0x43
	systemAllDevices    = 0x7F
	systemDevice        = 0x10
	systemTuning        = 0x08
	systemGeneral       = 0x09
	systemRolandGS      = 0x42
	systemRolandSetData = 0x12
	systemYamahaXG      = 0x4C
)

// Send uses a MIDI message.
//
// Parameters:
//   - message: the message. It starts with the byte for its type.
func (s *Synth) Send(message []byte) {
	if len(message) == 0 {
		return
	}
	var values [2]int
	for i, v := range message[1:min(len(message), 3)] {
		values[i] = int(v & 0x7F)
	}
	first, second := values[0], values[1]
	channel := int(message[0] & 15)
	switch message[0] >> 4 {
	case 0x8:
		s.NoteOff(channel, first)
	case 0x9:
		s.NoteOn(channel, first, second)
	case 0xA:
		s.KeyPressure(channel, first, second)
	case 0xB:
		s.Control(channel, first, second)
	case 0xC:
		s.Program(channel, first)
	case 0xD:
		s.ChannelPressure(channel, first)
	case 0xE:
		s.PitchBend(channel, second<<7|first)
	case 0xF:
		switch last := len(message) - 1; {
		case message[0] == 0xFF:
			s.Reset()
		case message[0] == 0xF0 && message[last] == 0xF7:
			s.System(message[1:last])
		}
	}
}

// System uses a system message. The function ignores the messages that it does not know.
//
// Parameters:
//   - message: the message without the first byte 0xF0 and the last byte 0xF7.
func (s *Synth) System(message []byte) {
	if len(message) < 4 || message[1] != systemDevice && message[1] != systemAllDevices {
		return
	}
	isUniversal := message[0] == systemUniversal || message[0] == systemUniversalNow
	switch {
	case isUniversal && message[2] == systemTuning:
		s.systemTuning(message[3], message[4:], message[0] == systemUniversalNow)
	case message[0] == systemUniversal && message[2] == systemGeneral:
		switch message[3] {
		case 1:
			s.resetTo(bankGM)
		case 3:
			s.resetTo(bankGM2)
		}
	case message[0] == systemRoland && message[2] == systemRolandGS && message[3] == systemRolandSetData:
		s.systemRoland(message[4:])
	case message[0] == systemYamaha && message[2] == systemYamahaXG:
		// The data after the address must be one byte with the value 0.
		m := message[3:]
		if len(m) == 4 && m[0] == 0 && m[1] == 0 && (m[2] == 0x7E || m[2] == 0x7F) && m[3] == 0 {
			s.resetTo(bankXG)
		}
	}
}

// resetTo sets the state at the start with a different operation of the bank messages.
//
// Parameters:
//   - style: the operation of the bank messages.
func (s *Synth) resetTo(style bankStyle) {
	s.banks = style
	s.Reset()
}

// areData tells if all bytes are in the range for data.
//
// Parameters:
//   - values: the bytes.
func areData(values []byte) bool {
	for _, v := range values {
		if v&0x80 != 0 {
			return false
		}
	}
	return true
}

// systemRoland uses a message that changes a value in the memory of a Roland GS synthesizer.
//
// Parameters:
//   - message: an address with 3 bytes, the data and a check value.
func (s *Synth) systemRoland(message []byte) {
	last := len(message) - 1
	if last != 4 || message[3]&0x80 != 0 {
		return // The function knows only messages with one byte of data.
	}
	// The original adds signed bytes, which has no effect on the lowest 7 bits.
	sum := byte(0)
	for _, v := range message[:last] {
		sum += v
	}
	if -sum&0x7F != message[last] {
		return
	}
	value := message[3]
	switch address := [3]byte(message); {
	case address == [3]byte{0x40, 0, 0x7F}:
		switch value {
		case 0:
			s.resetTo(bankGS)
		case 0x7F:
			s.resetTo(bankGM)
		}
	case address == [3]byte{0, 0, 0x7F}:
		if value <= 1 {
			s.resetTo(bankGS)
		}
	case s.banks == bankGS && address[0] == 0x40 && address[1]&0xF0 == 0x10 && address[2] == 0x15 && value <= 2:
		// The message tells if a part plays drums. Part 0 is the channel for drums, and parts 1 to 9 are the channels before it.
		part := int(address[1] & 15)
		switch {
		case part == 0:
			part = drumChannel
		case part <= drumChannel:
			part--
		}
		c := s.channels[part]
		c.isDrum, c.bank = value != 0, 0
		if c.isDrum {
			c.bank = drumBank
		}
		s.resetControls(c)
		s.Program(part, 0)
	}
}

// systemTuning uses a message from the tuning standard of MIDI.
//
// Parameters:
//   - kind: the type of the message.
//   - message: the data.
//   - now: change the notes that play.
func (s *Synth) systemTuning(kind byte, message []byte, now bool) {
	const (
		tuneNotes       = 2
		tuneNotesInBank = 7
		tuneOctave      = 8
		tuneOctaveFine  = 9
		noteSize        = 4
		octaveHeader    = 3
	)
	switch kind {
	case tuneNotes, tuneNotesInBank:
		bank := 0
		if kind == tuneNotesInBank {
			if len(message) == 0 || message[0]&0x80 != 0 {
				return
			}
			bank, message = int(message[0]), message[1:]
		}
		if len(message) < 2+noteSize || !areData(message) || len(message) != 2+int(message[1])*noteSize {
			return
		}
		s.tuneNotes(bank, int(message[0]), message[2:], now)
	case tuneOctave, tuneOctaveFine:
		size := int(kind - tuneOctave + 1) // The number of bytes for each note.
		if len(message) != octaveHeader+12*size || !areData(message) {
			return
		}
		t := newTuning()
		for key := range t {
			value := message[octaveHeader+key%12*size:]
			if size == 1 {
				t[key] += float64(int(value[0]) - 64)
			} else {
				t[key] += float64(float64(int(value[0])<<7|int(value[1])-8192) * (200. / 16384))
			}
		}
		s.setTuning(0, 0, t, now)
		channels := int(message[0]&3)<<14 | int(message[1])<<7 | int(message[2])
		for i, c := range s.channels {
			if channels>>i&1 != 0 {
				s.selectTuning(c, 0, 0, now)
			}
		}
	}
}

// tuneNotes changes the pitches of some keys in a tuning.
//
// Parameters:
//   - bank: the bank of the tuning.
//   - program: the program of the tuning.
//   - notes: for each note, the key, the semitone and 14 bits for the part of a semitone.
//   - now: change the notes that play.
func (s *Synth) tuneNotes(bank, program int, notes []byte, now bool) {
	t := newTuning()
	if old := s.tunings[[2]int{bank, program}]; old != nil {
		*t = *old
	}
	isChanged := false
	for ; len(notes) > 0; notes = notes[4:] {
		semitone, part := int(notes[1]), int(notes[2])<<7|int(notes[3])
		if semitone == 0x7F && part == 1<<14-1 {
			continue // This value means that the pitch does not change.
		}
		t[notes[0]] = float64(float64(semitone)*100) + float64(float64(part)*100/16384)
		isChanged = true
	}
	if isChanged {
		s.setTuning(bank, program, t, now)
	}
}
