// Instructions of the processor MOS6510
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

// Ported to Go from mos6510.cpp and opcodes.h in libsidplayfp 3.2.0.

package c64

const (
	codeCLI = 0x58
	codeSEI = 0x78
)

// step is one step of an instruction.
type step struct {
	run     func(*cpu)
	isWrite bool // The step writes to the bus, thus the video chip cannot stop the processor before it.
}

// addressing is a method to get the address of the operand.
type addressing uint8

const (
	implied   addressing = iota
	immediate            // The operand is a value.
	zero
	zeroX
	zeroY
	absolute
	absoluteX
	absoluteY
	indirectX
	indirectY
	jumpAbsolute
	jumpIndirect
	subroutine
	addressings
)

// access is the use of the operand.
type access uint8

const (
	accessNone   access = iota
	accessRead          // The instruction reads the operand.
	accessModify        // The instruction reads the operand, and writes it two times.
	accessWrite
)

// addressSteps has the steps that get the address. A second set, where it exists, does not have the step that corrects the
// address when this is not necessary. Only instructions that read use it.
var addressSteps = [addressings]struct {
	steps, fast []func(*cpu)
	hasMemory   bool // The operand is in the memory.
}{
	implied:      {steps: []func(*cpu){(*cpu).fetchUnused}},
	immediate:    {steps: []func(*cpu){(*cpu).fetchData}},
	zero:         {steps: []func(*cpu){(*cpu).fetchLow}, hasMemory: true},
	zeroX:        {steps: []func(*cpu){(*cpu).fetchLowX, (*cpu).wait}, hasMemory: true},
	zeroY:        {steps: []func(*cpu){(*cpu).fetchLowY, (*cpu).wait}, hasMemory: true},
	absolute:     {steps: []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHigh}, hasMemory: true},
	jumpAbsolute: {steps: []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHigh}},
	jumpIndirect: {steps: []func(*cpu){(*cpu).fetchPointerLow, (*cpu).fetchPointerHigh, (*cpu).readAddressLow, (*cpu).readAddressHigh}},
	subroutine:   {steps: []func(*cpu){(*cpu).fetchLow}},
	absoluteX: {
		steps:     []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHighX, (*cpu).readWrongAddress},
		fast:      []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHighXFast, (*cpu).readWrongAddress},
		hasMemory: true,
	},
	absoluteY: {
		steps:     []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHighY, (*cpu).readWrongAddress},
		fast:      []func(*cpu){(*cpu).fetchLow, (*cpu).fetchHighYFast, (*cpu).readWrongAddress},
		hasMemory: true,
	},
	indirectX: {
		steps:     []func(*cpu){(*cpu).fetchPointerLow, (*cpu).indexPointer, (*cpu).readAddressLow, (*cpu).readAddressHigh},
		hasMemory: true,
	},
	indirectY: {
		steps:     []func(*cpu){(*cpu).fetchPointerLow, (*cpu).readAddressLow, (*cpu).readAddressHighY, (*cpu).readWrongAddress},
		fast:      []func(*cpu){(*cpu).fetchPointerLow, (*cpu).readAddressLow, (*cpu).readAddressHighYFast, (*cpu).readWrongAddress},
		hasMemory: true,
	},
}

// codes are the instruction codes of an instruction for its addressing methods.
type codes map[addressing][]int

// instruction is an instruction with all its addressing methods.
type instruction struct {
	codes  codes
	access access
	steps  []step
}

// last makes an instruction whose last step reads the next instruction at the same time.
//
// Parameters:
//   - use: the use of the operand.
//   - run: the effect of the instruction.
//   - c: the instruction codes.
func last(use access, run func(*cpu), c codes) instruction {
	return instruction{c, use, []step{{run: func(c *cpu) {
		run(c)
		c.nextInstruction()
	}}}}
}

// inRegister makes an instruction that changes only registers.
//
// Parameters:
//   - code: the instruction code.
//   - run: the effect of the instruction.
func inRegister(code int, run func(*cpu)) instruction {
	return last(accessNone, run, codes{implied: {code}})
}

// modify makes an instruction that changes a byte in the memory. The processor writes the old value before the new value.
//
// Parameters:
//   - run: the effect of the instruction.
//   - c: the instruction codes.
func modify(run func(*cpu), c codes) instruction {
	return instruction{c, accessModify, []step{{func(c *cpu) {
		c.writeData()
		run(c)
	}, true}, {(*cpu).writeData, true}}}
}

