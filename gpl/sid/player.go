// Player for tunes of the Commodore 64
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

// Ported to Go from player.cpp in libsidplayfp 3.2.0.

package sid

import (
	"github.com/avsuite-go/ffmpeg/gpl/sid/c64"
	"github.com/avsuite-go/ffmpeg/gpl/sid/residfp"
)

// powerOnEvents is the number of events between the start of the computer and the start of the tune. The original adds a random
// number, which is always 0 here. Thus the samples are always the same.
const powerOnEvents = 3 * 8000

// configuration has the choices of the user.
type configuration struct {
	rate                          int
	usualStandard, forcedStandard requirement
	usualModel, forcedModel       requirement
	rom                           c64.ROM
}

// player plays one song.
type player struct {
	machine *c64.Machine
	mixer   *mixer
}

// newPlayer starts a song.
//
// Parameters:
//   - t: the tune.
//   - song: the number of the song from 1.
//   - c: the choices of the user.
func newPlayer(t *tune, song int, c *configuration) (*player, error) {
	standard := t.standard.resolve(c.usualStandard, c.forcedStandard)
	clockRate := standards[standard].ClockRate()
	p := &player{machine: c64.New(standards[standard], c.rom), mixer: newMixer(len(t.extra)+1, t.pans)}
	for i, model := range t.chipModels(c.usualModel, c.forcedModel) {
		address := uint16(firstChip)
		if i > 0 {
			address = t.extra[i-1].address
		}
		// The original uses a number with 32 bits for the clock rate.
		if err := p.machine.AddChip(residfp.New(models[model], float64(float32(clockRate)), float64(c.rate)), address); err != nil {
			return nil, invalid("%w", err)
		}
	}
	p.machine.PowerOn(powerOnEvents)
	start, err := install(p.machine, t, song, standard)
	if err != nil {
		return nil, err
	}
	p.machine.Start(start)
	return p, nil
}

// channels returns the number of speakers.
func (p *player) channels() int { return len(p.mixer.gains) }

// read returns the next samples. It returns fewer samples if the program ends.
//
// Parameters:
//   - samples: the number of samples for each speaker.
//   - allocate: returns the memory for a number of bytes.
func (p *player) read(samples int, allocate func(size int) []uint8) error {
	chips, err := p.machine.Run(samples)
	if err != nil && (len(chips) == 0 || len(chips[0]) == 0) {
		return err
	}
	p.mixer.mix(allocate(2*p.channels()*len(chips[0])), chips)
	return nil
}
