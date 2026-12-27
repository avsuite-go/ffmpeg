// Emulation of the interface chip MOS8521 (CIA)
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

// Ported to Go from mos652x.h, mos652x.cpp, interrupt.cpp and SerialPort.cpp in libsidplayfp 3.2.0.

package c64

// The registers of a CIA.
const (
	ciaPortA = iota
	ciaPortB
	ciaDirectionA
	ciaDirectionB
	ciaTimerA // The timers and the clock use more than one register.
	_
	ciaTimerB
	_
	ciaClock
	_
	_
	_
	ciaSerial
	ciaInterrupt
	ciaControlA
	ciaControlB
	ciaRegisters
)

// The causes of an interrupt.
const (
	interruptTimerA = 1 << iota
	interruptTimerB
	interruptAlarm
	interruptSerial
	interruptRequest = 1 << 7
)

// cia is an interface chip. It has two timers, a clock and a serial port, and it makes interrupts.
type cia struct {
	*scheduler
	registers   [ciaRegisters]uint8
	timers      [2]timer
	clock       clock
	serial      serialPort
	interrupts  interrupts
	timerBEvent event              // The timer B counts the ends of the timer A.
	onPortB     func(levels uint8) // Gets the levels of the pins of the port B.
}

// newCIA creates a chip.
//
// Parameters:
//   - s: the scheduler.
//   - rate: the number of cycles of the processor in one cycle of the alternating current, for the clock.
//   - setInterrupt: sets the pin for the interrupts.
func newCIA(s *scheduler, rate int64, setInterrupt func(isOn bool)) *cia {
	c := &cia{scheduler: s, onPortB: func(uint8) {}}
	c.interrupts = interrupts{scheduler: s, setPin: setInterrupt}
	c.interrupts.initialize()
	c.timers[0].initialize(s, func() {
		if c.registers[ciaControlA]&0x40 != 0 {
			c.serial.count()
		}
		c.interrupts.trigger(interruptTimerA)
		if c.registers[ciaControlB]&0x41 == 0x41 && c.timers[1].state&timerStart != 0 {
			c.at(&c.timerBEvent, 0, phase2)
		}
	})
	c.timers[1].initialize(s, func() { c.interrupts.trigger(interruptTimerB) })
	c.timerBEvent.run = c.timers[1].countOne
	c.clock = clock{
		scheduler: s, control: &c.registers, period: rate * clockUnit,
		onAlarm: func() { c.interrupts.trigger(interruptAlarm) },
	}
	c.clock.tick.run = c.clock.advance
	c.serial.initialize(s, func() { c.interrupts.trigger(interruptSerial) })
	return c
}

// reset sets the registers to 0 and starts the events.
func (c *cia) reset() {
	c.registers = [ciaRegisters]uint8{}
	c.serial.reset()
	c.timers[0].reset()
	c.timers[1].reset()
	c.clock.reset()
}

// peek returns the value of a register.
//
// Parameters:
//   - address: the address, of which only the lowest 4 bits have an effect.
func (c *cia) peek(address uint16) uint8 {
	register := int(address % ciaRegisters)
	for i := range c.timers {
		c.timers[i].stop()
		c.timers[i].start()
	}
	switch register {
	case ciaPortA:
		return c.registers[ciaPortA] | ^c.registers[ciaDirectionA]
	case ciaPortB:
		value := c.registers[ciaPortB] | ^c.registers[ciaDirectionB]
		for i := range c.timers {
			// The timers can have an output at the highest two pins.
			if control := c.registers[ciaControlA+i]; control&2 != 0 {
				value &^= 0x40 << i
				if c.timers[i].output(control&4 != 0) {
					value |= 0x40 << i
				}
			}
		}
		return value
	case ciaTimerA, ciaTimerA + 1, ciaTimerB, ciaTimerB + 1:
		return uint8(c.timers[(register-ciaTimerA)/2].value >> (8 * (register & 1)))
	case ciaClock, ciaClock + 1, ciaClock + 2, ciaClock + 3:
		return c.clock.read(register - ciaClock)
	case ciaInterrupt:
		return c.interrupts.read()
	case ciaControlA, ciaControlB:
		return c.registers[register]&0xee | uint8(c.timers[register-ciaControlA].state&timerStart)
	}
	return c.registers[register]
}

