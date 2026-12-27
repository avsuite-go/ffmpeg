// Memory of the Commodore 64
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

// Ported to Go from mmu.h, mmu.cpp, ZeroRAMBank.h, SystemRAMBank.h, SystemROMBanks.h and ColorRAMBank.h in libsidplayfp 3.2.0.

package c64

import "encoding/binary"

// The sizes of the memories.
const (
	pageSize       = 1 << 12 // The size of the parts that the processor port can switch.
	pageCount      = 16
	KernalSize     = 2 * pageSize // KernalSize is the size of the ROM with the operating system.
	BasicSize      = 2 * pageSize // BasicSize is the size of the ROM with the programming language.
	CharactersSize = pageSize     // CharactersSize is the size of the ROM with the characters.
)

// The first pages of the memories that are not RAM.
const (
	basicPage   = 0xa
	devicePage  = 0xd
	kernalPage  = 0xe
	deviceSlots = 128 // The number of parts of the page devicePage. A part has 32 bytes.
)

// The bits of the processor port that select the memories.
const (
	portBasic = 1 << iota
	portKernal
	portDevices
)

// device is a chip at addresses of the memory.
type device interface {
	peek(address uint16) uint8
	poke(address uint16, value uint8)
}

// page is a part of the memory.
type page [pageSize]uint8

// memory connects the processor to the RAM, the ROM and the chips.
type memory struct {
	*scheduler
	ram     [pageCount * pageSize]uint8
	rom     struct{ kernal, basic [2]page }
	letters page
	readers [pageCount]*page // The pages for the processor. The chips have the value nil.
	devices [deviceSlots]device
	random  uint32
	port    processorPort
}

// newMemory creates a memory with the contents that the RAM has after the power comes on.
//
// Parameters:
//   - s: the scheduler.
func newMemory(s *scheduler) *memory {
	m := &memory{scheduler: s, random: 3686734}
	for i := range m.ram {
		// The value changes with each block of 16 KiB. In each group of 8 bytes, the 4 bytes in the middle have the opposite value.
		if isOn := i>>14&1 != 0; isOn != ((i+6)&7 < 4) {
			m.ram[i] = 0xff
		}
	}
	for i := range m.readers {
		m.readers[i] = m.ramPage(i)
	}
	m.port.data, m.port.pins = 0x3f, 0x3f
	m.updatePort()
	return m
}

// ramPage returns a page of the RAM.
//
// Parameters:
//   - index: the number of the page.
func (m *memory) ramPage(index int) *page { return (*page)(m.ram[index*pageSize:]) }

// selectPages sets the memories that the processor can read.
//
// Parameters:
//   - port: the lowest 3 bits of the processor port.
func (m *memory) selectPages(port uint8) {
	hasBasic, hasKernal := port&(portBasic|portKernal) == portBasic|portKernal, port&portKernal != 0
	for i := range 2 {
		m.readers[basicPage+i], m.readers[kernalPage+i] = m.ramPage(basicPage+i), m.ramPage(kernalPage+i)
		if hasBasic {
			m.readers[basicPage+i] = &m.rom.basic[i]
		}
		if hasKernal {
			m.readers[kernalPage+i] = &m.rom.kernal[i]
		}
	}
	switch {
	case port&(portBasic|portKernal) == 0:
		m.readers[devicePage] = m.ramPage(devicePage)
	case port&portDevices != 0:
		m.readers[devicePage] = nil
	default:
		m.readers[devicePage] = &m.letters
	}
}

// read returns the byte at an address for the processor.
//
// Parameters:
//   - address: the address.
func (m *memory) read(address uint16) uint8 {
	if address < 2 {
		return m.readPort(address)
	}
	if page := m.readers[address/pageSize]; page != nil {
		return page[address%pageSize]
	}
	return m.devices[address>>5%deviceSlots].peek(address)
}

// write sets the byte at an address for the processor. A write to a ROM goes to the RAM.
//
// Parameters:
//   - address: the address.
//   - value: the byte.
func (m *memory) write(address uint16, value uint8) {
	if m.readers[address/pageSize] == nil {
		m.devices[address>>5%deviceSlots].poke(address, value)
		return
	}
	if address < 2 {
		m.writePort(address, value)
		value = m.noise()
	}
	m.ram[address] = value
}

// noise returns the value of a bus that no device drives.
func (m *memory) noise() uint8 {
	m.random = m.random*1664525 + 1013904223
	return uint8(m.random)
}

// setWord writes a number with two bytes to a memory.
//
// Parameters:
//   - data: the position in the memory.
//   - value: the number.
func setWord(data []uint8, value uint16) { binary.LittleEndian.PutUint16(data, value) }

// processorPort is the port at the addresses 0 and 1, which selects the memories.
type processorPort struct {
	direction uint8 // The bits that are outputs.
	data      uint8
	pins      uint8 // The levels of the outputs.
	value     uint8 // The value that a program reads.
	floating  [2]floatingPin
}

// The bits of the port that have no connection start at this bit.
const firstFloating = 6

// floatingPin is a pin without a connection. When it becomes an input, it keeps its level for some time.
type floatingPin struct {
	level uint8
	end   int64 // The cycle in which the level goes to 0.
}

// updatePort calculates the levels after a change of the port.
func (m *memory) updatePort() {
	const (
		pulled = 0x17 // The inputs with a resistor that makes the level high.
		motor  = 0x20
	)
	p := &m.port
	p.pins = p.pins&^p.direction | p.data&p.direction
	p.value = (p.data | ^p.direction) & (p.pins | pulled)
	if p.direction&motor == 0 {
		p.value &^= motor
	}
	m.selectPages((p.data | ^p.direction) & 7)
}

