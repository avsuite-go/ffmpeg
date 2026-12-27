// Emulation of the processor MOS6510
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

// Ported to Go from mos6510.h, mos6510.cpp and flags.h in libsidplayfp 3.2.0.

package c64

import "fmt"

// The bits of the status register.
const (
	flagCarry = 1 << iota
	flagZero
	flagInterrupt // The processor ignores the interrupts from the pin IRQ.
	flagDecimal
	flagBreak
	flagUnused
	flagOverflow
	flagNegative
)

const (
	noInterrupt    = 1 << 16 // The value of interruptStep when there is no interrupt.
	interruptDelay = 2       // The number of steps before an interrupt has an effect.
	stackPage      = 0x100
	stepsPerCode   = 8 // The number of positions in the table of steps for one instruction code.
)

// bus is the memory of the computer.
type bus interface {
	read(address uint16) uint8
	write(address uint16, value uint8)
}

// cpu is a MOS6510. It does one step of an instruction in each cycle, and each step uses the bus one time.
//
// The video chip can stop the processor. The processor then finishes the steps that write to the bus, and waits at the first
// step that reads.
type cpu struct {
	*scheduler
	bus

	step          int // The position in the table of steps.
	interruptStep int // The step in which an interrupt came.

	hasIRQ, hasNMI bool
	isReady        bool // The video chip does not stop the processor.
	isInterrupt    bool // The present instruction is not in the program, but starts an interrupt.
	hasCarry       bool // The calculation of the address has a carry for the high byte.
	wasStopped     bool // The video chip stopped the processor before the last step of an instruction such as SHA.

	flags          uint8
	pc             uint16
	address        uint16
	pointer        uint16
	data           uint8
	stack, a, x, y uint8

	running, stopped, noIRQ event
	err                     error // The reason why the processor cannot continue.
}

// newCPU creates a processor.
//
// Parameters:
//   - s: the scheduler.
//   - memory: the memory.
func newCPU(s *scheduler, memory bus) *cpu {
	c := &cpu{scheduler: s, bus: memory}
	c.running.run, c.stopped.run, c.noIRQ.run = c.runSteps, c.waitForBus, c.removeIRQ
	return c
}

// runSteps does steps until an event of a different chip comes.
func (c *cpu) runSteps() {
	for {
		step := &steps[c.step]
		c.step++
		step.run(c)
		if !c.isReady || !c.nextStep() {
			break
		}
	}
	if c.err == nil {
		c.after(&c.running, 1)
	}
}

// waitForBus does the steps that write while the video chip uses the bus.
func (c *cpu) waitForBus() {
	step := &steps[c.step]
	if step.isWrite {
		c.step++
		step.run(c)
		c.after(&c.stopped, 1)
		return
	}
	// Some instructions have a part of their effect before the processor stops.
	switch c.step {
	case codeCLI * stepsPerCode:
		c.set(flagInterrupt, false)
		if c.hasIRQ && c.interruptStep == noInterrupt {
			c.interruptStep = -noInterrupt
		}
	case codeSEI * stepsPerCode:
		c.set(flagInterrupt, true)
		if !c.hasNMI && c.step <= c.interruptStep+interruptDelay {
			c.interruptStep = noInterrupt
		}
	case 0x93*stepsPerCode + 3, 0x9b*stepsPerCode + 2, 0x9c*stepsPerCode + 2, 0x9e*stepsPerCode + 2, 0x9f*stepsPerCode + 2:
		c.wasStopped = true
	}
	if c.interruptStep == c.step {
		c.interruptStep--
	}
}

// removeIRQ removes an interrupt whose cause is gone.
func (c *cpu) removeIRQ() {
	if !c.hasNMI {
		c.interruptStep = noInterrupt
	}
}

// setReady starts or stops the processor.
//
// Parameters:
//   - isReady: the processor can use the bus.
func (c *cpu) setReady(isReady bool) {
	c.isReady = isReady
	if isReady {
		c.cancel(&c.stopped)
		c.at(&c.running, 0, phase2)
	} else {
		c.cancel(&c.running)
		c.at(&c.stopped, 0, phase2)
	}
}

// triggerNMI starts an interrupt that a program cannot ignore.
func (c *cpu) triggerNMI() {
	c.hasNMI = true
	c.findInterruptStep()
	if !c.isReady {
		c.at(&c.stopped, 0, phase2)
	}
}

