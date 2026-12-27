// Emulation of the video chips MOS6569 and MOS6567R8 (VIC-II)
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

// Ported to Go from mos656x.h, mos656x.cpp, sprites.h and lightpen.h in libsidplayfp 3.2.0.

package c64

// The registers of the video chip that have an effect here.
const (
	vicSpriteY      = 0x01 // The vertical position of the first sprite. The next one is 2 registers later.
	vicControl      = 0x11
	vicRaster       = 0x12
	vicPenX         = 0x13
	vicPenY         = 0x14
	vicSprites      = 0x15
	vicSpriteExpand = 0x17
	vicInterrupts   = 0x19
	vicMask         = 0x1a
	vicRegisters    = 0x40
)

// The causes of an interrupt.
const (
	vicRasterCause = 1 << 0
	vicPenCause    = 1 << 3
)

const (
	firstTextLine = 0x30 // The first and the last line in which the video chip can read the text.
	lastTextLine  = 0xf7
	fetchCycle    = 11 // The video chip stops the processor from this cycle to read a line of the text.
	fetchLength   = 40
	middleCycle   = 15 // From here, nothing occurs before the cycle endCycle.
	endCycle      = 54
	spriteCount   = 8
	pictureOn     = 0x10 // The bit of the control register that starts the picture.
)

// vicCycle is the work of the video chip in one cycle of a line.
type vicCycle struct {
	run     func(*vic)
	delay   int   // The number of cycles to the next cycle with work.
	sprites uint8 // If the chip shows none of these sprites, idle is the number of cycles.
	idle    int
}

// vicModel has the properties of a video chip.
type vicModel struct {
	lines  int
	penX   uint8 // The horizontal position of a light pen that is on when the picture starts.
	cycles []vicCycle
}

// These functions make the cycles that read a sprite. The chip stops the processor some cycles before it reads the first
// sprite, and lets it continue after the last sprite.

// spriteStart makes a cycle in which the chip starts to read a sprite.
//
// Parameters:
//   - n: the number of the sprite.
func spriteStart(n int) vicCycle {
	return vicCycle{run: func(v *vic) {
		if v.active&(1<<n) != 0 {
			v.setBus(false)
		}
	}, delay: 1}
}

// spriteEnd makes a cycle in which the chip ends to read a sprite.
//
// Parameters:
//   - n: the number of the sprite.
func spriteEnd(n int) vicCycle {
	next := uint8(6 << n) // The two sprites after this sprite.
	return vicCycle{run: func(v *vic) {
		if v.active&next == 0 {
			v.setBus(true)
		}
	}, delay: 1}
}

// firstSprite looks for sprites that start in this line and starts to read the first sprite.
func firstSprite(v *vic) {
	v.startSprites()
	v.setBus(v.active&1 == 0)
}

// wait makes a cycle without work.
//
// Parameters:
//   - delay: the number of cycles to the next cycle with work.
func wait(delay int) vicCycle { return vicCycle{func(*vic) {}, delay, 0, 0} }

// join returns a cycle that does the work of two cycles. The delay is from the second one.
//
// Parameters:
//   - first, second: the cycles.
func join(first, second vicCycle) vicCycle {
	run := second.run
	second.run = func(v *vic) {
		first.run(v)
		run(v)
	}
	return second
}

// idleIf adds a longer delay if the chip shows none of some sprites.
//
// Parameters:
//   - cycle: the cycle.
//   - sprites: the sprites.
//   - idle: the delay.
func idleIf(cycle vicCycle, sprites uint8, idle int) vicCycle {
	cycle.sprites, cycle.idle = sprites, idle
	return cycle
}

// The cycles in which all models do the same work.
var (
	lineStart    = vicCycle{run: (*vic).startLine, delay: 1}
	pictureStart = vicCycle{run: (*vic).startPicture, delay: 1}
	textStart    = vicCycle{run: (*vic).startText, delay: 3}
	countSprites = vicCycle{run: (*vic).countSprites, delay: 1}
	endSprites   = vicCycle{run: (*vic).endSprites, delay: endCycle - middleCycle}
	loadSprites  = vicCycle{run: (*vic).loadSprites, delay: 1}
	busOn        = vicCycle{run: func(v *vic) { v.setBus(true) }, delay: 1}
	readFirst    = vicCycle{run: firstSprite, delay: 1}
	expandFirst  = vicCycle{run: func(v *vic) {
		v.startSprites()
		v.expansion ^= v.active & v.registers[vicSpriteExpand]
		v.setBus(v.active&1 == 0)
	}, delay: 1}
)

