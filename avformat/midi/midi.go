// Time and messages that the music demuxers have in common
//
// Copyright (C) 2007-2017 Rémi Denis-Courmont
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

// Ported to Go from modules/demux/smf.c and modules/demux/dmxmus.c in VLC 4.0.

// Package midi contains the demuxers for music that is a list of notes: Standard MIDI files, and the music of Doom. A packet
// contains one MIDI message. Between the messages, the demuxers send a clock message each 10 ms. Thus the synthesizer can make
// sound while there are no messages.
package midi

import (
	"errors"
	"fmt"
	"io"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	clockMessage  = 0xF9
	clockInterval = 10_000                    // Microseconds.
	mostTime      = 7 * 24 * 3600 * 1_000_000 // Microseconds. A longer file is not correct.
	mostFileSize  = 1 << 30
	codec         = avcodec.ID("midi")
	sampleRate    = 44100
)

// clock changes the time of the music to microseconds.
type clock struct {
	rate, divider int64 // The music has rate/divider units of time in a second.
	time          int64
	remainder     int64 // The part of the time that is less than 1 µs. The unit is 1/rate µs.
}

// change changes the speed.
//
// Parameters:
//   - rate, divider: refer to [clock].
func (c *clock) change(rate, divider int64) {
	c.remainder = c.remainder * rate / c.rate
	c.rate, c.divider = rate, divider
}

// advance increases the time.
//
// Parameters:
//   - count: the number of units of time of the music.
func (c *clock) advance(count int64) {
	total := count*1_000_000*c.divider + c.remainder
	c.time, c.remainder = c.time+total/c.rate, total%c.rate
}

// music is a list of notes. Each file format has a different type.
type music interface {
	// restart goes to the start.
	//
	// Parameters:
	//   - c: the clock. The function sets it to the start.
	restart(c *clock) error

	// step gives the messages for the present time and moves the clock to the time of the next messages. The error io.EOF
	// tells that there are no more messages.
	//
	// Parameters:
	//   - c: the clock.
	//   - emit: the function gets each message.
	step(c *clock, emit func(message []byte)) error
}

// demuxer gives the messages of a piece of music.
type demuxer struct {
	music
	clock       clock
	tick        int64 // The time of the next clock message in microseconds.
	isTickFirst bool  // At the same time, the clock message is before the other messages.

	queue  [][]byte
	at     int64 // The time of the messages in the queue.
	result error // The error after the messages in the queue.
}

// readFile returns all bytes from the present position to the end of the file.
//
// Parameters:
//   - in: the input.
func readFile(in *avformat.Input) ([]byte, error) {
	var data []byte
	buffer := make([]byte, 1<<16)
	for {
		n := in.Reader.Read(buffer)
		if data = append(data, buffer[:n]...); n < len(buffer) {
			return data, in.Reader.Err()
		}
		if len(data) > mostFileSize {
			return nil, fmt.Errorf("the file is too large for music: %w", avutil.ErrInvalidData)
		}
	}
}

// open makes a demuxer and the stream. It also finds the duration.
//
// Parameters:
//   - in: the input.
//   - m: the music.
//   - isTickFirst: refer to [demuxer].
func open(in *avformat.Input, m music, isTickFirst bool) (avformat.Demuxer, error) {
	d := &demuxer{music: m, isTickFirst: isTickFirst}
	if err := d.restart(&d.clock); err != nil {
		return nil, err
	}
	for d.advance(func([]byte) {}) == nil {
	}
	p := avcodec.Parameters{Type: avcodec.Audio, ID: codec, SampleRate: sampleRate, SampleFormat: avutil.SampleFloat}
	p.Layout.Channels = 2
	s := in.AddStream(p, avutil.Microseconds)
	s.Start, s.Duration = 0, d.clock.time
	in.SetDuration(d.clock.time)
	d.clock = clock{}
	return d, d.restart(&d.clock)
}

// advance calls step and makes sure that the time is possible.
//
// Parameters:
//   - emit: the function gets each message.
func (d *demuxer) advance(emit func(message []byte)) error {
	if err := d.step(&d.clock, emit); err != nil {
		return err
	}
	if d.clock.time > mostTime {
		return fmt.Errorf("the music is too long: %w", avutil.ErrInvalidData)
	}
	return nil
}

// ReadPacket implements [avformat.Demuxer].
func (d *demuxer) ReadPacket(p *avcodec.Packet) error {
	for len(d.queue) == 0 {
		if d.result != nil {
			return d.result
		}
		if d.tick < d.clock.time || d.isTickFirst && d.tick == d.clock.time {
			d.queue, d.at = append(d.queue, []byte{clockMessage}), d.tick
			d.tick += clockInterval
			break
		}
		d.at = d.clock.time
		d.result = d.advance(func(message []byte) { d.queue = append(d.queue, message) })
	}
	message := d.queue[0]
	d.queue = d.queue[1:]
	p.Allocate(len(message))
	copy(p.Data, message)
	p.PTS, p.DTS, p.Key, p.Position = d.at, d.at, true, -1
	return nil
}

// Seek implements [avformat.Seeker]. It goes to the nearest clock message before the time. The first messages after it are all
// messages from the skipped part that are not notes, because they select the instruments. VLC does not send them.
func (d *demuxer) Seek(_ *avformat.Stream, time int64, _ avformat.SeekFlags) error {
	d.queue, d.result, d.clock, d.tick = nil, nil, clock{}, 0
	if err := d.restart(&d.clock); err != nil {
		return err
	}
	for d.clock.time < time && d.result == nil {
		d.result = d.advance(func(message []byte) {
			const lastNoteMessage = 0xAF
			if message[0] > lastNoteMessage {
				d.queue = append(d.queue, message)
			}
		})
	}
	if d.result != nil && !errors.Is(d.result, io.EOF) {
		return d.result
	}
	d.tick = d.clock.time / clockInterval * clockInterval
	d.at = d.tick
	return nil
}
