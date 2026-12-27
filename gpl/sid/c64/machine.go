// Emulation of the Commodore 64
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

// Ported to Go from c64.h, c64.cpp, c64cia.h, c64vic.h, sidemu.h and player.cpp in libsidplayfp 3.2.0.

// Package c64 does the work of the Commodore 64, one clock cycle at a time. It has the parts that have an effect on music: the
// processor, the two interface chips with their timers, the memory, and the interrupts and the bus accesses of the video chip.
// There is no picture, no keyboard and no disk drive.
//
// A [Machine] is a computer after the power comes on. The user of the package puts a program into the memory and starts it
// with [Machine.Start]. [Machine.Run] then continues the program and returns the sound of the sound chips.
package c64

import (
	"errors"
	"fmt"
)

// Chip is a sound chip.
type Chip interface {
	// Read returns the value of a register.
	Read(register int) uint8

	// Write sets a register.
	Write(register int, value uint8)

	// Clock advances the chip by a number of cycles and adds the new samples to a slice.
	Clock(cycles int, samples []int16) []int16
}

const (
	chipRegisters = 32
	volume        = 0x18 // The register of a sound chip for the volume.
	firstChip     = 0xd400
)

// Standard is the standard for televisions. The clock rate of the computer depends on it.
type Standard uint8

// These are the standards.
const (
	PAL Standard = iota
	NTSC
)

// standards has the properties of the standards. The clock comes from the frequency of the colour signal.
var standards = [...]struct {
	colour, divider, power float64
	video                  *vicModel
}{
	PAL:  {4433618.75, 18, 50, vicPAL},
	NTSC: {3579545.455, 14, 60, vicNTSC},
}

// ClockRate returns the number of clock cycles in a second.
func (s Standard) ClockRate() float64 { return standards[s].colour * 4 / standards[s].divider }

// ROM has the images of the ROM chips. They are not free, thus each of them can be empty. Without Kernal, the computer has a
// small operating system that only does interrupts.
type ROM struct{ Kernal, Basic, Characters []uint8 }

// Machine is a computer.
type Machine struct {
	scheduler scheduler
	memory    *memory
	cpu       *cpu
	video     *vic
	chips     []*soundChip

	interrupts int  // The number of chips that have an interrupt.
	isBusFree  bool // The processor can use the bus.
}

// New creates a computer.
//
// Parameters:
//   - standard: the standard for televisions.
//   - rom: the images of the ROM chips.
func New(standard Standard, rom ROM) *Machine {
	m := &Machine{isBusFree: true}
	m.memory = newMemory(&m.scheduler)
	if len(rom.Kernal) == 0 {
		rom.Kernal = makeKernal()
	}
	loadROM(m.memory.rom.kernal[:], rom.Kernal)
	loadROM(m.memory.rom.basic[:], rom.Basic)
	copy(m.memory.letters[:], rom.Characters)

	m.cpu = newCPU(&m.scheduler, m.memory)
	model := &standards[standard]
	m.video = newVIC(&m.scheduler, model.video, m.setBus, m.setIRQ)
	rate := int64(standard.ClockRate() / model.power)
	first := newCIA(&m.scheduler, rate, m.setIRQ)
	first.onPortB = func(levels uint8) {
		const pen = 0x10 // The pin for the joystick button is also the pin for the light pen.
		m.video.setPen(levels&pen == 0)
	}
	second := newCIA(&m.scheduler, rate, func(isOn bool) {
		if isOn {
			m.cpu.triggerNMI()
		}
	})

	// The sound chips come later. See AddChip.
	const slotsPerPart = deviceSlots / 16 // A part has 256 bytes.
	for i, part := range [16]device{
		m.video, m.video, m.video, m.video, 12: first, 13: second, 14: openBus{m.memory}, 15: openBus{m.memory},
	} {
		for j := range slotsPerPart {
			m.memory.devices[i*slotsPerPart+j] = part
		}
	}
	memory := new(colours)
	for i := range 4 * slotsPerPart {
		m.memory.devices[4*slotsPerPart+i] = openBus{m.memory}
		m.memory.devices[8*slotsPerPart+i] = memory
	}
	first.reset()
	second.reset()
	m.video.reset()
	return m
}

// setIRQ counts the chips that have an interrupt, because they use the same pin of the processor.
//
// Parameters:
//   - isOn: a chip has a new interrupt.
func (m *Machine) setIRQ(isOn bool) {
	if isOn {
		if m.interrupts == 0 {
			m.cpu.triggerIRQ()
		}
		m.interrupts++
		return
	}
	if m.interrupts--; m.interrupts == 0 {
		m.cpu.clearIRQ()
	}
}