// makeVICModel makes a model from the cycles at the start and at the end of a line.
//
// Parameters:
//   - lines: the number of lines.
//   - penX: see vicModel.
//   - start: the first cycles.
//   - end: the cycles from endCycle.
func makeVICModel(lines int, penX uint8, start, end []vicCycle) *vicModel {
	cycles := append(start, textStart, wait(2), wait(1), countSprites, endSprites)
	for len(cycles) < endCycle {
		cycles = append(cycles, wait(endCycle-len(cycles)))
	}
	return &vicModel{lines, penX, append(cycles, end...)}
}

// The models for the televisions in Europe and in America.
var (
	vicPAL = makeVICModel(312, 0xd1, []vicCycle{
		join(lineStart, spriteEnd(2)), idleIf(join(pictureStart, spriteStart(5)), 0xf8, 10), spriteEnd(3), spriteStart(6), spriteEnd(4),
		spriteStart(7), idleIf(join(spriteEnd(5), wait(2)), 0xc0, 5), wait(1), join(spriteEnd(6), wait(2)), wait(1), busOn,
	}, []vicCycle{
		readFirst, expandFirst, spriteStart(1), idleIf(loadSprites, 0x1f, 6), spriteStart(2), spriteEnd(0), spriteStart(3), spriteEnd(1),
		spriteStart(4),
	})
	vicNTSC = makeVICModel(263, 0xd5, []vicCycle{
		join(lineStart, spriteStart(5)), idleIf(join(pictureStart, spriteEnd(3)), 0xf0, 10), spriteStart(6), spriteEnd(4), spriteStart(7),
		idleIf(join(spriteEnd(5), wait(2)), 0xc0, 6), wait(1), join(spriteEnd(6), wait(2)), wait(1), join(busOn, wait(2)), wait(1),
	}, []vicCycle{
		busOn, expandFirst, readFirst, spriteStart(1), idleIf(loadSprites, 0x1f, 7), spriteStart(2), spriteEnd(0), spriteStart(3),
		spriteEnd(1), spriteStart(4), spriteEnd(2),
	})
)

// vic is a video chip. It makes no picture here. It has an effect on the music because it stops the processor when it reads the
// memory, and because it makes interrupts.
type vic struct {
	*scheduler
	*vicModel
	setBus       func(isFree bool) // Lets the processor use the bus.
	setInterrupt func(isOn bool)

	next, textEvent, rasterEvent, penEvent event

	registers  [vicRegisters]uint8
	time       int64 // The cycle of the last work.
	cycle      int   // The position in the line.
	line       int
	scroll     int  // The lowest 3 bits of the lines that read the text.
	hasText    bool // The lines of this picture can read the text.
	isTextLine bool // The present line reads the text.
	isLastLine bool
	isRasterOn bool  // The line is the line for the interrupt.
	causes     uint8 // The causes of the interrupts, and a bit for the interrupt.
	mask       uint8 // The causes that make an interrupt.

	active    uint8 // The sprites that the chip shows now, one bit for each.
	expansion uint8 // The sprites whose present line is the second line with the same data.
	counters  [spriteCount]uint8
	starts    [spriteCount]uint8 // The values of the counters at the start of a line.

	isPenOn      bool
	hasPen       bool // The chip has a position of the light pen for this picture.
	penX1, penY1 uint8
}

// newVIC creates a chip.
//
// Parameters:
//   - s: the scheduler.
//   - model: the model.
//   - setBus: lets the processor use the bus.
//   - setInterrupt: sets the pin for the interrupts.
func newVIC(s *scheduler, model *vicModel, setBus, setInterrupt func(bool)) *vic {
	v := &vic{scheduler: s, vicModel: model, setBus: setBus, setInterrupt: setInterrupt}
	v.next.run, v.rasterEvent.run = v.advance, v.compareLine
	v.textEvent.run = func() { v.setBus(!v.isTextLine) }
	v.penEvent.run = func() {
		v.synchronize()
		v.readPen()
	}
	return v
}