// store makes an instruction that writes a byte to the memory.
//
// Parameters:
//   - value: returns the byte.
//   - c: the instruction codes.
func store(value func(*cpu) uint8, c codes) instruction {
	return instruction{c, accessWrite, []step{{func(c *cpu) {
		c.data = value(c)
		c.writeData()
	}, true}}}
}

// storeHigh makes an instruction that writes a byte and has a fault: the processor combines the byte with the high byte of the
// address.
//
// Parameters:
//   - value: returns the byte.
//   - c: the instruction codes.
func storeHigh(value func(*cpu) uint8, c codes) instruction {
	return instruction{c, accessWrite, []step{{func(c *cpu) {
		c.data = value(c)
		high := uint8(c.address >> 8)
		if c.hasCarry {
			c.address = c.address&0xff | uint16(high&c.data)<<8
		} else {
			high++
		}
		if !c.wasStopped {
			c.data &= high
		}
		c.writeData()
	}, true}}}
}

// branch makes an instruction that jumps if a condition is true.
//
// Parameters:
//   - code: the instruction code.
//   - flag: the bit of the status register.
//   - value: the value of the bit for a jump.
func branch(code int, flag uint8, value bool) instruction {
	return instruction{codes{immediate: {code}}, accessNone, []step{{run: func(c *cpu) {
		if c.has(flag) != value {
			c.nextInstruction()
			return
		}
		c.jumpRelative()
	}}, {run: func(c *cpu) {
		// The processor corrects the high byte of the address.
		c.read(c.address)
		if c.data < 0x80 {
			c.pc += 0x100
		} else {
			c.pc -= 0x100
		}
	}}}}
}

// jumpRelative adds the operand to the low byte of the program counter.
func (c *cpu) jumpRelative() {
	c.read(c.pc)
	sum := c.pc&0xff + uint16(c.data)
	c.hasCarry = (sum > 0xff) != (c.data > 0x7f)
	c.address = c.pc&0xff00 | sum&0xff
	c.pc = c.address
	if c.hasCarry {
		return
	}
	c.step++
	// A jump without a correction makes an interrupt come one instruction later.
	if c.interruptStep>>3 == c.step>>3 {
		c.interruptStep += 2
	}
}

// add adds the operand and the carry to the accumulator.
func (c *cpu) add() {
	carry := uint(c.flags & flagCarry)
	a, data := uint(c.a), uint(c.data)
	sum := a + data + carry
	if !c.has(flagDecimal) {
		c.set(flagCarry, sum > 0xff)
		c.set(flagOverflow, (sum^a)&0x80 != 0 && (a^data)&0x80 == 0)
		c.a = uint8(sum)
		c.setResult(c.a)
		return
	}
	low, high := a&15+data&15+carry, a&0xf0+data&0xf0
	if low > 9 {
		low += 6
	}
	if low > 15 {
		high += 0x10
	}
	c.set(flagZero, uint8(sum) == 0)
	c.set(flagNegative, high&0x80 != 0)
	c.set(flagOverflow, (high^a)&0x80 != 0 && (a^data)&0x80 == 0)
	if high > 0x90 {
		high += 0x60
	}
	c.set(flagCarry, high > 0xff)
	c.a = uint8(high | low&15)
}

// subtract subtracts the operand and the inverse of the carry from the accumulator.
func (c *cpu) subtract() {
	borrow := uint(^c.flags & flagCarry)
	a, data := uint(c.a), uint(c.data)
	difference := a - data - borrow
	isDecimal := c.has(flagDecimal)
	c.set(flagCarry, difference < 0x100)
	c.set(flagOverflow, (difference^a)&0x80 != 0 && (a^data)&0x80 != 0)
	c.setResult(uint8(difference))
	c.a = uint8(difference)
	if !isDecimal {
		return
	}
	low, high := a&15-data&15-borrow, a&0xf0-data&0xf0
	if low&0x10 != 0 {
		low -= 6
		high -= 0x10
	}
	if high&0x100 != 0 {
		high -= 0x60
	}
	c.a = uint8(high | low&15)
}

// compare compares a register with the operand.
//
// Parameters:
//   - register: the value of the register.
func (c *cpu) compare(register uint8) {
	c.setResult(register - c.data)
	c.set(flagCarry, register >= c.data)
}

// setA sets the accumulator and the bits for its value.
//
// Parameters:
//   - value: the new value.
func (c *cpu) setA(value uint8) {
	c.a = value
	c.setResult(value)
}