// setBus lets the processor use the bus, or stops it.
//
// Parameters:
//   - isFree: the processor can use the bus.
func (m *Machine) setBus(isFree bool) {
	if isFree != m.isBusFree {
		m.isBusFree = isFree
		m.cpu.setReady(isFree)
	}
}

// AddChip adds a sound chip. The first chip is at the usual address and at all addresses of its area without another chip.
//
// Parameters:
//   - chip: the chip.
//   - address: the address, which has an effect only for the other chips.
func (m *Machine) AddChip(chip Chip, address uint16) error {
	s := &soundChip{Chip: chip, scheduler: &m.scheduler}
	chip.Write(volume, 15)
	const firstSlot, endSlot, expansion = firstChip >> 5 % deviceSlots, 0xd800 >> 5 % deviceSlots, 0xde00 >> 5 % deviceSlots
	if len(m.chips) == 0 {
		for i := firstSlot; i < endSlot; i++ {
			m.memory.devices[i] = s
		}
	} else {
		slot := int(address >> 5 % deviceSlots)
		if address/pageSize != devicePage || slot < firstSlot || slot >= endSlot && slot < expansion {
			return fmt.Errorf("a sound chip cannot be at the address $%04x", address)
		}
		m.memory.devices[slot] = s
	}
	m.chips = append(m.chips, s)
	return nil
}

// PowerOn runs the computer for some time without a program. Thus the video chip and the sound chips are not in their start
// state when the program starts.
//
// Parameters:
//   - events: the number of events of the chips.
func (m *Machine) PowerOn(events int) {
	for range events {
		m.scheduler.runNext(1)
	}
	for _, chip := range m.chips {
		chip.synchronize()
		chip.samples = chip.samples[:0]
	}
}

// RAM returns the memory.
func (m *Machine) RAM() []uint8 { return m.memory.ram[:] }

// PatchBasic replaces a part of the programming language. The part must not go to a different page.
//
// Parameters:
//   - address: the address.
//   - code: the new bytes.
func (m *Machine) PatchBasic(address uint16, code ...uint8) {
	copy(m.memory.rom.basic[address/pageSize-basicPage][address%pageSize:], code)
}

// Start starts the processor.
//
// Parameters:
//   - address: the address of the first instruction.
func (m *Machine) Start(address uint16) {
	setWord(m.memory.rom.kernal[1][vectorReset%pageSize:], address)
	m.cpu.reset()
}

// Run continues the program until each sound chip has a number of samples. The result has the samples of each chip. It is
// correct until the next use of the machine.
//
// Parameters:
//   - samples: the number of samples.
func (m *Machine) Run(samples int) ([][]int16, error) {
	const part = 1000 // The number of steps between two checks.
	if len(m.chips) == 0 {
		return nil, errors.New("the computer has no sound chip")
	}
	for _, chip := range m.chips {
		chip.samples = chip.samples[:copy(chip.samples, chip.samples[min(chip.used, len(chip.samples)):])]
		chip.used = 0
	}
	for len(m.chips[0].samples) < samples && m.cpu.err == nil {
		for steps := 0; steps < part && m.cpu.err == nil; {
			steps += m.scheduler.runNext(part - steps)
		}
		for _, chip := range m.chips {
			chip.synchronize()
		}
	}
	result := make([][]int16, len(m.chips))
	for i, chip := range m.chips {
		chip.used = min(samples, len(chip.samples))
		result[i] = chip.samples[:chip.used]
	}
	if len(result[0]) < samples {
		return result, m.cpu.err
	}
	return result, nil
}

// soundChip connects a sound chip to the bus. The chip does its work only when a program uses it or when the player needs the
// samples.
type soundChip struct {
	Chip
	*scheduler
	last    int64 // The cycle to which the chip did its work.
	samples []int16
	used    int // The number of samples that Run returned.
}

// synchronize does the work until the present cycle.
func (s *soundChip) synchronize() {
	now := s.time(phase1)
	s.samples = s.Clock(int(now-s.last), s.samples)
	s.last = now
}

// peek returns the value of a register.
//
// Parameters:
//   - address: the address, of which only the lowest 5 bits have an effect.
func (s *soundChip) peek(address uint16) uint8 {
	s.synchronize()
	return s.Read(int(address % chipRegisters))
}

// poke sets a register.
//
// Parameters:
//   - address: the address, of which only the lowest 5 bits have an effect.
//   - value: the new value.
func (s *soundChip) poke(address uint16, value uint8) {
	s.synchronize()
	s.Write(int(address%chipRegisters), value)
}
