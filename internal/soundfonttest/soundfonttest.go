// Synthetic SoundFont files and MIDI messages for tests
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

// Package soundfonttest makes SoundFont files and MIDI messages for tests. The contents are random numbers, but they are the same
// for the same seed.
package soundfonttest

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"slices"
)

const (
	samples     = 8
	instruments = 8
	// Presets is the number of presets in bank 0. They have the numbers from 0.
	Presets = 8
	// guard is the number of zeros that the standard requires after each sample.
	guard = 46
)

// limits contains the range of each generator that has a usual meaning. The index is the number of the generator.
var limits = map[uint16][2]int{
	0: {-50, 50}, 2: {-20, 20}, 3: {-20, 20}, 5: {-1500, 1500}, 6: {-1200, 1200}, 7: {-2400, 2400}, 8: {1500, 13500}, 9: {0, 960},
	10: {-4000, 4000}, 11: {-6000, 6000}, 13: {-300, 300}, 15: {0, 1000}, 16: {0, 1000}, 17: {-500, 500}, 21: {-12000, 1000},
	22: {-8000, 3000}, 23: {-12000, 1000}, 24: {-8000, 3000}, 25: {-12000, 0}, 26: {-12000, 1000}, 27: {-12000, 1000},
	28: {-12000, 2000}, 29: {0, 1000}, 30: {-12000, 1000}, 31: {-100, 100}, 32: {-100, 100}, 33: {-12000, 0}, 34: {-12000, 1000},
	35: {-12000, 1000}, 36: {-12000, 2000}, 37: {0, 1440}, 38: {-12000, 1000}, 39: {-100, 100}, 40: {-100, 100}, 48: {0, 1440},
	51: {-24, 24}, 52: {-99, 99}, 54: {0, 3}, 56: {0, 200}, 57: {0, 4}, 58: {30, 90},
}

// instrumentOnly contains the generators that a preset cannot have.
var instrumentOnly = []uint16{0, 2, 3, 54, 57, 58}

// numbers is a source of random numbers.
type numbers struct{ *rand.Rand }

// newNumbers returns the source for a seed.
//
// Parameters:
//   - seed: the seed.
func newNumbers(seed uint64) numbers { return numbers{rand.New(rand.NewPCG(seed, 1))} }

// between returns a number in a range.
//
// Parameters:
//   - low, high: the smallest and the largest number.
func (r numbers) between(low, high int) int { return low + r.IntN(high-low+1) }

// chance returns true for a part of the calls.
//
// Parameters:
//   - part: the part from 0 to 1.
func (r numbers) chance(part float64) bool { return r.Float64() < part }

// choose returns one of the values.
//
// Parameters:
//   - r: the source.
//   - values: the values.
func choose[T any](r numbers, values ...T) T { return values[r.IntN(len(values))] }

// chunk returns a part of a RIFF file.
//
// Parameters:
//   - name: the name with four characters. If it is longer, the other characters are the start of the contents.
//   - contents: the contents.
func chunk(name string, contents ...[]byte) []byte {
	data := append([]byte(name[4:]), bytes.Join(contents, nil)...)
	result := binary.LittleEndian.AppendUint32([]byte(name[:4]), uint32(len(data)))
	if len(data)&1 != 0 {
		data = append(data, 0)
	}
	return append(result, data...)
}

// record writes values in the byte order of the file.
//
// Parameters:
//   - dst: the function adds the bytes to this slice.
//   - values: the values.
func record(dst []byte, values ...any) []byte {
	for _, v := range values {
		if name, ok := v.(string); ok {
			dst = append(dst, append([]byte(name), make([]byte, 20-len(name))...)...)
			continue
		}
		dst, _ = binary.Append(dst, binary.LittleEndian, v)
	}
	return dst
}

