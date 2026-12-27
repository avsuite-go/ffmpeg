// Driver that starts the program of a tune in the Commodore 64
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

// Ported to Go from psiddrv.cpp, psiddrv.a65, poweron.bin and reloc65.cpp in libsidplayfp 3.2.0.

package sid

import (
	"encoding/binary"
	"slices"

	"github.com/avsuite-go/ffmpeg/gpl/sid/c64"
)

// These are the addresses in the memory of the computer that the player uses.
const (
	programEnd      = 0x2d  // Three pointers to the end of the program follow.
	loadStart       = 0xac  // The pointers to the start and to the end of a file that comes from a disk.
	videoStandard   = 0x2a6 // 1 for PAL, 0 for NTSC.
	vectorInterrupt = 0x314
	vectorStop      = 0x328
	driverArea      = 0x3ff // The size of the area that the operating system uses.
	basicRun        = 0xa7ae
	basicLoop       = 0xa7b1
	basicClear      = 0xa82c
	basicFree       = 0xbf53 // The driver puts instructions into the constants for the function EXP.
	registerA       = 0x30c
	stopKey         = 0xffe1
)

// driver is the program that starts a tune and then calls its play function for each interrupt. Dag Lem and Simon White wrote
// it. The file psiddrv.a65 in libsidplayfp has its source.
var driver = []uint8{
	0x1b, 0x10, 0xc5, 0x10, 0xce, 0x10, 0xce, 0x10, 0x8c, 0x10, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
	0x00, 0x6c, 0x0e, 0x10, 0x6c, 0x0c, 0x10, 0x78, 0xa9, 0x00, 0x8d, 0x1a, 0xd0, 0xad, 0x19, 0xd0, 0x8d, 0x19, 0xd0, 0xa9,
	0x7f, 0x8d, 0x0d, 0xdc, 0x8d, 0x0d, 0xdd, 0xad, 0x0d, 0xdc, 0xad, 0x0d, 0xdd, 0xa9, 0x0f, 0x8d, 0x18, 0xd4, 0xad, 0x12,
	0x10, 0xf0, 0x07, 0xa2, 0x25, 0xa0, 0x40, 0x4c, 0x4a, 0x10, 0xa2, 0x95, 0xa0, 0x42, 0x8e, 0x04, 0xdc, 0x8c, 0x05, 0xdc,
	0xa2, 0x9b, 0xa0, 0x37, 0x4d, 0x13, 0x10, 0x0d, 0x10, 0x10, 0xf0, 0x04, 0xa2, 0x1b, 0xa0, 0x00, 0x8e, 0x11, 0xd0, 0x8c,
	0x12, 0xd0, 0xad, 0x10, 0x10, 0xf0, 0x0a, 0xad, 0x11, 0x10, 0xf0, 0x05, 0xa2, 0xb2, 0x8e, 0x14, 0x03, 0xad, 0x0b, 0x10,
	0xd0, 0x08, 0xa9, 0x81, 0x8d, 0x1a, 0xd0, 0x4c, 0x8c, 0x10, 0xa9, 0x81, 0xa2, 0x01, 0x8d, 0x0d, 0xdc, 0x8e, 0x0e, 0xdc,
	0xad, 0x10, 0x10, 0xd0, 0x02, 0xa9, 0x37, 0x85, 0x01, 0xad, 0x14, 0x10, 0x48, 0xad, 0x0a, 0x10, 0x28, 0x20, 0x18, 0x10,
	0xad, 0x10, 0x10, 0xf0, 0x0a, 0xad, 0x11, 0x10, 0xf0, 0x04, 0xa9, 0x37, 0x85, 0x01, 0x58, 0x4c, 0xaf, 0x10, 0xa5, 0x01,
	0x48, 0xad, 0x11, 0x10, 0x85, 0x01, 0xa9, 0x00, 0x20, 0x15, 0x10, 0x68, 0x85, 0x01, 0xce, 0x19, 0xd0, 0xad, 0x0d, 0xdc,
	0x68, 0xa8, 0x68, 0xaa, 0x68, 0x40, 0x02,
}

const (
	driverOrigin  = 0x1000 // The address for which the driver is made.
	driverVectors = 10     // The size of the vectors at the start of the driver. They are not a part of the program.
	driverLowByte = 113    // The position of the low byte of an address in the driver.
)

