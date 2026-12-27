// Reader for the structure of SoundFont files
//
// Copyright (C) 1999-2001 Josh Green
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

// Ported to Go from src/sfloader/fluid_sffile.c in FluidSynth 2.6.4.

package soundfont

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// ErrFile is the error for a file with an incorrect structure.
var ErrFile = fmt.Errorf("incorrect SoundFont file: %w", avutil.ErrInvalidData)

// These are the sizes of the records in the file.
const (
	chunkHeader      = 8
	presetRecord     = 38
	instrumentRecord = 22
	bagRecord        = 4
	modulatorRecord  = 10
	generatorRecord  = 4
	sampleRecord     = 46
	nameSize         = 20
)

// These bits are the type of a sample.
const (
	sampleMono       = 1 << 0
	sampleRight      = 1 << 1
	sampleLeft       = 1 << 2
	sampleLinked     = 1 << 3
	sampleCompressed = 1 << 4
	sampleROM        = 1 << 15
)

// generatorValue is a generator in a zone of the file. The value can be signed, without a sign, or a range.
type generatorValue struct {
	generator Generator
	value     uint16
}

// zone is a zone of a preset or an instrument in the file.
type zone struct {
	generators []generatorValue
	modulators []Modulator // They are not all permitted.
}

// group is a preset or an instrument in the file. The two have the same structure.
type group struct {
	name          string
	program, bank int // Only presets have them.
	zones         []zone
}

// sampleHeader is the description of a sample in the file.
type sampleHeader struct {
	name                                 string
	start, end, loopStart, loopEnd, rate uint32
	key                                  uint8
	correction                           int8
	kind                                 uint16
}

// structure is the contents of a file. The indexes are not examined.
type structure struct {
	major, minor         int
	samples              []byte // The highest 16 bits of the samples, or the compressed samples.
	low                  []byte // The lowest 8 bits. It is nil if the samples have 16 bits.
	defaults             []Modulator
	presets, instruments []group
	headers              []sampleHeader
}

// chunks reads the chunks of a RIFF file.
type chunks struct{ data []byte }

// next removes the first chunk and returns it. The last chunk can be incomplete only if the file is incorrect.
func (c *chunks) next() (id string, data []byte, err error) {
	if len(c.data) < chunkHeader {
		return "", nil, ErrFile
	}
	id, size := string(c.data[:4]), int64(binary.LittleEndian.Uint32(c.data[4:]))
	rest := c.data[chunkHeader:]
	if size > int64(len(rest)) {
		return "", nil, ErrFile
	}
	c.data = rest[size:]
	return id, rest[:size:size], nil
}

// list removes the first chunk, which must be a list, and returns its contents.
//
// Parameters:
//   - kind: the type of the list.
func (c *chunks) list(kind string) (chunks, error) {
	id, data, err := c.next()
	if err != nil || id != "LIST" || len(data) < 4 || string(data[:4]) != kind {
		return chunks{}, ErrFile
	}
	return chunks{data[4:]}, nil
}

// parse reads the structure of a file.
//
// Parameters:
//   - data: the file.
func parse(data []byte) (*structure, error) {
	if len(data) < 12 || string(data[:4]) != "RIFF" || string(data[8:12]) != "sfbk" ||
		int64(binary.LittleEndian.Uint32(data[4:])) != int64(len(data)-chunkHeader) {
		return nil, ErrFile
	}
	s, file := &structure{}, chunks{data[12:]}
	for _, part := range []struct {
		kind string
		read func(chunks) error
	}{{"INFO", s.readInfo}, {"sdta", s.readSamples}, {"pdta", s.readData}} {
		list, err := file.list(part.kind)
		if err == nil {
			err = part.read(list)
		}
		if err != nil {
			return nil, err
		}
	}
	return s, nil
}