// poke sets a register.
//
// Parameters:
//   - address: the address, of which only the lowest 4 bits have an effect.
//   - value: the new value.
func (c *cia) poke(address uint16, value uint8) {
	register := int(address % ciaRegisters)
	c.timers[0].stop()
	c.timers[1].stop()
	old := c.registers[register]
	c.registers[register] = value
	switch register {
	case ciaPortB, ciaDirectionB:
		c.onPortB(c.registers[ciaPortB] | ^c.registers[ciaDirectionB])
	case ciaTimerA, ciaTimerB:
		c.timers[(register-ciaTimerA)/2].setLow(value)
	case ciaTimerA + 1, ciaTimerB + 1:
		c.timers[(register-ciaTimerA)/2].setHigh(value)
	case ciaClock, ciaClock + 1, ciaClock + 2, ciaClock + 3:
		c.clock.write(register-ciaClock, value)
	case ciaSerial:
		c.after(&c.serial.loadEvent, 1)
	case ciaInterrupt:
		c.interrupts.setMask(value)
	case ciaControlA, ciaControlB:
		if register == ciaControlA && (value^old)&0x40 != 0 {
			c.serial.setDirection(value&0x40 == 0)
		} else if register == ciaControlB {
			value |= value & 0x40 >> 1 // Both bits for the source of the timer B stop the count of the cycles.
		}
		t := &c.timers[register-ciaControlA]
		if value&1 != 0 && old&1 == 0 {
			t.isToggled = true
		}
		t.setControl(value)
	}
	c.timers[0].start()
	c.timers[1].start()
}

// interrupts is the part of a CIA that makes the interrupts.
type interrupts struct {
	*scheduler
	setPin func(isOn bool)

	lastRead    int64 // The cycle in which a program read the register for the last time.
	lastWrite   int64
	mask        uint8 // The causes that make an interrupt.
	causes      uint8 // The value of the register.
	nextCauses  uint8 // The value of the register after a program reads it.
	isPinOn     bool
	request     event
	updateEvent event
	pinOnEvent  event
	pinOffEvent event
}

// initialize sets the functions of the events.
func (n *interrupts) initialize() {
	n.request.run = func() {
		if n.causes&interruptRequest != 0 {
			return
		}
		n.causes |= interruptRequest
		n.nextCauses |= interruptRequest
		if n.isAfter(n.lastRead) {
			n.at(&n.pinOnEvent, 1, phase1)
		}
		n.turnOn()
	}
	n.updateEvent.run = func() {
		n.causes = n.nextCauses
		if n.isAfter(n.lastRead) {
			n.at(&n.updateEvent, 1, phase1)
			n.nextCauses = 0
		}
	}
	n.pinOnEvent.run = n.turnOn
	n.pinOffEvent.run = func() {
		if n.isPinOn {
			n.setPin(false)
			n.isPinOn = false
		}
	}
}

// isAfter reports whether the present cycle is the cycle after a given cycle.
//
// Parameters:
//   - cycle: the cycle.
func (n *interrupts) isAfter(cycle int64) bool { return n.time(phase2) == cycle+1 }

// turnOn sets the pin, but not in the cycle after a program read the register.
func (n *interrupts) turnOn() {
	if !n.isAfter(n.lastRead) && !n.isPinOn {
		n.setPin(true)
		n.isPinOn = true
	}
}

// trigger adds a cause.
//
// Parameters:
//   - cause: the cause, or 0 to look at all causes again.
func (n *interrupts) trigger(cause uint8) {
	n.causes |= cause
	n.nextCauses |= cause
	if cause == 0 {
		cause = n.causes
		if cause&n.mask == 0 && n.isAfter(n.lastWrite) {
			n.cancel(&n.request)
		}
	}
	if cause&n.mask != 0 && !n.request.isPending {
		n.at(&n.request, 0, phase1)
	}
}