// driverAddresses are the positions of the addresses in the driver. They change with the position of the driver in the memory.
var driverAddresses = []int{
	0, 2, 4, 6, 8, 22, 25, 59, 68, 85, 88, 103, 108, 118, 128, 141, 150, 154, 158, 161, 166, 176, 182, 189,
}

// The positions of the vectors in the driver.
const (
	driverStart      = 0
	driverInterrupts = 2 // The vectors for the interrupts IRQ, BRK and NMI.
	driverStop       = 8
)

// These are the values that the driver reads after the vectors.
const (
	valueSong = driverVectors + iota
	valueHasTimer
	valueInit
	_
	valuePlay
	_
	valueInitBanks // The value of the processor port for the init function.
	valuePlayBanks
	valueStandard     // The standard of the computer.
	valueTuneStandard // The standard that the tune needs.
	valueFlags        // The status register for the init function.
)

// values are bytes at an address.
type values struct {
	address int
	data    []uint8
}

// usualValues are the bytes that are not 0 in the memory of a real computer after its start. The addresses are for the
// operating system and for the language BASIC.
var usualValues = []values{
	{0x3, []uint8{0xaa, 0xb1, 0x91, 0xb3, 0x22}}, {0xb, []uint8{0x4c}}, {0xf, []uint8{0x04}},
	{0x16, []uint8{0x19, 0x16, 0x00, 0x0a, 0x76, 0xa3}}, {0x22, []uint8{0x40, 0xa3, 0xb3, 0xbd}},
	{0x2b, []uint8{0x01, 0x08}}, {0x34, []uint8{0xa0}}, {0x38, []uint8{0xa0, 0x00, 0xff}}, {0x42, []uint8{0x08}},
	{0x47, []uint8{0x24}}, {0x53, []uint8{0x03, 0x4c}}, {0x61, []uint8{0x8d, 0x00, 0x00, 0x10}},
	{0x69, []uint8{0x8c, 0xff, 0xa0}},
	{0x71, []uint8{
		0x0a, 0xa3, 0xe6, 0x7a, 0xd0, 0x02, 0xe6, 0x7b, 0xad, 0x00, 0x08, 0xc9, 0x3a, 0xb0, 0x0a, 0xc9,
		0x20, 0xf0, 0xef, 0x38, 0xe9, 0x30, 0x38, 0xe9, 0xd0, 0x60, 0x80, 0x4f, 0xc7, 0x52, 0x58, 0x00,
		0xff,
	}},
	{0x9a, []uint8{0x03}}, {0xb2, []uint8{0x3c, 0x03}},
	{0xc2, []uint8{
		0xa0, 0x30, 0xfd, 0x01, 0x00, 0x00, 0x03, 0x03, 0x03, 0x01, 0x01, 0x00, 0x20, 0x00, 0x00, 0x18,
		0x05, 0x00, 0x00, 0x27, 0x07, 0x0d, 0x00, 0x84, 0x84, 0x84, 0x84, 0x84, 0x84, 0x84, 0x85, 0x85,
		0x85, 0x85, 0x85, 0x85, 0x86, 0x86, 0x86, 0x86, 0x86, 0x86, 0x86, 0x87, 0x87, 0x87, 0x87, 0x87,
		0x87, 0x18, 0xd9, 0x81, 0xeb,
	}},
	{0x282, []uint8{0x08, 0x00, 0xa0, 0x00, 0x0e, 0x00, 0x04, 0x0a, 0x00, 0x04, 0x10, 0x00, 0x00, 0x48, 0xeb}},
	{0x300, []uint8{0x8b, 0xe3, 0x83, 0xa4, 0x7c, 0xa5, 0x1a, 0xa7, 0xe4, 0xa7, 0x86, 0xae}},
	{0x310, []uint8{
		0x4c, 0x48, 0xb2, 0x00, 0x31, 0xea, 0x66, 0xfe, 0x47, 0xfe, 0x4a, 0xf3, 0x91, 0xf2, 0x0e, 0xf2,
		0x50, 0xf2, 0x33, 0xf3, 0x57, 0xf1, 0xca, 0xf1, 0xed, 0xf6, 0x3e, 0xf1, 0x2f, 0xf3, 0x66, 0xfe,
		0xa5, 0xf4, 0xed, 0xf5,
	}},
}