// readInfo reads the version of the format and the default modulators.
//
// Parameters:
//   - list: the chunks with the information.
func (s *structure) readInfo(list chunks) error {
	for len(list.data) > 0 {
		id, data, err := list.next()
		if err != nil {
			return err
		}
		switch {
		case id == "ifil":
			if len(data) != 4 {
				return ErrFile
			}
			s.major, s.minor = int(binary.LittleEndian.Uint16(data)), int(binary.LittleEndian.Uint16(data[2:]))
			if s.major != 2 && s.major != 3 {
				return fmt.Errorf("version %d.%d of the SoundFont format: %w", s.major, s.minor, avutil.ErrUnsupported)
			}
		case id == "iver" && len(data) != 4, len(data)%2 != 0:
			return ErrFile
		case id == "DMOD":
			if len(data) < modulatorRecord || len(data)%modulatorRecord != 0 {
				return ErrFile
			}
			s.defaults = readModulators(data[:len(data)-modulatorRecord])
			slices.Reverse(s.defaults) // FluidSynth has the same sequence. It has an effect on the sum of the values.
		}
	}
	return nil
}

// readSamples finds the samples.
//
// Parameters:
//   - list: the chunks with the samples.
func (s *structure) readSamples(list chunks) error {
	if len(list.data) == 0 {
		return nil
	}
	id, data, err := list.next()
	if err != nil || id != "smpl" {
		return ErrFile
	}
	s.samples = data
	if s.minor < 4 || len(list.data) <= chunkHeader {
		return nil
	}
	half := len(data) / 2
	if id, data, err = list.next(); err == nil && id == "sm24" && len(data) == half+half%2 {
		s.low = data
	}
	return nil
}

// readData reads the presets, the instruments and the descriptions of the samples.
//
// Parameters:
//   - list: the nine chunks with the records.
func (s *structure) readData(list chunks) error {
	record := func(kind string, size int) ([]byte, error) {
		id, data, err := list.next()
		if err != nil || id != kind || len(data) == 0 || len(data)%size != 0 {
			return nil, ErrFile
		}
		return data, nil
	}
	var err error
	if s.presets, err = readGroups(true, record); err != nil {
		return err
	}
	if s.instruments, err = readGroups(false, record); err != nil {
		return err
	}
	data, err := record("shdr", sampleRecord)
	if err != nil {
		return err
	}
	for ; len(data) > sampleRecord; data = data[sampleRecord:] {
		number := func(i int) uint32 { return binary.LittleEndian.Uint32(data[nameSize+4*i:]) }
		s.headers = append(s.headers, sampleHeader{
			name: name(data), start: number(0), end: number(1), loopStart: number(2), loopEnd: number(3), rate: number(4),
			key: data[40], correction: int8(data[41]), kind: binary.LittleEndian.Uint16(data[44:]),
		})
	}
	return nil
}

// name returns the name at the start of a record.
//
// Parameters:
//   - record: the record.
func name(record []byte) string {
	name, _, _ := bytes.Cut(record[:nameSize], []byte{0})
	return string(name)
}

// indexes reads the numbers of the first items of the records and changes them to the numbers of items in each record.
//
// Parameters:
//   - data: the records. The last one marks the end.
//   - size: the size of a record.
//   - offset: the position of the index in a record.
func indexes(data []byte, size, offset int) (counts []int, err error) {
	last := 0
	for i := 0; i < len(data); i += size {
		index := int(binary.LittleEndian.Uint16(data[i+offset:]))
		if i > 0 {
			if index < last {
				return nil, ErrFile
			}
			counts = append(counts, index-last)
		}
		last = index
	}
	return counts, nil
}

