// Reader for the files PSID and RSID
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

// Ported to Go from PSID.cpp and SidTuneBase.cpp in libsidplayfp 3.2.0.

package sid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpl/sid/c64"
	"github.com/avsuite-go/ffmpeg/gpl/sid/residfp"
	"github.com/avsuite-go/ffmpeg/internal/charset"
)

const (
	magicPSID = "PSID"
	magicRSID = "RSID"

	oldHeaderSize  = 118 // The size of the header in version 1.
	fullHeaderSize = 124
	textStart      = 22 // The position of the title, the author and the publisher.
	textSize       = 32
	textCount      = 3
	mostSongs      = 256
	memorySize     = 1 << 16
	mostSongTable  = mostSongs * lengthSize
	mostFileSize   = memorySize + fullHeaderSize + 2 + mostSongTable
	lengthSize     = 4 // The size of an entry in the table with the durations.
	firstChip      = 0xd400
)

// The bits of the flags in the header.
const (
	flagMUS       = 1 << 0 // The data is for a player that is not in the file.
	flagSpecific  = 1 << 1 // PSID: the music is only for PlaySID. RSID: the program is in the language BASIC.
	flagPAL       = 1 << 2
	flagNTSC      = 1 << 3
	flagDurations = 1 << 10 // Version 5: there is a table with the durations of the songs.
)

// These are the positions of values with 2 bits in the flags.
const (
	shiftModel  = 4 // The model of the first sound chip. In version 3 and 4, the other two chips are after it.
	shiftLayout = 6 // Version 5: see [panning].
	shiftMode   = 8
)

// environment tells what a program expects from the computer.
type environment uint8

const (
	environmentCommon environment = iota // The player starts each part of the music.
	environmentPlaySID
	environmentReal  // The program does all the work, as in a real computer.
	environmentBasic // As environmentReal, but the program is in the language BASIC.
)

// requirement is a property of the computer that a tune needs.
type requirement int

const (
	unknown     requirement = iota
	needsFirst              // PAL, or the chip MOS6581.
	needsSecond             // NTSC, or the chip CSG8580.
	needsAny
)

// extraChip is a sound chip after the first one.
type extraChip struct {
	address uint16
	model   requirement
}

// tune is a file. It has a program and some songs.
type tune struct {
	environment      environment
	load, init, play uint16 // The addresses of the program and of its two functions.
	songs, first     int    // The number of songs, and the usual song from 1.
	speeds           uint32 // One bit for each song: a timer starts each part of the music, not the video chip.
	standard, model  requirement
	extra            []extraChip
	pans             []pan // The positions of the sound chips between the speakers, or nil.

	freePage, freePages uint8 // An area of the memory that the program does not use.

	title, author, released string
	durations               []int64 // In milliseconds, or nil.
	program                 []uint8
}

// invalid returns an error for a file.
//
// Parameters:
//   - format: the text, as in [fmt.Errorf].
//   - values: the values for the text.
func invalid(format string, values ...any) error {
	return fmt.Errorf(format+": %w", append(values, avutil.ErrInvalidData)...)
}

// parse reads a file.
//
// Parameters:
//   - file: the file.
func parse(file []uint8) (*tune, error) {
	if len(file) < oldHeaderSize+2 {
		return nil, invalid("the header is not complete")
	}
	if len(file) > mostFileSize {
		return nil, invalid("the file is too large for the memory of the computer")
	}
	word := func(position int) int { return int(binary.BigEndian.Uint16(file[position:])) }
	version, isReal := word(4), string(file[:4]) == magicRSID
	if version < 1 || version > 5 || version == 1 && isReal {
		return nil, invalid("the version %d is not known", version)
	}
	t := &tune{
		load: uint16(word(8)), init: uint16(word(10)), play: uint16(word(12)), songs: word(14), first: word(16),
		speeds: binary.BigEndian.Uint32(file[18:]),
	}
	switch {
	case isReal:
		if t.load != 0 || t.play != 0 || t.speeds != 0 {
			return nil, invalid("the header of an RSID file has values that must be 0")
		}
		t.environment, t.speeds = environmentReal, 0xffffffff
	case version == 1:
		t.environment = environmentPlaySID
	}
	if t.songs = min(max(t.songs, 1), mostSongs); t.first < 1 || t.first > t.songs {
		t.first = 1
	}
	start, end := word(6), len(file)
	if version >= 2 {
		if len(file) < fullHeaderSize+2 {
			return nil, invalid("the header is not complete")
		}
		if err := t.readFlags(word(118), version, file[120:124]); err != nil {
			return nil, err
		}
		if version == 5 && word(118)&flagDurations != 0 {
			if end -= max(word(14), 1) * lengthSize; end < start {
				return nil, invalid("the table with the durations is not complete")
			}
			for i := range t.songs {
				t.durations = append(t.durations, decodeDuration(file[end+i*lengthSize:]))
			}
		}
	}
	t.readTexts(file[textStart:textStart+textCount*textSize], version)
	if start > end {
		return nil, invalid("the file has no program")
	}
	t.program = file[start:end]
	return t, t.check()
}