// triggerIRQ sets the pin IRQ.
func (c *cpu) triggerIRQ() {
	c.hasIRQ = true
	c.findInterruptStep()
	if !c.isReady && c.interruptStep == c.step {
		c.at(&c.stopped, 0, phase2)
	}
}

// clearIRQ clears the pin IRQ.
func (c *cpu) clearIRQ() {
	c.hasIRQ = false
	c.at(&c.noIRQ, interruptDelay, phase1)
}

// hasInterrupt reports whether there is an interrupt that the processor does not ignore.
func (c *cpu) hasInterrupt() bool { return c.hasNMI || c.hasIRQ && c.flags&flagInterrupt == 0 }

// findInterruptStep keeps the present step if this is the first cycle with an interrupt.
func (c *cpu) findInterruptStep() {
	if c.interruptStep == noInterrupt && c.hasInterrupt() {
		c.interruptStep = c.step
	}
}

// nextInstruction starts an interrupt or reads the next instruction.
func (c *cpu) nextInstruction() {
	if c.step <= c.interruptStep+interruptDelay {
		c.fetch()
		return
	}
	c.read(c.pc)
	c.step, c.isInterrupt, c.interruptStep = 0, true, noInterrupt
}

// fetch reads the next instruction code.
func (c *cpu) fetch() {
	const jump = 0x4c
	c.wasStopped = false
	start := c.pc
	code := c.read(start)
	c.step = int(code) * stepsPerCode
	c.pc++
	isMemory := start > 1 && start < 0xcffe || start >= 0xe000 && start < 0xfffe
	if code == jump && c.isReady && isMemory && c.read(start+1) == uint8(start) && c.read(start+2) == uint8(start>>8) &&
		!c.hasInterrupt() {
		c.skipLoops(3) // The instruction is a jump to its own address.
	}
	if !c.hasInterrupt() {
		c.interruptStep = noInterrupt
	} else if c.interruptStep != noInterrupt {
		c.interruptStep = -noInterrupt
	}
}

// halt stops the processor because of an instruction code that stops a real processor.
func (c *cpu) halt() {
	c.err = fmt.Errorf("the program has the instruction $%02x at the address $%04x, which stops the processor",
		(c.step-1)/stepsPerCode, c.pc-1)
	c.limit = 0
}

// initialize sets the registers to their values after a reset.
func (c *cpu) initialize() {
	c.stack, c.step, c.flags, c.pc = 0xff, 6, 0, 0
	c.hasIRQ, c.hasNMI, c.interruptStep = false, false, noInterrupt
	c.isReady, c.isInterrupt = true, false
	c.at(&c.running, 0, phase2)
}

// reset starts the program at the address in the reset vector.
func (c *cpu) reset() {
	const vector = 0xfffc
	c.initialize()
	c.write(0, 0x2f)
	c.write(1, 0x37)
	c.address = uint16(c.read(vector)) | uint16(c.read(vector+1))<<8
	c.pc = c.address
}

// set changes a bit of the status register.
//
// Parameters:
//   - flag: the bit.
//   - value: the new value of the bit.
func (c *cpu) set(flag uint8, value bool) {
	c.flags &^= flag
	if value {
		c.flags |= flag
	}
}

// has reports whether a bit of the status register is 1.
//
// Parameters:
//   - flag: the bit.
func (c *cpu) has(flag uint8) bool { return c.flags&flag != 0 }

// setResult sets the bits for a zero and for a negative number.
//
// Parameters:
//   - value: the result of an instruction.
func (c *cpu) setResult(value uint8) {
	c.flags = c.flags&^(flagZero|flagNegative) | value&flagNegative
	if value == 0 {
		c.flags |= flagZero
	}
}

// The steps that read an instruction and calculate an address follow.

// fetchUnused reads the byte after a code without an operand.
func (c *cpu) fetchUnused() { c.read(c.pc) }

// fetchData reads an operand with a value.
func (c *cpu) fetchData() {
	c.data = c.read(c.pc)
	if !c.isInterrupt {
		c.pc++
	}
}

// next reads the next byte of the program.
func (c *cpu) next() uint16 {
	value := c.read(c.pc)
	c.pc++
	return uint16(value)
}