// shiftLeft moves the bits of a value to the left. The highest bit goes to the carry.
//
// Parameters:
//   - value: the value.
//   - low: the new lowest bit.
func (c *cpu) shiftLeft(value, low uint8) uint8 {
	c.set(flagCarry, value&0x80 != 0)
	value = value<<1 | low
	c.setResult(value)
	return value
}

// shiftRight moves the bits of a value to the right. The lowest bit goes to the carry.
//
// Parameters:
//   - value: the value.
//   - high: the new highest bit, 0 or 1.
func (c *cpu) shiftRight(value, high uint8) uint8 {
	c.set(flagCarry, value&1 != 0)
	value = value>>1 | high<<7
	c.setResult(value)
	return value
}

// carry returns the carry as a number.
func (c *cpu) carry() uint8 { return c.flags & flagCarry }

// arr does the instruction ARR, which is a combination of AND and ROR with parts of the circuit for decimal numbers.
func (c *cpu) arr() {
	data, carry := c.data&c.a, c.has(flagCarry)
	c.a = data>>1 | c.carry()<<7
	if !c.has(flagDecimal) {
		c.setResult(c.a)
		c.set(flagCarry, c.a&0x40 != 0)
		c.set(flagOverflow, c.a&0x40^c.a&0x20<<1 != 0)
		return
	}
	c.set(flagNegative, carry)
	c.set(flagZero, c.a == 0)
	c.set(flagOverflow, (data^c.a)&0x40 != 0)
	if data&15+data&1 > 5 {
		c.a = c.a&0xf0 | (c.a+6)&15
	}
	hasCarry := (uint(data)+uint(data&0x10))&0x1f0 > 0x50
	if c.set(flagCarry, hasCarry); hasCarry {
		c.a += 0x60
	}
}

// These are the constants of two instructions whose result is not the same in all processors.
const (
	magicLXA = 0xee
	magicANE = 0xef
)