// reset starts at the last line of a picture.
func (v *vic) reset() {
	v.line, v.expansion = v.lines-1, 0xff
	v.at(&v.next, 0, phase1)
}

// synchronize does the work until the present cycle.
func (v *vic) synchronize() {
	v.cancel(&v.next)
	v.advance()
}

// advance does the work of the present cycle.
func (v *vic) advance() {
	delay := 1
	phase := v.phase()
	if cycles := v.scheduler.time(phase) - v.time; cycles != 0 {
		v.time += cycles
		v.cycle = (v.cycle + int(cycles)) % len(v.cycles)
		cycle := &v.cycles[v.cycle]
		cycle.run(v)
		delay = cycle.delay
		if cycle.idle != 0 && v.active&cycle.sprites == 0 {
			delay = cycle.idle
		}
	}
	v.at(&v.next, delay-int(phase), phase1)
}

// startLine starts a line.
func (v *vic) startLine() {
	v.isLastLine = v.isLastLine || v.line == v.lines-1
	switch v.line {
	case firstTextLine:
		v.hasText = v.hasText || v.isPictureOn()
	case lastTextLine:
		v.hasText = false
	}
	if !v.isLastLine {
		v.line++
		v.compareLine()
		if v.line == firstTextLine {
			v.hasText = v.hasText || v.isPictureOn()
		}
	}
	v.isTextLine = v.hasText && v.isInText() && v.line&7 == v.scroll
}

// startPicture starts a picture, one cycle after the start of a line.
func (v *vic) startPicture() {
	if !v.isLastLine {
		return
	}
	v.isLastLine, v.line = false, 0
	v.compareLine()
	v.hasPen = false
	if v.isPenOn {
		v.hasPen, v.penX1, v.penY1 = true, v.penX, 0
		v.addCause(vicPenCause)
	}
}

// startText stops the processor if the line reads the text.
func (v *vic) startText() {
	if v.isTextLine {
		v.setBus(false)
	}
}

// isPictureOn reports whether the picture is on.
func (v *vic) isPictureOn() bool { return v.registers[vicControl]&pictureOn != 0 }

// isInText reports whether the line can read the text.
func (v *vic) isInText() bool { return v.line >= firstTextLine && v.line <= lastTextLine }

// compareLine makes an interrupt at the start of a given line.
func (v *vic) compareLine() {
	wasOn := v.isRasterOn
	v.isRasterOn = v.line == int(v.registers[vicRaster])+int(v.registers[vicControl]&0x80)<<1
	if v.isRasterOn && !wasOn {
		v.addCause(vicRasterCause)
	}
}

// addCause adds a cause for an interrupt.
//
// Parameters:
//   - cause: the cause.
func (v *vic) addCause(cause uint8) {
	v.causes |= cause
	v.updateInterrupt()
}

// updateInterrupt sets the pin for the interrupts.
func (v *vic) updateInterrupt() {
	isOn := v.causes&v.mask != 0
	if isOn == (v.causes&interruptRequest != 0) {
		return
	}
	v.setInterrupt(isOn)
	v.causes ^= interruptRequest
}

// startSprites starts the sprites whose vertical position is the present line.
func (v *vic) startSprites() {
	for i := range v.starts {
		mask := uint8(1) << i
		if v.registers[vicSprites]&^v.active&mask != 0 && uint8(v.line) == v.registers[vicSpriteY+2*i] {
			v.active |= mask
			v.starts[i] = 0
			v.expansion |= mask
		}
	}
}

// countSprites advances the counters of the sprites. Each line of a sprite has 3 bytes.
func (v *vic) countSprites() {
	for i := range v.counters {
		if v.active>>i&1 != 0 {
			v.counters[i] = (v.counters[i] + 3) & 0x3f
		}
	}
}

// endSprites removes the sprites whose last line is complete.
func (v *vic) endSprites() {
	for i, counter := range v.counters {
		if v.expansion>>i&1 == 0 {
			continue
		}
		v.starts[i] = counter
		if counter == 0x3f {
			v.active &^= 1 << i
		}
	}
}

