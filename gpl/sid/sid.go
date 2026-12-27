// Demuxer for music of the Commodore 64
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2000-2004 Simon White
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

// Package sid contains the demuxer for music of the Commodore 64 in the formats PSID and RSID. Such a file has the program
// that plays the music on the real computer. Thus the demuxer has an emulation of the computer, and its packets contain the
// samples of the sound chips.
//
// The emulation follows libsidplayfp 3.2.0 and libresidfp 1.1.0. The package c64 has the computer, and the package residfp has
// the sound chip SID.
package sid

import (
	"errors"
	"fmt"
	"io"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avformat"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpl/sid/c64"
)

func init() {
	avformat.RegisterDemuxer(&avformat.DemuxerDescriptor{
		Descriptor: avformat.Descriptor{
			Name: "sid", LongName: "Commodore 64 music (PSID and RSID)", Extensions: []string{"sid", "psid", "rsid"},
			Options: []string{
				"track_index", "sample_rate", "song_duration", "video_standard", "sid_model", "kernal_rom", "basic_rom", "character_rom",
			},
		},
		Probe: probe, Open: open,
	})
}

const (
	usualRate      = 48000
	usualDuration  = 210 * 1_000_000 // Microseconds.
	packetSamples  = 1024
	bytesPerSample = 2
)

// probe finds files with the correct start.
//
// Parameters:
//   - start: the first bytes of the file.
func probe(start []byte) int {
	if len(start) < 6 || string(start[:4]) != magicPSID && string(start[:4]) != magicRSID {
		return 0
	}
	if start[4] != 0 || start[5] == 0 || start[5] > 5 {
		return 0
	}
	return avformat.ProbeScoreMax
}

// demuxer plays a song.
type demuxer struct {
	in            *avformat.Input
	tune          *tune
	song          int
	configuration configuration
	player        *player
	next, end     int64 // The times of the next packet and of the end, in samples. If the music has no end, end is negative.
}

// open reads the file and starts a song.
//
// Parameters:
//   - in: the input.
//   - options: the options of the user.
func open(in *avformat.Input, options *avutil.Options) (avformat.Demuxer, error) {
	c := configure(options)
	song, duration := options.Int("track_index", 0, 0, mostSongs), options.Duration("song_duration", -1)
	if err := options.Err(); err != nil {
		return nil, err
	}
	file := make([]byte, mostFileSize+1)
	file = file[:in.Reader.Read(file)]
	if err := in.Reader.Err(); err != nil {
		return nil, err
	}
	t, err := parse(file)
	if err != nil {
		return nil, err
	}
	if t.environment == environmentBasic && (len(c.rom.Basic) == 0 || len(c.rom.Kernal) == 0) {
		return nil, fmt.Errorf("the program is in the language BASIC, thus the options basic_rom and kernal_rom are necessary: %w",
			avutil.ErrUnsupported)
	}
	if song == 0 {
		song = t.first
	}
	if song > t.songs {
		return nil, fmt.Errorf("the song %d does not exist, because the file has only %d songs", song, t.songs)
	}
	if duration < 0 {
		duration = usualDuration
		if song <= len(t.durations) && t.durations[song-1] != 0 {
			duration = t.durations[song-1] * 1000
		}
	}
	d := &demuxer{in: in, tune: t, song: song, configuration: c}
	if d.player, err = newPlayer(t, song, &d.configuration); err != nil {
		return nil, err
	}
	d.addStream(duration)
	return d, nil
}