// instructions has all instructions. The processor also has instructions that are not in its documentation, such as SLO, and
// many programs use them.
var instructions = []instruction{
	last(accessRead, (*cpu).add, codes{
		immediate: {0x69}, zero: {0x65}, zeroX: {0x75}, absolute: {0x6d}, absoluteX: {0x7d}, absoluteY: {0x79},
		indirectX: {0x61}, indirectY: {0x71},
	}),
	last(accessRead, (*cpu).subtract, codes{
		immediate: {0xe9, 0xeb}, zero: {0xe5}, zeroX: {0xf5}, absolute: {0xed}, absoluteX: {0xfd}, absoluteY: {0xf9},
		indirectX: {0xe1}, indirectY: {0xf1},
	}),
	last(accessRead, func(c *cpu) { c.setA(c.a & c.data) }, codes{ // AND
		immediate: {0x29}, zero: {0x25}, zeroX: {0x35}, absolute: {0x2d}, absoluteX: {0x3d}, absoluteY: {0x39},
		indirectX: {0x21}, indirectY: {0x31},
	}),
	last(accessRead, func(c *cpu) { c.setA(c.a | c.data) }, codes{ // ORA
		immediate: {0x09}, zero: {0x05}, zeroX: {0x15}, absolute: {0x0d}, absoluteX: {0x1d}, absoluteY: {0x19},
		indirectX: {0x01}, indirectY: {0x11},
	}),
	last(accessRead, func(c *cpu) { c.setA(c.a ^ c.data) }, codes{ // EOR
		immediate: {0x49}, zero: {0x45}, zeroX: {0x55}, absolute: {0x4d}, absoluteX: {0x5d}, absoluteY: {0x59},
		indirectX: {0x41}, indirectY: {0x51},
	}),
	last(accessRead, func(c *cpu) { c.compare(c.a) }, codes{ // CMP
		immediate: {0xc9}, zero: {0xc5}, zeroX: {0xd5}, absolute: {0xcd}, absoluteX: {0xdd}, absoluteY: {0xd9},
		indirectX: {0xc1}, indirectY: {0xd1},
	}),
	last(accessRead, func(c *cpu) { c.compare(c.x) }, codes{immediate: {0xe0}, zero: {0xe4}, absolute: {0xec}}), // CPX
	last(accessRead, func(c *cpu) { c.compare(c.y) }, codes{immediate: {0xc0}, zero: {0xc4}, absolute: {0xcc}}), // CPY
	last(accessRead, func(c *cpu) { // BIT
		c.set(flagZero, c.a&c.data == 0)
		c.flags = c.flags&^(flagNegative|flagOverflow) | c.data&(flagNegative|flagOverflow)
	}, codes{zero: {0x24}, absolute: {0x2c}}),

	last(accessRead, func(c *cpu) { c.setA(c.data) }, codes{ // LDA
		immediate: {0xa9}, zero: {0xa5}, zeroX: {0xb5}, absolute: {0xad}, absoluteX: {0xbd}, absoluteY: {0xb9},
		indirectX: {0xa1}, indirectY: {0xb1},
	}),
	last(accessRead, func(c *cpu) { // LDX
		c.x = c.data
		c.setResult(c.x)
	}, codes{immediate: {0xa2}, zero: {0xa6}, zeroY: {0xb6}, absolute: {0xae}, absoluteY: {0xbe}}),
	last(accessRead, func(c *cpu) { // LDY
		c.y = c.data
		c.setResult(c.y)
	}, codes{immediate: {0xa0}, zero: {0xa4}, zeroX: {0xb4}, absolute: {0xac}, absoluteX: {0xbc}}),
	last(accessRead, func(c *cpu) { // LAX
		c.setA(c.data)
		c.x = c.data
	}, codes{zero: {0xa7}, zeroY: {0xb7}, absolute: {0xaf}, absoluteY: {0xbf}, indirectX: {0xa3}, indirectY: {0xb3}}),
	last(accessRead, func(c *cpu) { // LAS
		c.setA(c.data & c.stack)
		c.x, c.stack = c.a, c.a
	}, codes{absoluteY: {0xbb}}),
	{codes{ // NOP with an operand
		immediate: {0x80, 0x82, 0xc2, 0xe2, 0x89}, zero: {0x04, 0x44, 0x64}, zeroX: {0x14, 0x34, 0x54, 0x74, 0xd4, 0xf4},
		absolute: {0x0c}, absoluteX: {0x1c, 0x3c, 0x5c, 0x7c, 0xdc, 0xfc},
	}, accessRead, nil},

	store(func(c *cpu) uint8 { return c.a }, codes{ // STA
		zero: {0x85}, zeroX: {0x95}, absolute: {0x8d}, absoluteX: {0x9d}, absoluteY: {0x99}, indirectX: {0x81}, indirectY: {0x91},
	}),
	store(func(c *cpu) uint8 { return c.x }, codes{zero: {0x86}, zeroY: {0x96}, absolute: {0x8e}}),                          // STX
	store(func(c *cpu) uint8 { return c.y }, codes{zero: {0x84}, zeroX: {0x94}, absolute: {0x8c}}),                          // STY
	store(func(c *cpu) uint8 { return c.a & c.x }, codes{zero: {0x87}, zeroY: {0x97}, absolute: {0x8f}, indirectX: {0x83}}), // SAX
	storeHigh(func(c *cpu) uint8 { return c.a & c.x }, codes{absoluteY: {0x9f}, indirectY: {0x93}}),                         // SHA
	storeHigh(func(c *cpu) uint8 { return c.x }, codes{absoluteY: {0x9e}}),                                                  // SHX
	storeHigh(func(c *cpu) uint8 { return c.y }, codes{absoluteX: {0x9c}}),                                                  // SHY
	storeHigh(func(c *cpu) uint8 { // SHS
		c.stack = c.a & c.x
		return c.stack
	}, codes{absoluteY: {0x9b}}),

	modify(func(c *cpu) { // INC
		c.data++
		c.setResult(c.data)
	}, codes{zero: {0xe6}, zeroX: {0xf6}, absolute: {0xee}, absoluteX: {0xfe}}),
	modify(func(c *cpu) { // DEC
		c.data--
		c.setResult(c.data)
	}, codes{zero: {0xc6}, zeroX: {0xd6}, absolute: {0xce}, absoluteX: {0xde}}),
	modify(func(c *cpu) { c.data = c.shiftLeft(c.data, 0) }, codes{ // ASL
		zero: {0x06}, zeroX: {0x16}, absolute: {0x0e}, absoluteX: {0x1e},
	}),
	modify(func(c *cpu) { c.data = c.shiftLeft(c.data, c.carry()) }, codes{ // ROL
		zero: {0x26}, zeroX: {0x36}, absolute: {0x2e}, absoluteX: {0x3e},
	}),
	modify(func(c *cpu) { c.data = c.shiftRight(c.data, 0) }, codes{ // LSR
		zero: {0x46}, zeroX: {0x56}, absolute: {0x4e}, absoluteX: {0x5e},
	}),
	modify(func(c *cpu) { c.data = c.shiftRight(c.data, c.carry()) }, codes{ // ROR
		zero: {0x66}, zeroX: {0x76}, absolute: {0x6e}, absoluteX: {0x7e},
	}),
	modify(func(c *cpu) { // SLO: ASL and ORA
		c.data = c.shiftLeft(c.data, 0)
		c.setA(c.a | c.data)
	}, modifyCodes(0x07)),
	modify(func(c *cpu) { // RLA: ROL and AND
		c.data = c.shiftLeft(c.data, c.carry())
		c.setA(c.a & c.data)
	}, modifyCodes(0x27)),
	modify(func(c *cpu) { // SRE: LSR and EOR
		c.data = c.shiftRight(c.data, 0)
		c.setA(c.a ^ c.data)
	}, modifyCodes(0x47)),
	modify(func(c *cpu) { // RRA: ROR and ADC
		c.data = c.shiftRight(c.data, c.carry())
		c.add()
	}, modifyCodes(0x67)),
	modify(func(c *cpu) { // DCP: DEC and CMP
		c.data--
		c.compare(c.a)
	}, modifyCodes(0xc7)),
	modify(func(c *cpu) { // ISB: INC and SBC
		c.data++
		c.subtract()
	}, modifyCodes(0xe7)),

	inRegister(0x0a, func(c *cpu) { c.a = c.shiftLeft(c.a, 0) }),          // ASL
	inRegister(0x2a, func(c *cpu) { c.a = c.shiftLeft(c.a, c.carry()) }),  // ROL
	inRegister(0x4a, func(c *cpu) { c.a = c.shiftRight(c.a, 0) }),         // LSR
	inRegister(0x6a, func(c *cpu) { c.a = c.shiftRight(c.a, c.carry()) }), // ROR
	inRegister(0x18, func(c *cpu) { c.set(flagCarry, false) }),            // CLC
	inRegister(0x38, func(c *cpu) { c.set(flagCarry, true) }),             // SEC
	inRegister(0xb8, func(c *cpu) { c.set(flagOverflow, false) }),         // CLV
	inRegister(0xd8, func(c *cpu) { c.set(flagDecimal, false) }),          // CLD
	inRegister(0xf8, func(c *cpu) { c.set(flagDecimal, true) }),           // SED
	inRegister(codeCLI, func(c *cpu) {
		c.set(flagInterrupt, false)
		c.findInterruptStep()
	}),
	{codes{implied: {codeSEI}}, accessNone, []step{{run: func(c *cpu) {
		c.set(flagInterrupt, true)
		c.nextInstruction()
		c.removeIRQ()
	}}}},
	inRegister(0xe8, func(c *cpu) { // INX
		c.x++
		c.setResult(c.x)
	}),
	inRegister(0xc8, func(c *cpu) { // INY
		c.y++
		c.setResult(c.y)
	}),
	inRegister(0xca, func(c *cpu) { // DEX
		c.x--
		c.setResult(c.x)
	}),
	inRegister(0x88, func(c *cpu) { // DEY
		c.y--
		c.setResult(c.y)
	}),
	inRegister(0xaa, func(c *cpu) { // TAX
		c.x = c.a
		c.setResult(c.x)
	}),
	inRegister(0xa8, func(c *cpu) { // TAY
		c.y = c.a
		c.setResult(c.y)
	}),
	inRegister(0xba, func(c *cpu) { // TSX
		c.x = c.stack
		c.setResult(c.x)
	}),
	inRegister(0x9a, func(c *cpu) { c.stack = c.x }),                              // TXS
	inRegister(0x8a, func(c *cpu) { c.setA(c.x) }),                                // TXA
	inRegister(0x98, func(c *cpu) { c.setA(c.y) }),                                // TYA
	{codes{implied: {0xea, 0x1a, 0x3a, 0x5a, 0x7a, 0xda, 0xfa}}, accessNone, nil}, // NOP

	last(accessRead, func(c *cpu) { // ANC
		c.setA(c.a & c.data)
		c.set(flagCarry, c.has(flagNegative))
	}, codes{immediate: {0x0b, 0x2b}}),
	last(accessRead, func(c *cpu) { c.a = c.shiftRight(c.a&c.data, 0) }, codes{immediate: {0x4b}}), // ASR
	last(accessRead, (*cpu).arr, codes{immediate: {0x6b}}),
	last(accessRead, func(c *cpu) { c.setA((c.a | magicANE) & c.x & c.data) }, codes{immediate: {0x8b}}), // ANE
	last(accessRead, func(c *cpu) { // LXA
		c.setA((c.a | magicLXA) & c.data)
		c.x = c.a
	}, codes{immediate: {0xab}}),
	last(accessRead, func(c *cpu) { // SBX
		and := c.a & c.x
		c.compare(and)
		c.x = and - c.data
	}, codes{immediate: {0xcb}}),

	branch(0x10, flagNegative, false), // BPL
	branch(0x30, flagNegative, true),  // BMI
	branch(0x50, flagOverflow, false), // BVC
	branch(0x70, flagOverflow, true),  // BVS
	branch(0x90, flagCarry, false),    // BCC
	branch(0xb0, flagCarry, true),     // BCS
	branch(0xd0, flagZero, false),     // BNE
	branch(0xf0, flagZero, true),      // BEQ

	last(accessNone, func(c *cpu) { c.pc = c.address }, codes{jumpAbsolute: {0x4c}, jumpIndirect: {0x6c}}), // JMP
	{codes{subroutine: {0x20}}, accessNone, []step{ // JSR
		{run: (*cpu).wait}, {(*cpu).pushHigh, true}, {(*cpu).pushLow, true}, {run: (*cpu).fetchHigh}, {run: func(c *cpu) {
			c.pc = c.address
			c.nextInstruction()
		}},
	}},
	{codes{immediate: {0x00}}, accessNone, []step{ // BRK. The interrupts also use these steps.
		{(*cpu).pushHigh, true}, {(*cpu).pushLowAndSelect, true}, {(*cpu).pushFlags, true}, {run: (*cpu).readVectorLow},
		{run: (*cpu).readVectorHigh}, {run: (*cpu).fetch},
	}},
	{codes{immediate: {0x40}}, accessNone, []step{ // RTI
		{run: (*cpu).wait}, {run: (*cpu).popFlags}, {run: (*cpu).popLow}, {run: (*cpu).popHigh}, {run: func(c *cpu) {
			c.pc = c.address
			c.nextInstruction()
		}},
	}},
	{codes{immediate: {0x60}}, accessNone, []step{ // RTS
		{run: (*cpu).wait}, {run: (*cpu).popLow}, {run: (*cpu).popHigh}, {run: func(c *cpu) {
			c.read(c.address)
			c.pc = c.address + 1
		}},
	}},
	{codes{implied: {0x48}}, accessNone, []step{{func(c *cpu) { c.push(c.a) }, true}}},                        // PHA
	{codes{implied: {0x08}}, accessNone, []step{{(*cpu).pushFlags, true}}},                                    // PHP
	{codes{implied: {0x68}}, accessNone, []step{{run: (*cpu).wait}, {run: func(c *cpu) { c.setA(c.pop()) }}}}, // PLA
	{codes{implied: {0x28}}, accessNone, []step{{run: (*cpu).wait}, {run: (*cpu).popFlags}}},                  // PLP
}