// readFlags reads the part of the header after version 1.
//
// Parameters:
//   - flags: the flags.
//   - version: the version.
//   - data: the free area of the memory, and two bytes for the addresses of the other sound chips.
func (t *tune) readFlags(flags, version int, data []uint8) error {
	if flags&flagMUS != 0 {
		return fmt.Errorf("music for Compute!'s Sidplayer: %w", avutil.ErrUnsupported)
	}
	if flags&flagSpecific != 0 {
		// The value for an RSID file is after the value for a program without BASIC.
		t.environment++
	}
	requirementAt := func(shift int) requirement { return requirement(flags >> shift & 3) }
	t.standard, t.model = requirement(flags/flagPAL&3), requirementAt(shiftModel)
	t.freePage, t.freePages = data[0], data[1]
	second, third := data[2], data[3]
	switch version {
	case 3, 4:
		if isChipAddress(second) {
			t.extra = append(t.extra, extraChip{chipAddress(second), requirementAt(shiftModel + 2)})
		}
		if version == 4 && third != second && isChipAddress(third) {
			t.extra = append(t.extra, extraChip{chipAddress(third), requirementAt(shiftModel + 4)})
		}
	case 5:
		if err := t.addChips(second, third); err != nil {
			return err
		}
		t.pans = arrange(len(t.extra)+1, panLayout(flags>>shiftLayout&3), panMode(flags>>shiftMode&3))
	}
	return nil
}

// isChipAddress reports whether a byte in the header is a correct address for a sound chip.
//
// Parameters:
//   - value: the byte.
func isChipAddress(value uint8) bool {
	return value&1 == 0 && value > 0x41 && (value < 0x80 || value > 0xdf)
}

// chipAddress returns the address for a byte in the header.
//
// Parameters:
//   - value: the byte.
func chipAddress(value uint8) uint16 { return 0xd000 | uint16(value)<<4 }

// chipSteps has the distances between the addresses of the sound chips in version 5. The chips use the two values alternately.
var chipSteps = [...][2]uint16{
	{0x20, 0x20}, {0x40, 0x40}, {0x80, 0x80}, {0x100, 0x100}, {0x20, 0x60}, {0x20, 0xe0}, {0x100, 0x300},
}

// addChips calculates the addresses of the sound chips in version 5.
//
// Parameters:
//   - layout: the number of chips in the lowest 4 bits, and the distances in the other bits.
//   - second: the address of the second chip, or a byte that is not an address.
func (t *tune) addChips(layout, second uint8) error {
	const areaEnd, expansion, last = 0xd800, 0xde00, 0xdfe0
	count, kind := int(layout&15), int(layout>>4)
	if count < 2 {
		return nil
	}
	if kind >= len(chipSteps) {
		return invalid("the addresses of the sound chips are not known")
	}
	address, index := uint16(firstChip), 0
	for i := 1; i < count; i++ {
		if i == 1 && isChipAddress(second) {
			address = chipAddress(second)
		} else {
			address += chipSteps[kind][index&1]
			index++
			if address >= areaEnd && address < expansion {
				address += expansion - areaEnd
			}
		}
		if address > last {
			return invalid("the file has too many sound chips")
		}
		t.extra = append(t.extra, extraChip{address, t.model})
	}
	return nil
}

// decodeDuration reads the duration of a song in milliseconds. It returns 0 if the value is not correct.
//
// Parameters:
//   - data: the minutes, the seconds and the milliseconds. Each digit has 4 bits.
func decodeDuration(data []uint8) int64 {
	var digits [2 * lengthSize]int64
	for i := range digits {
		digits[i] = int64(data[i/2] >> (4 * (1 - i%2)) & 15)
		if digits[i] > 9 {
			return 0
		}
	}
	if digits[4] != 0 || digits[2] > 5 {
		return 0
	}
	total := int64(0)
	for i, unit := range [...]int64{600_000, 60_000, 10_000, 1000, 0, 100, 10, 1} {
		total += digits[i] * unit
	}
	return total
}