// configure reads the options for the computer.
//
// Parameters:
//   - options: the options of the user.
func configure(options *avutil.Options) configuration {
	c := configuration{
		rate: options.Int("sample_rate", usualRate, 8000, 192000), usualStandard: needsFirst, usualModel: needsSecond,
		forcedStandard: avutil.Choice(options, "video_standard", unknown, map[string]requirement{
			"auto": unknown, "pal": needsFirst, "ntsc": needsSecond,
		}),
		forcedModel: avutil.Choice(options, "sid_model", unknown, map[string]requirement{
			"auto": unknown, "6581": needsFirst, "8580": needsSecond,
		}),
	}
	for _, image := range []struct {
		option string
		data   *[]uint8
		size   int
	}{
		{"kernal_rom", &c.rom.Kernal, c64.KernalSize},
		{"basic_rom", &c.rom.Basic, c64.BasicSize},
		{"character_rom", &c.rom.Characters, c64.CharactersSize},
	} {
		*image.data = avutil.Option(options, image.option, nil, func(name string) ([]uint8, error) { return readROM(name, image.size) })
	}
	return c
}

// readROM reads the image of a ROM.
//
// Parameters:
//   - name: the address of the file.
//   - size: the correct size.
func readROM(name string, size int) ([]uint8, error) {
	file, err := avformat.OpenResource(name, false)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, int64(size)+1))
	if err != nil {
		return nil, err
	}
	if len(data) != size {
		return nil, invalid("the image does not have %d bytes", size)
	}
	return data, nil
}

// addStream adds the stream and the metadata.
//
// Parameters:
//   - duration: the duration in microseconds, or 0 if the music has no end.
func (d *demuxer) addStream(duration int64) {
	p := avcodec.Parameters{Type: avcodec.Audio, ID: avcodec.PCMS16LE, SampleRate: d.configuration.rate}
	p.Layout = avutil.Mono
	if d.player.channels() == 2 {
		p.Layout = avutil.Stereo
	}
	p.BlockAlign = bytesPerSample * p.Layout.Channels
	s := d.in.AddStream(p, avutil.Rational{Num: 1, Den: p.SampleRate})
	s.Start, d.end = 0, -1
	if duration > 0 {
		d.end = avutil.Rescale(duration, int64(p.SampleRate), 1_000_000, avutil.RoundNearest)
		s.Duration = d.end
	}
	for _, text := range []struct{ key, value string }{
		{"title", d.tune.title}, {"artist", d.tune.author}, {"copyright", d.tune.released},
	} {
		if text.value != "" {
			d.in.Metadata.Set(text.key, text.value)
		}
	}
	d.in.Metadata.Set("track", fmt.Sprintf("%d/%d", d.song, d.tune.songs))
}

// ReadPacket implements [avformat.Demuxer].
func (d *demuxer) ReadPacket(p *avcodec.Packet) error {
	count := int64(packetSamples)
	if d.end >= 0 {
		count = min(count, d.end-d.next)
	}
	if count <= 0 {
		return io.EOF
	}
	err := d.player.read(int(count), func(size int) []uint8 {
		p.Allocate(size)
		return p.Data
	})
	if err != nil {
		// A real computer is silent here, or it continues with the last tone.
		d.in.Warn(err.Error())
		return io.EOF
	}
	count = int64(len(p.Data) / (bytesPerSample * d.player.channels()))
	p.PTS, p.DTS, p.Duration, p.Key, p.Position = d.next, d.next, count, true, -1
	d.next += count
	return nil
}

// Seek implements [avformat.Seeker]. The computer must calculate all the music before the time.
func (d *demuxer) Seek(s *avformat.Stream, time int64, flags avformat.SeekFlags) error {
	if flags&avformat.SeekByte != 0 {
		return errors.New("the music has no positions in bytes")
	}
	if d.end >= 0 {
		time = min(time, d.end)
	}
	if time = max(time, 0); time < d.next {
		player, err := newPlayer(d.tune, d.song, &d.configuration)
		if err != nil {
			return err
		}
		d.player, d.next = player, 0
	}
	for d.next < time {
		var p avcodec.Packet
		end := d.end
		d.end = time
		err := d.ReadPacket(&p)
		d.end = end
		if err != nil {
			return err
		}
	}
	d.in.SetNextTimes(s, d.next)
	return nil
}