// loadSprites sets the counters to their values at the start of the line.
func (v *vic) loadSprites() { v.counters = v.starts }

// setExpansion changes the sprites that have two lines for each line of data. A change in the cycle 14 mixes the bits of the
// counters.
//
// Parameters:
//   - value: the sprites.
func (v *vic) setExpansion(value uint8) {
	for i := range v.counters {
		if (value|v.expansion)>>i&1 != 0 {
			continue
		}
		if v.cycle == 14 {
			counter, start := v.counters[i], v.starts[i]
			v.counters[i] = 0x2a&(start&counter) | 0x15&(start|counter)
		}
		v.expansion |= 1 << i
	}
}

// setPen changes the signal of the light pen.
//
// Parameters:
//   - isOn: the signal.
func (v *vic) setPen(isOn bool) {
	v.isPenOn = isOn
	if isOn {
		v.after(&v.penEvent, 1)
	}
}

// readPen keeps the position of the light pen, one time for each picture.
func (v *vic) readPen() {
	if v.hasPen {
		return
	}
	v.hasPen = true
	if v.line == v.lines-1 && v.cycle > 0 {
		return
	}
	const first = 13 // The cycle with the position 0.
	x := v.cycle - first
	if x < 0 {
		x += len(v.cycles)
	}
	if v.vicModel == vicNTSC && x > 61-first {
		x--
	}
	v.penX1, v.penY1 = uint8(x<<2)+2, uint8(v.line)
	v.addCause(vicPenCause)
}

// peek returns the value of a register.
//
// Parameters:
//   - address: the address, of which only the lowest 6 bits have an effect.
func (v *vic) peek(address uint16) uint8 {
	register := address % vicRegisters
	v.synchronize()
	switch {
	case register == vicControl:
		return v.registers[register]&0x7f | uint8(v.line>>1&0x80)
	case register == vicRaster:
		return uint8(v.line)
	case register == vicPenX:
		return v.penX1
	case register == vicPenY:
		return v.penY1
	case register == vicInterrupts:
		return v.causes | 0x70
	case register == vicMask:
		return v.mask | 0xf0
	case register < 0x20:
		return v.registers[register]
	case register < 0x2f:
		return v.registers[register] | 0xf0 // The registers for the colours have 4 bits.
	}
	return 0xff
}

// poke sets a register.
//
// Parameters:
//   - address: the address, of which only the lowest 6 bits have an effect.
//   - value: the new value.
func (v *vic) poke(address uint16, value uint8) {
	register := address % vicRegisters
	v.registers[register] = value
	v.synchronize()
	switch register {
	case vicControl:
		v.setScroll(int(value & 7))
		v.at(&v.rasterEvent, 0, phase1)
	case vicRaster:
		v.at(&v.rasterEvent, 0, phase1)
	case vicSpriteExpand:
		v.setExpansion(value)
	case vicInterrupts:
		v.causes &= ^value&0x0f | interruptRequest
		v.updateInterrupt()
	case vicMask:
		v.mask = value & 0x0f
		v.updateInterrupt()
	}
}

// setScroll changes the lines that read the text. A program can thus stop the processor in more lines or in fewer lines.
//
// Parameters:
//   - scroll: the lowest 3 bits of the lines.
func (v *vic) setScroll(scroll int) {
	oldScroll, hadText := v.scroll, v.hasText
	v.scroll = scroll
	if v.line == firstTextLine && v.cycle == 0 {
		v.hasText = v.isPictureOn()
	}
	if v.line == firstTextLine+1 && v.isPictureOn() {
		v.hasText = true
	}
	if !v.isInText() {
		return
	}
	wasTextLine := hadText && oldScroll == v.line&7
	isTextLine := v.hasText && v.scroll == v.line&7
	if isTextLine == wasTextLine {
		return
	}
	last := fetchCycle - 1
	if isTextLine {
		last = fetchCycle + fetchLength + 6
	}
	if v.cycle <= last && v.isTextLine != isTextLine {
		v.isTextLine = isTextLine
		v.at(&v.textEvent, 0, phase1)
	}
}