// modifyCodes returns the codes of an instruction that changes a byte in the memory and the accumulator. These instructions
// have all addressing methods, and their codes are in the same sequence.
//
// Parameters:
//   - code: the code for an address in the first 256 bytes.
func modifyCodes(code int) codes {
	return codes{
		indirectX: {code - 4}, zero: {code}, absolute: {code + 8}, indirectY: {code + 12}, zeroX: {code + 16},
		absoluteY: {code + 20}, absoluteX: {code + 24},
	}
}

// steps has the steps of all instruction codes.
var steps [256 * stepsPerCode]step

func init() {
	for i := range steps {
		steps[i].run = (*cpu).halt
	}
	for _, instruction := range instructions {
		for method, list := range instruction.codes {
			for _, code := range list {
				instruction.assemble(steps[code*stepsPerCode:][:0], method)
			}
		}
	}
}

// assemble writes the steps of an instruction to the table.
//
// Parameters:
//   - table: the position in the table.
//   - method: the addressing method.
func (i *instruction) assemble(table []step, method addressing) {
	mode := &addressSteps[method]
	addressing := mode.steps
	if mode.fast != nil && i.access == accessRead {
		addressing = mode.fast
	}
	for _, run := range addressing {
		table = append(table, step{run: run})
	}
	if mode.hasMemory && (i.access == accessRead || i.access == accessModify) {
		table = append(table, step{run: (*cpu).readData})
	}
	// The next step after an instruction reads the next instruction. Some instructions do this in their last step.
	_ = append(append(table, i.steps...), step{run: (*cpu).nextInstruction})
}
