// Decoder that makes sound from MIDI messages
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

// Ported to Go from modules/codec/fluidsynth.c in VLC 4.0.

// Package midi contains a decoder that plays MIDI messages with the sounds of a SoundFont file.
package midi

import (
	"errors"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/audiodec"
	"github.com/avsuite-go/ffmpeg/internal/midisynth"
)

func init() {
	audiodec.Register(audiodec.Codec{
		Name: "midi", LongName: "MIDI synthesizer (SoundFont)", New: newDecoder,
		Options: []string{"soundfont", "synth_chorus", "synth_gain", "synth_polyphony", "synth_reverb", "synth_sample_rate"},
	})
}

// second is the number of units of time in a second.
const second = 1_000_000

// decoder plays the messages and makes the samples up to the time of each message.
type decoder struct {
	audiodec.Base
	synth *midisynth.Synth
	start int64 // The time of the first message in microseconds, or avutil.NoTimestamp.
	count int64 // The number of samples after start.
}

// newDecoder makes a synthesizer and loads the sounds.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the decoder.
func newDecoder(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
	config := midisynth.Config{
		Rate:      options.Int("synth_sample_rate", 44100, 22050, 96000),
		Polyphony: options.Int("synth_polyphony", 256, 1, 65535),
		Gain:      options.Float("synth_gain", 0.5, 0, 10),
		Chorus:    options.Bool("synth_chorus", true),
		Reverb:    options.Bool("synth_reverb", true),
	}
	name := options.String("soundfont", "")
	if err := options.Err(); err != nil {
		return nil, err
	}
	font, err := loadSounds(name)
	if err != nil {
		return nil, err
	}
	d := &decoder{Base: audiodec.NewBase(stream, avutil.SampleFloat), synth: midisynth.New(font, config), start: avutil.NoTimestamp}
	d.Stream.SampleRate, d.Stream.Layout = config.Rate, avutil.ChannelLayout{Channels: 2}
	if d.Stream.TimeBase.Num == 0 {
		d.Stream.TimeBase = avutil.Microseconds
	}
	return d, nil
}

// end returns the time of the end of the last frame in microseconds.
func (d *decoder) end() int64 { return d.start + d.count*second/int64(d.Stream.SampleRate) }

// Decode implements [avcodec.Decoder]. The synthesizer uses the message, and then the decoder makes the samples before it. Thus a
// message can start up to one frame too early, as in VLC.
func (d *decoder) Decode(p *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if p == nil || len(p.Data) == 0 || p.PTS == avutil.NoTimestamp {
		return nil
	}
	time := avutil.RescaleTime(p.PTS, d.Stream.TimeBase, avutil.Microseconds)
	if d.start == avutil.NoTimestamp {
		d.start = time
	}
	start := d.end()
	if time < start {
		return errors.New("the MIDI message is too late")
	}
	d.synth.Send(p.Data)
	count := min((time-start)*int64(d.Stream.SampleRate)/second, int64(maxGap*d.Stream.SampleRate))
	if count == 0 {
		return nil
	}
	f := d.NewFrame(int(count))
	d.synth.Render(avutil.View[float32](f.Data[0])[:2*count])
	d.count += count
	from := avutil.RescaleTime(start, avutil.Microseconds, d.Stream.TimeBase)
	return d.Send(emit, from, avutil.RescaleTime(d.end(), avutil.Microseconds, d.Stream.TimeBase)-from)
}

// maxGap is the maximum length of a frame in seconds. The demuxers send a message each 10 ms.
const maxGap = 10

// Flush implements [avcodec.Flusher]. It releases all keys.
func (d *decoder) Flush() {
	d.start, d.count = avutil.NoTimestamp, 0
	d.synth.ResetPrograms()
	for channel := range midisynth.ChannelCount {
		for key := range 128 {
			d.synth.NoteOff(channel, key)
		}
	}
}