// Font returns a SoundFont file with samples of different lengths and with many types of zones.
//
// Parameters:
//   - seed: the seed. If it is a multiple of 3, the samples have 24 bits.
func Font(seed uint64) []byte {
	r := newNumbers(seed)
	data, headers := makeSamples(r)
	low := []byte(nil)
	version := uint16(1)
	if seed%3 == 0 {
		contents := make([]byte, len(data)/2)
		for i := range contents {
			contents[i] = byte(r.IntN(256))
		}
		low, version = chunk("sm24", contents), 4
	}
	instrumentBags, inner := makeZones(r, instruments, 4, false)
	presetBags, outer := makeZones(r, Presets+2, 3, true)
	var instrumentList, presetList []byte
	for _, bag := range instrumentBags {
		instrumentList = record(instrumentList, "instrument", bag)
	}
	for i, bag := range presetBags {
		program, bank := uint16(i), uint16(0)
		if i >= Presets { // Preset 0 of the drums and of bank 1.
			program, bank = 0, choose(r, uint16(128), 1)
			if i == Presets {
				bank = 128
			}
		}
		presetList = record(presetList, "preset", program, bank, bag, [3]uint32{})
	}
	return chunk("RIFFsfbk",
		chunk("LISTINFO", chunk("ifil", record(nil, uint16(2), version)), chunk("isng", []byte("EMU8000\x00")), chunk("INAM", []byte("test\x00\x00"))),
		chunk("LISTsdta", chunk("smpl", data), low),
		chunk("LISTpdta",
			chunk("phdr", presetList), chunk("pbag", outer.bags), chunk("pmod", outer.modulators), chunk("pgen", outer.generators),
			chunk("inst", instrumentList), chunk("ibag", inner.bags), chunk("imod", inner.modulators), chunk("igen", inner.generators),
			chunk("shdr", headers)))
}

// Single returns a SoundFont file with one preset that repeats one sample at the rate of 44100 Hz. Its key is 60.
//
// Parameters:
//   - data: the sample with 16 bits, or a compressed file.
//   - count: the number of samples.
//   - isCompressed: the data is a compressed file.
func Single(data []byte, count int, isCompressed bool) []byte {
	const mono, compressed = 1, 0x10
	version, kind, size := uint16(2), uint16(mono), uint32(count)
	if isCompressed {
		version, kind, size = 3, mono|compressed, uint32(len(data))
	}
	header := record(nil, "sample", uint32(0), size, uint32(0), uint32(count), uint32(44100), byte(60), int8(0), uint16(0), kind)
	bags, modulators := record(nil, [4]uint16{0, 0, 1, 0}), make([]byte, 10)
	return chunk("RIFFsfbk",
		chunk("LISTINFO", chunk("ifil", record(nil, version, uint16(1)))),
		chunk("LISTsdta", chunk("smpl", data)),
		chunk("LISTpdta",
			chunk("phdr", record(nil, "preset", [3]uint16{0, 0, 0}, [3]uint32{}, "EOP", [3]uint16{0, 0, 1}, [3]uint32{})),
			chunk("pbag", bags), chunk("pmod", modulators), chunk("pgen", record(nil, [4]uint16{41, 0})),
			chunk("inst", record(nil, "instrument", uint16(0), "EOI", uint16(1))),
			chunk("ibag", record(nil, [4]uint16{0, 0, 2, 0})), chunk("imod", modulators),
			chunk("igen", record(nil, [6]uint16{54, 1, 53, 0})), // It repeats the sample.
			chunk("shdr", record(header, "EOS", [5]uint32{}, byte(0), int8(0), [2]uint16{}))))
}

// makeSamples returns the samples and the list of their headers.
//
// Parameters:
//   - r: the source of random numbers.
func makeSamples(r numbers) (data, headers []byte) {
	for range samples {
		count, period := choose(r, 60, 300, 2000, 8000), choose(r, 20, 37, 100)
		kind, start := r.IntN(3), uint32(len(data)/2)
		for i := range count {
			phase := float64(i%period) / float64(period)
			value := 0
			switch kind {
			case 0:
				// A parabola is almost a sine, and it has the same result on each processor.
				value = int(20000 * 8 * phase * (0.5 - math.Mod(phase, 0.5)) * float64(1-2*(i%period*2/period)))
			case 1:
				value = int(30000 * (phase - 0.5))
			default:
				value = r.between(-15000, 15000)
			}
			data = record(data, int16(value))
		}
		data = append(data, make([]byte, 2*guard)...)
		first := r.between(8, count/2)
		last := r.between(first+8, count-8)
		headers = record(headers, "sample", start, start+uint32(count), start+uint32(first), start+uint32(last),
			choose(r, uint32(22050), 44100, 48000), choose(r, byte(60), 60, 69, 255, 40), int8(r.between(-50, 50)), uint16(0), uint16(1))
	}
	return data, record(headers, "EOS", [5]uint32{}, byte(0), int8(0), [2]uint16{})
}