// readTexts reads the title, the author and the publisher. In version 5, they can use the space together, with an end byte
// after each of them.
//
// Parameters:
//   - data: the part of the header.
//   - version: the version.
func (t *tune) readTexts(data []uint8, version int) {
	texts := [textCount]*string{&t.title, &t.author, &t.released}
	if version == 5 {
		var parts [][]uint8
		for part := range bytes.SplitSeq(data, []uint8{0}) {
			if len(part) != 0 {
				parts = append(parts, part)
			}
		}
		// The first two texts must have an end.
		if len(parts) >= textCount && data[0] != 0 {
			for i, text := range texts {
				*text = decodeText(parts[i])
			}
			return
		}
	}
	for i, text := range texts {
		part, _, _ := bytes.Cut(data[i*textSize:(i+1)*textSize], []uint8{0})
		*text = decodeText(part)
	}
}

// decodeText returns a text in Unicode.
//
// Parameters:
//   - data: the text in the Windows code page 1252.
func decodeText(data []uint8) string {
	text, err := charset.Decode("cp1252", data)
	if err != nil {
		return ""
	}
	return text
}

// check completes the addresses and makes sure that the player can use the program.
func (t *tune) check() error {
	if t.play == 0xffff {
		t.play = 0
	}
	if t.load == 0 {
		if len(t.program) < 2 {
			return invalid("the program is not complete")
		}
		t.load = binary.LittleEndian.Uint16(t.program)
		t.program = t.program[2:]
	}
	if len(t.program) == 0 {
		return invalid("the file has no program")
	}
	if int(t.load)+len(t.program) > memorySize {
		return invalid("the program is larger than the memory of the computer")
	}
	switch {
	case t.environment == environmentBasic:
		if t.init != 0 {
			return invalid("a program in the language BASIC has an address")
		}
	case t.init == 0:
		t.init = t.load
	}
	if t.environment == environmentReal {
		const firstAddress = 0x7e8 // The memory before this address has the text on the screen.
		isROM := t.init >= 0xa000 && t.init < 0xc000 || t.init >= 0xd000
		if isROM || t.init < t.load || int(t.init) >= int(t.load)+len(t.program) || t.load < firstAddress {
			return invalid("the program has the incorrect address $%04x", t.init)
		}
	}
	return t.checkFreePages()
}

// noFreePage is the value of freePage in the header if the program uses all the memory.
const noFreePage = 0xff

// lastPage returns the last page of the program. A page has 256 bytes.
func (t *tune) lastPage() int { return (int(t.load) + len(t.program) - 1) >> 8 }

// checkFreePages makes sure that the free area of the memory is correct.
func (t *tune) checkFreePages() error {
	if t.freePage == noFreePage {
		t.freePages = 0
		return nil
	}
	if t.freePages == 0 {
		t.freePage = 0
		return nil
	}
	first, last := int(t.freePage), int(t.freePage)+int(t.freePages)-1
	// The original does not use the carry from the addition of the lowest 8 bits here.
	firstUsed := int(t.load >> 8)
	lastUsed := (firstUsed + (len(t.program)-1)>>8) & 0xff
	contains := func(page int) bool { return first <= page && page <= last }
	if first < 4 || last >= 0xd0 || isBasicPage(first) || isBasicPage(last) || contains(firstUsed) || contains(lastUsed) {
		return invalid("the free area of the memory is not correct")
	}
	return nil
}

// isBasicPage reports whether a page is in the ROM with the programming language.
//
// Parameters:
//   - page: the page.
func isBasicPage(page int) bool { return page >= 0xa0 && page < 0xc0 }

// hasTimer reports whether a timer starts each part of a song, not the video chip.
//
// Parameters:
//   - song: the number of the song from 1.
func (t *tune) hasTimer(song int) bool {
	bit := song - 1
	if t.environment == environmentPlaySID {
		bit %= 32
	}
	return t.speeds>>min(bit, 31)&1 != 0
}

// choices are the values that a user or a tune selects for a requirement.
var (
	standards = map[requirement]c64.Standard{needsFirst: c64.PAL, needsSecond: c64.NTSC}
	models    = map[requirement]residfp.Model{needsFirst: residfp.MOS6581, needsSecond: residfp.CSG8580}
)

// resolve selects a value for a requirement.
//
// Parameters:
//   - r: the requirement.
//   - usual: the value if the tune has no requirement.
//   - forced: the value from the user, or unknown.
func (r requirement) resolve(usual, forced requirement) requirement {
	switch {
	case forced != unknown:
		return forced
	case r == unknown || r == needsAny:
		return usual
	}
	return r
}

// chipModels returns the model of each sound chip.
//
// Parameters:
//   - usual, forced: see resolve.
func (t *tune) chipModels(usual, forced requirement) []requirement {
	first := t.model.resolve(usual, forced)
	result := []requirement{first}
	for _, chip := range t.extra {
		result = append(result, chip.model.resolve(first, forced))
	}
	return slices.Clip(result)
}