// place finds a position for the driver that the tune does not use.
//
// Parameters:
//   - t: the tune.
func place(t *tune) (uint16, error) {
	const screen = 4 // The page with the text on the screen.
	switch {
	case t.environment == environmentBasic:
		return screen << 8, nil
	case t.freePages != 0:
		return uint16(t.freePage) << 8, nil
	case t.freePage != noFreePage:
		for page := screen; page < 0xd0; page++ {
			if (page < int(t.load>>8) || page > t.lastPage()) && !isBasicPage(page) {
				return uint16(page) << 8, nil
			}
		}
	}
	return 0, invalid("the program uses all the memory, thus there is no space for the player")
}

// banks returns the value of the processor port for a function. The function can then use the memory at its address.
//
// Parameters:
//   - t: the tune.
//   - address: the address of the function.
func banks(t *tune, address uint16) uint8 {
	switch {
	case t.environment >= environmentReal || address == 0:
		return 0
	case address < 0xa000:
		return 0x37
	case address < 0xd000:
		return 0x36
	case address < 0xe000:
		return 0x34
	}
	return 0x35
}

// install puts a tune and the driver into the memory. It returns the address of the first instruction.
//
// Parameters:
//   - m: the computer.
//   - t: the tune.
//   - song: the number of the song from 1.
//   - standard: the standard of the computer.
func install(m *c64.Machine, t *tune, song int, standard requirement) (uint16, error) {
	address, err := place(t)
	if err != nil {
		return 0, err
	}
	code := slices.Clone(driver)
	word, setWord := binary.LittleEndian.Uint16, binary.LittleEndian.PutUint16
	move := address - driverVectors - driverOrigin
	for _, position := range driverAddresses {
		setWord(code[position:], word(code[position:])+move)
	}
	code[driverLowByte] += uint8(move)

	ram := m.RAM()
	clear(ram[:driverArea])
	if t.environment >= environmentReal {
		for _, part := range usualValues {
			copy(ram[part.address:], part.data)
		}
	}
	isPAL := func(r requirement) uint8 {
		if r == needsFirst {
			return 1
		}
		return 0
	}
	ram[videoStandard] = isPAL(standard)
	initAddress := t.init
	if t.environment == environmentBasic {
		// The program starts after an instruction that loads the number of the song.
		m.PatchBasic(basicFree, 0xa9, uint8(song-1), 0x8d, registerA&0xff, registerA>>8, 0x20, basicClear&0xff, basicClear>>8,
			0x4c, basicLoop&0xff, basicLoop>>8)
		m.PatchBasic(basicRun, 0x4c, basicFree&0xff, basicFree>>8)
		initAddress = basicFree + 2
	} else {
		vectors := code[driverInterrupts:driverStop]
		if t.environment == environmentReal {
			vectors = vectors[:2]
		}
		copy(ram[vectorInterrupt:], vectors)
		m.PatchBasic(basicRun, 0x4c, stopKey&0xff, stopKey>>8)
		copy(ram[vectorStop:], code[driverStop:driverStop+2])
	}

	code[valueSong], code[valueHasTimer] = uint8(song-1), 0
	if t.hasTimer(song) {
		code[valueHasTimer] = 1
	}
	setWord(code[valueInit:], initAddress)
	setWord(code[valuePlay:], t.play)
	code[valueInitBanks], code[valuePlayBanks] = banks(t, t.init), banks(t, t.play)
	code[valueStandard], code[valueTuneStandard] = isPAL(standard), isPAL(t.standard.resolve(standard, unknown))
	if t.environment < environmentReal {
		const noInterrupts = 4
		code[valueFlags] = noInterrupts
	}
	copy(ram[address:], code[driverVectors:])

	end := t.load + uint16(len(t.program))
	for _, pointer := range []int{programEnd, programEnd + 2, programEnd + 4, loadStart + 2} {
		setWord(ram[pointer:], end)
	}
	setWord(ram[loadStart:], t.load)
	copy(ram[t.load:], t.program)
	return word(code[driverStart:]), nil
}