// zones contains the lists that describe the zones of instruments or presets.
type zones struct{ bags, generators, modulators []byte }

// makeZones returns the position of the first zone for each instrument or preset, and the zones.
//
// Parameters:
//   - r: the source of random numbers.
//   - count: the number of instruments or presets.
//   - most: the maximum number of zones for each one.
//   - isPreset: make the zones of presets.
func makeZones(r numbers, count, most int, isPreset bool) (first []uint16, z zones) {
	const generatorSize, modulatorSize, bagSize = 4, 10, 4
	addBag := func() {
		z.bags = record(z.bags, uint16(len(z.generators)/generatorSize), uint16(len(z.modulators)/modulatorSize))
	}
	last, targets := uint16(53), samples
	if isPreset {
		last, targets = 41, instruments
	}
	for range count {
		first = append(first, uint16(len(z.bags)/bagSize))
		hasGlobal := r.chance(0.5)
		own := r.between(1, most)
		for i := range own + 1 {
			isGlobal := i == 0
			if isGlobal && !hasGlobal {
				continue
			}
			addBag()
			z.addGenerators(r, isPreset)
			if !isGlobal {
				z.generators = record(z.generators, last, uint16(r.IntN(targets)))
			}
			z.addModulators(r)
		}
	}
	first = append(first, uint16(len(z.bags)/bagSize))
	addBag()
	z.generators, z.modulators = record(z.generators, uint32(0)), append(z.modulators, make([]byte, modulatorSize)...)
	return first, z
}

// addGenerators adds the generators of a zone.
//
// Parameters:
//   - r: the source of random numbers.
//   - isPreset: the values are changes of the values of the instrument.
func (z *zones) addGenerators(r numbers, isPreset bool) {
	for _, kind := range []uint16{43, 44} { // The ranges of the keys and of the velocities.
		if r.chance(0.4) {
			a, b := r.IntN(128), r.IntN(128)
			z.generators = record(z.generators, kind, uint16(min(a, b)|max(a, b)<<8))
		}
	}
	for kind := range uint16(59) {
		limit, ok := limits[kind]
		if !ok || !r.chance(0.17) || isPreset && slices.Contains(instrumentOnly, kind) {
			continue
		}
		value := r.between(limit[0], limit[1])
		if isPreset {
			value /= 10
		}
		z.generators = record(z.generators, kind, int16(value))
	}
}

// addModulators adds the modulators of a zone.
//
// Parameters:
//   - r: the source of random numbers.
func (z *zones) addModulators(r numbers) {
	source := func() uint16 {
		if r.chance(0.5) {
			return uint16(r.IntN(16))<<8 | choose(r, uint16(0x81), 0x82, 0x87, 0x8A, 0x8B, 0xCA, 0xC7, 0xDB)
		}
		return uint16(r.IntN(16))<<8 | choose(r, uint16(0), 2, 3, 10, 13, 14, 16)
	}
	for range choose(r, 0, 0, 1, 3) {
		second, transform := uint16(0), uint16(0)
		if r.chance(0.3) {
			second = source()
		}
		if r.chance(0.25) {
			transform = 2
		}
		z.modulators = record(z.modulators, source(), choose(r, uint16(5), 6, 7, 8, 9, 10, 11, 13, 15, 16, 17, 48, 51, 52, 22, 24, 34, 36, 38),
			int16(r.between(-3000, 3000)), second, transform)
	}
	if r.chance(0.3) { // The standard modulator from the velocity to the attenuation.
		z.modulators = record(z.modulators, uint16(0x0502), uint16(48), choose(r, int16(960), 400), uint16(0), uint16(0))
	}
}