// readPort reads the port.
//
// Parameters:
//   - address: 0 for the direction, or 1 for the data.
func (m *memory) readPort(address uint16) uint8 {
	p := &m.port
	if address == 0 {
		return p.direction
	}
	value := p.value
	for i := range p.floating {
		mask := uint8(1) << (firstFloating + i)
		if p.direction&mask != 0 {
			continue
		}
		pin := &p.floating[i]
		if pin.end < m.time(phase2) {
			pin.level = 0
		}
		value = value&^mask | pin.level
	}
	return value
}

// writePort changes the port.
//
// Parameters:
//   - address: 0 for the direction, or 1 for the data.
//   - value: the new value.
func (m *memory) writePort(address uint16, value uint8) {
	const duration = 350000 // The number of cycles in which a pin without a connection keeps its level.
	p := &m.port
	changed, level := p.direction, value
	if address == 0 {
		// Only the pins that become inputs keep their level.
		changed, level = p.direction&^value, p.data
	}
	for i := range p.floating {
		if mask := uint8(1) << (firstFloating + i); changed&mask != 0 {
			p.floating[i] = floatingPin{level & mask, m.time(phase2) + duration}
		}
	}
	if address == 0 {
		p.direction = value
	} else {
		p.data = value
	}
	m.updatePort()
}

// openBus is a part of the memory without a device.
type openBus struct{ *memory }

func (b openBus) peek(uint16) uint8  { return b.noise() }
func (b openBus) poke(uint16, uint8) {}

// colours is the memory for the colours of the characters. Each byte has only 4 bits.
type colours [1024]uint8

func (c *colours) peek(address uint16) uint8        { return c[address%1024] }
func (c *colours) poke(address uint16, value uint8) { c[address%1024] = value & 15 }

// kernalCode are bytes at an address of the operating system.
type kernalCode struct {
	address uint16
	code    []uint8
}

// These instructions keep the registers at the start of an interrupt and load them at its end.
var (
	saveRegisters = []uint8{0x48, 0x8a, 0x48, 0x98, 0x48}
	loadRegisters = []uint8{0x68, 0xa8, 0x68, 0xaa, 0x68}
)

// kernalParts are the parts of the operating system that music needs. The original is not free. Thus these parts only do
// interrupts, and the other functions return immediately.
var kernalParts = []kernalCode{
	{0xea31, []uint8{0x4c, 0x7e, 0xea}}, // JMP $ea7e: the end of an interrupt.
	{0xea7e, []uint8{0x0c, 0x0d, 0xdc}}, // NOP $dc0d: removes the cause of the interrupt.
	{0xea81, loadRegisters},
	{0xea86, []uint8{0x40}},                   // RTI
	{0xfce2, []uint8{0x02}},                   // The start after a reset stops the processor.
	{0xfe43, []uint8{0x78, 0x6c, 0x18, 0x03}}, // SEI and JMP ($0318): the interrupt NMI.
	{0xfe47, saveRegisters},
	{0xfebc, loadRegisters},
	{0xfec1, []uint8{0x40}}, // RTI
	{0xff48, saveRegisters},
	{0xff4d, []uint8{0x6c, 0x14, 0x03}}, // JMP ($0314): the interrupt IRQ.
}

// kernalFunctions are the addresses of the functions, which are the destinations of the table at the end of the operating system.
var kernalFunctions = []uint16{
	0xff5b, 0xfda3, 0xfd50, 0xfd15, 0xfd1a, 0xfe18, 0xedb9, 0xedc7, 0xfe25, 0xfe34, 0xea87, 0xfe21, 0xee13, 0xeddd, 0xedef, 0xedfe,
	0xed0c, 0xed09, 0xfe07, 0xfe00, 0xfdf9, 0xf34a, 0xf291, 0xf20e, 0xf250, 0xf333, 0xf157, 0xf1ca, 0xf49e, 0xf5dd, 0xf6e4, 0xf6dd,
	0xf6ed, 0xf13e, 0xf32f, 0xf69b, 0xe505, 0xe50a, 0xe500,
}

// The addresses in the operating system with the vectors and with the table of the functions.
const (
	functionTable = 0xff81
	vectorNMI     = 0xfffa
	vectorReset   = 0xfffc
	vectorIRQ     = 0xfffe
)

// makeKernal makes a small operating system.
func makeKernal() []uint8 {
	const (
		nop          = 0xea
		returnCode   = 0x60
		functionSize = 3
	)
	kernal := make([]uint8, KernalSize)
	for i := range kernal {
		kernal[i] = nop
	}
	for _, part := range kernalParts {
		copy(kernal[part.address%KernalSize:], part.code)
	}
	setWord(kernal[vectorNMI%KernalSize:], 0xfe43)
	setWord(kernal[vectorReset%KernalSize:], 0xfce2)
	setWord(kernal[vectorIRQ%KernalSize:], 0xff48)
	for i, address := range kernalFunctions {
		kernal[address%KernalSize] = returnCode
		kernal[(functionTable+functionSize*i)%KernalSize] = returnCode
	}
	return kernal
}

// loadROM copies an image of a ROM to pages.
//
// Parameters:
//   - pages: the pages.
//   - image: the image.
func loadROM(pages []page, image []uint8) {
	for i := range pages {
		copy(pages[i][:], image[min(i*pageSize, len(image)):])
	}
}