// index adds a register to the low byte of the address. The carry goes to the high byte one step later.
//
// Parameters:
//   - register: the value of the register.
func (c *cpu) index(register uint8) {
	c.address += uint16(register)
	c.hasCarry = c.address > 0xff
	c.address &= 0xff
}

// skipCorrection skips the step that corrects the high byte of the address if there is no carry.
func (c *cpu) skipCorrection() {
	if !c.hasCarry {
		c.step++
	}
}

func (c *cpu) fetchLow()  { c.address = c.next() }
func (c *cpu) fetchLowX() { c.address = (c.next() + uint16(c.x)) & 0xff }
func (c *cpu) fetchLowY() { c.address = (c.next() + uint16(c.y)) & 0xff }
func (c *cpu) fetchHigh() { c.address |= c.next() << 8 }

func (c *cpu) fetchHighX() {
	c.index(c.x)
	c.fetchHigh()
}

func (c *cpu) fetchHighY() {
	c.index(c.y)
	c.fetchHigh()
}

func (c *cpu) fetchHighXFast() {
	c.fetchHighX()
	c.skipCorrection()
}

func (c *cpu) fetchHighYFast() {
	c.fetchHighY()
	c.skipCorrection()
}

// readWrongAddress reads from the address without the carry and then corrects the address.
func (c *cpu) readWrongAddress() {
	c.read(c.address)
	if c.hasCarry {
		c.address += 0x100
	}
}

func (c *cpu) fetchPointerLow()  { c.pointer = c.next() }
func (c *cpu) indexPointer()     { c.pointer = (c.pointer + uint16(c.x)) & 0xff }
func (c *cpu) fetchPointerHigh() { c.pointer |= c.next() << 8 }
func (c *cpu) readAddressLow()   { c.address = uint16(c.read(c.pointer)) }

// readAddressHigh reads the high byte of the address. The processor does not add a carry to the high byte of the pointer.
func (c *cpu) readAddressHigh() {
	c.pointer = c.pointer&0xff00 | (c.pointer+1)&0xff
	c.address |= uint16(c.read(c.pointer)) << 8
}

func (c *cpu) readAddressHighY() {
	c.index(c.y)
	c.readAddressHigh()
}

func (c *cpu) readAddressHighYFast() {
	c.readAddressHighY()
	c.skipCorrection()
}

func (c *cpu) readData()  { c.data = c.read(c.address) }
func (c *cpu) writeData() { c.write(c.address, c.data) }
func (c *cpu) wait()      {}

// The steps for the stack and for the interrupts follow.

// push writes a byte to the stack.
//
// Parameters:
//   - value: the byte.
func (c *cpu) push(value uint8) {
	c.write(stackPage|uint16(c.stack), value)
	c.stack--
}

// pop reads a byte from the stack.
func (c *cpu) pop() uint8 {
	c.stack++
	return c.read(stackPage | uint16(c.stack))
}

func (c *cpu) pushLow()  { c.push(uint8(c.pc)) }
func (c *cpu) pushHigh() { c.push(uint8(c.pc >> 8)) }
func (c *cpu) popLow()   { c.address = c.address&0xff00 | uint16(c.pop()) }
func (c *cpu) popHigh()  { c.address = c.address&0xff | uint16(c.pop())<<8 }

func (c *cpu) pushFlags() {
	flags := c.flags | flagUnused
	if !c.isInterrupt {
		flags |= flagBreak
	}
	c.push(flags)
}

func (c *cpu) popFlags() {
	c.flags = c.pop() &^ (flagBreak | flagUnused)
	c.findInterruptStep()
}

// pushLowAndSelect selects the interrupt, which can change until this step.
func (c *cpu) pushLowAndSelect() {
	c.pushLow()
	c.address = 0xfffe
	if c.hasNMI {
		c.address = 0xfffa
	}
	c.hasNMI = false
	c.findInterruptStep()
}

func (c *cpu) readVectorLow() {
	c.pc = c.pc&0xff00 | uint16(c.read(c.address))
	c.isInterrupt = false
}

func (c *cpu) readVectorHigh() {
	c.pc = c.pc&0xff | uint16(c.read(c.address+1))<<8
	c.set(flagInterrupt, true)
}