// readGroups reads all presets or all instruments with their zones.
//
// Parameters:
//   - isPreset: read the presets.
//   - record: a function that returns the records of the next chunk, if the chunk has the correct type.
func readGroups(isPreset bool, record func(kind string, size int) ([]byte, error)) ([]group, error) {
	prefix, first, size, offset := "i", "inst", instrumentRecord, 20
	if isPreset {
		prefix, first, size, offset = "p", "phdr", presetRecord, 24
	}
	var data [4][]byte
	for i, part := range []struct {
		kind string
		size int
	}{{first, size}, {prefix + "bag", bagRecord}, {prefix + "mod", modulatorRecord}, {prefix + "gen", generatorRecord}} {
		var err error
		if data[i], err = record(part.kind, part.size); err != nil {
			return nil, err
		}
	}
	heads, bags, modulators, generators := data[0], data[1], data[2], data[3]
	zoneCounts, err := indexes(heads, size, offset)
	if err != nil {
		return nil, err
	}
	generatorCounts, err := indexes(bags, bagRecord, 0)
	if err != nil {
		return nil, err
	}
	modulatorCounts, err := indexes(bags, bagRecord, 2)
	if err != nil {
		return nil, err
	}
	// take removes a number of records from the start of a chunk. The first index is not important.
	take := func(data *[]byte, size int) (records []byte, ok bool) {
		if size > len(*data) {
			return nil, false
		}
		records, *data = (*data)[:size], (*data)[size:]
		return records, true
	}

	groups, bag := make([]group, 0, len(zoneCounts)), 0
	for i, count := range zoneCounts {
		head := heads[i*size:]
		g := group{name: name(head)}
		if isPreset {
			g.program, g.bank = int(binary.LittleEndian.Uint16(head[20:])), int(binary.LittleEndian.Uint16(head[22:]))
		}
		for n := range count {
			if bag >= len(generatorCounts) {
				return nil, ErrFile
			}
			m, ok1 := take(&modulators, modulatorCounts[bag]*modulatorRecord)
			d, ok2 := take(&generators, generatorCounts[bag]*generatorRecord)
			if !ok1 || !ok2 {
				return nil, ErrFile
			}
			z := zone{modulators: readModulators(m)}
			var isComplete bool
			if z.generators, isComplete = readGenerators(d, isPreset); isComplete || n == 0 {
				g.zones = append(g.zones, z) // Only the first zone can be without an instrument or a sample.
			}
			bag++
		}
		groups = append(groups, g)
	}
	if bag != len(generatorCounts) || len(modulators) > modulatorRecord || len(generators) > generatorRecord {
		return nil, ErrFile
	}
	return groups, nil
}

// readModulators reads the modulators of a zone.
//
// Parameters:
//   - data: the records.
func readModulators(data []byte) []Modulator {
	const linear, absolute, linked = 0, 2, 1 << 15
	var modulators []Modulator
	for ; len(data) > 0; data = data[modulatorRecord:] {
		number := func(i int) uint16 { return binary.LittleEndian.Uint16(data[2*i:]) }
		destination, transform := number(1), number(4)
		if destination&linked != 0 || destination >= uint16(GeneratorCount) {
			continue
		}
		m := Modulator{
			Destination: Generator(destination), Source1: Source(number(0)), Source2: Source(number(3)),
			Absolute: transform == absolute, Amount: float64(int16(number(2))),
		}
		if transform != linear && transform != absolute {
			m.Amount = 0
		}
		for _, s := range []*Source{&m.Source1, &m.Source2} {
			if s.Curve() > Switch {
				*s &^= curveMask
				m.Amount = 0
			}
		}
		modulators = append(modulators, m)
	}
	return modulators
}

// readGenerators reads the generators of a zone. The specification gives their sequence: the range of keys, the range of
// velocities, the other generators, and the instrument or the sample. The function ignores the generators at incorrect positions.
//
// Parameters:
//   - data: the records.
//   - inPreset: the zone is a part of a preset.
//
// The second result is true if the zone has an instrument or a sample.
func readGenerators(data []byte, inPreset bool) (generators []generatorValue, isComplete bool) {
	last := sampleIndex
	if inPreset {
		last = instrumentIndex
	}
	const start, afterKeys, afterVelocities = 0, 1, 2
	for level := start; len(data) > 0; data = data[generatorRecord:] {
		id, value := binary.LittleEndian.Uint16(data), binary.LittleEndian.Uint16(data[2:])
		v := generatorValue{Generator(min(id, 255)), value}
		switch g := v.generator; {
		case g == last:
			return append(generators, v), true
		case g == keyRange:
			if level != start {
				continue
			}
			level = afterKeys
		case g == velocityRange:
			if level > afterKeys {
				continue
			}
			level = afterVelocities
		default:
			level = afterVelocities
			if !g.isValid(inPreset) {
				continue
			}
			if i := slices.IndexFunc(generators, func(v generatorValue) bool { return v.generator == g }); i >= 0 {
				generators[i].value = value // The last value replaces the other ones.
				continue
			}
		}
		generators = append(generators, v)
	}
	return generators, false
}