// Event is a MIDI message and the number of samples after it.
type Event struct {
	Message []byte
	Samples int
}

// Messages returns random messages. They use all types of messages that a synthesizer knows.
//
// Parameters:
//   - seed: the seed.
//   - count: the number of messages.
//   - channels: the number of channels, from 1 to 16.
func Messages(seed uint64, count, channels int) (events []Event) {
	r := newNumbers(seed)
	add := func(message ...byte) { events = append(events, Event{Message: message}) }
	for i := range channels {
		add(0xC0|byte(i), byte(r.IntN(Presets)))
	}
	value := func() byte { return byte(r.IntN(128)) }
	key := func() byte { return byte(r.between(30, 90)) }
	for len(events) < count {
		channel := byte(r.IntN(channels))
		control := func(number, value byte) { add(0xB0|channel, number, value) }
		switch k := r.IntN(100); {
		case k < 42:
			add(0x90|channel, key(), value())
		case k < 58:
			add(0x80|channel, key(), 0)
		case k < 64:
			add(0xE0|channel, value(), value())
		case k < 70:
			add(0xC0|channel, value())
		case k < 73:
			add(0xD0|channel, value())
		case k < 76:
			add(0xA0|channel, key(), value())
		case k < 89:
			control(choose(r, byte(1), 2, 5, 7, 8, 10, 11, 37, 64, 65, 66, 68, 71, 74, 84, 91, 93, 0, 32, byte(r.IntN(120))), value())
		case k < 90:
			control(choose(r, byte(120), 121, 122, 123, 126, 127, 127, 124, 125, 125), byte(r.IntN(6)))
		case k < 94: // A parameter from the standard.
			control(101, 0)
			control(100, byte(r.IntN(6)))
			control(38, value())
			control(6, choose(r, value(), 64, 2))
		case k < 98: // A parameter of a manufacturer.
			control(99, choose(r, byte(120), 127, 1))
			control(98, choose(r, byte(r.IntN(27)), byte(r.IntN(61)), 100, 8))
			control(38, value())
			control(6, choose(r, byte(63), 64, 64, value()))
		default:
			add(system(r, value)...)
		}
		if r.chance(0.3) {
			events[len(events)-1].Samples = choose(r, 64, 441, 1000, 3000)
		}
	}
	events[len(events)-1].Samples = 20000
	return events
}

// system returns a system message.
//
// Parameters:
//   - r: the source of random numbers.
//   - value: a function that returns a byte of data.
func system(r numbers, value func() byte) []byte {
	const start, end = 0xF0, 0xF7
	random := func(count int) (data []byte) {
		for range count {
			data = append(data, value())
		}
		return append(data, end)
	}
	roland := func(address uint32, value byte) []byte {
		data := []byte{byte(address >> 16), byte(address >> 8), byte(address), value}
		sum := data[0] + data[1] + data[2] + value
		return append(append([]byte{start, 0x41, 0x10, 0x42, 0x12}, data...), -sum&0x7F, end)
	}
	switch r.IntN(8) {
	case 0:
		return []byte{start, 0x7E, 0x7F, 9, choose(r, byte(1), 3), end}
	case 1:
		return roland(0x40007F, choose(r, byte(0), 0x7F))
	case 2:
		return roland(0x401015|uint32(r.IntN(16))<<8, byte(r.IntN(3)))
	case 3:
		return []byte{start, 0x43, 0x10, 0x4C, 0, 0, 0x7E, 0, end}
	case 4:
		return append([]byte{start, 0x7F, 0x7F, 8, 8, 3, 0x7F, 0x7F}, random(12)...)
	case 5:
		return append([]byte{start, 0x7E, 0x7F, 8, 9, 3, 0x7F, 0x7F}, random(24)...)
	case 6:
		count := r.between(1, 4)
		return append([]byte{start, 0x7F, 0x10, 8, 2, byte(r.IntN(2)), byte(count)}, random(4*count)...)
	}
	return []byte{0xFF}
}