// setMask changes the causes that make an interrupt.
//
// Parameters:
//   - value: the causes to add if the highest bit is 1, or to remove.
func (n *interrupts) setMask(value uint8) {
	if value&interruptRequest != 0 {
		n.mask |= value &^ interruptRequest
	} else {
		n.mask &^= value
	}
	if !n.isAfter(n.lastRead) {
		n.trigger(0)
	}
	n.lastWrite = n.time(phase2)
}

// read returns the causes and removes them.
func (n *interrupts) read() uint8 {
	n.lastRead = n.time(phase2)
	n.at(&n.pinOffEvent, 0, phase1)
	if !n.updateEvent.isPending {
		n.at(&n.updateEvent, 1, phase1)
		n.nextCauses = 0
	}
	return n.causes
}

// serialPort is the serial port of a CIA. No other device has a connection to it, thus only its interrupts are necessary.
type serialPort struct {
	*scheduler
	finishEvent, flipEvent, delayEvent, loadEvent event

	lastTime          int64 // The time of the last value in the history.
	remaining         int   // The number of changes of the clock signal before the end of the byte.
	level, history    uint8 // The clock signal and its last 8 values.
	isLoaded, hasNext bool
	mustFinish        bool
}

// initialize sets the functions of the events.
//
// Parameters:
//   - s: the scheduler.
//   - onFinish: runs after each byte.
func (p *serialPort) initialize(s *scheduler, onFinish func()) {
	p.scheduler = s
	p.finishEvent.run, p.flipEvent.run, p.delayEvent.run = onFinish, p.flip, func() {}
	p.loadEvent.run = func() {
		p.hasNext = p.hasNext || p.isLoaded
		p.isLoaded = true
	}
}

// reset sets the port to its start state.
func (p *serialPort) reset() {
	p.remaining, p.history, p.level, p.lastTime = 0, 0, 1, p.time(phase1)
	p.isLoaded, p.hasNext, p.mustFinish = false, false, false
}

// updateHistory adds the clock signal of the last cycles to the history.
func (p *serialPort) updateHistory() {
	now := p.time(phase1)
	for range min(now-p.lastTime, 8) {
		p.history = p.history<<1 | p.level
	}
	p.lastTime = now
}

// setDirection changes the direction of the port.
//
// Parameters:
//   - isInput: the port gets data.
func (p *serialPort) setDirection(isInput bool) {
	const bits = 6 // The values of the clock signal that have an effect.
	p.updateHistory()
	if p.remaining > 1 && p.remaining < 15 || p.remaining == 15 && p.history&4 == 0 {
		p.after(&p.finishEvent, 2)
	}
	if isInput {
		p.mustFinish = p.history&bits != bits || p.remaining != 2 && p.flipEvent.time-p.now == 1
	} else if p.mustFinish {
		p.after(&p.finishEvent, 2)
		p.mustFinish = false
	}
	p.level = 1
	p.history |= 1
	p.cancel(&p.flipEvent)
	p.cancel(&p.delayEvent)
	p.remaining, p.isLoaded, p.hasNext = 0, false, false
}

// count counts an end of the timer A, which gives the clock signal.
func (p *serialPort) count() {
	if p.isLoaded && p.remaining == 0 {
		p.remaining = 16
	}
	if p.remaining == 0 {
		return
	}
	if p.delayEvent.isPending || p.flipEvent.isPending {
		p.after(&p.delayEvent, 2)
	} else {
		p.after(&p.flipEvent, 2)
	}
}

// flip changes the clock signal.
func (p *serialPort) flip() {
	if p.remaining == 0 {
		return
	}
	p.updateHistory()
	p.level ^= 1
	if p.remaining--; p.remaining == 1 {
		p.after(&p.finishEvent, 2)
		p.isLoaded, p.hasNext = p.hasNext, false
	}
}
