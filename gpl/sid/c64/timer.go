// Timers and clock of the interface chip MOS8521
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

// Ported to Go from timer.h, timer.cpp, tod.h and tod.cpp in libsidplayfp 3.2.0.

package c64

// The bits of the state of a timer. The lowest bits are the control register. The other bits are a pipeline: a bit moves 8
// positions up in each cycle, because an operation has its effect some cycles later.
const (
	timerStart      = 0x01
	timerCountOne   = 0x04 // The timer counts one end of the other timer.
	timerOneShot    = 0x08
	timerLoad       = 0x10
	timerCycles     = 0x20 // The timer counts the cycles.
	timerCount2     = 0x100
	timerCount3     = 0x200
	timerOneShot1   = timerOneShot << 8
	timerOneShot2   = timerOneShot << 16
	timerLoad1      = timerLoad << 8
	timerLoad2      = timerLoad << 16
	timerOutput     = 1 << 31
	timerRegister   = timerStart | timerOneShot | timerLoad | timerCycles
	timerStopped    = -1 // The value of pauseTime when the timer has no event.
	timerRunning    = 0  // The value of pauseTime when the timer has an event in each cycle.
	timerStartValue = 0xffff
)

// timer is a timer with 16 bits. It has an event in each cycle only if its state changes. While it only counts, it has one event
// before the end.
type timer struct {
	*scheduler
	onEnd     func()
	step      event // The next cycle.
	skip      event // The end of a pause in which the timer only counts.
	pauseTime int64 // The time at which the pause started, or a special value.
	state     uint32
	value     uint16
	start16   uint16 // The start value.
	control   uint8
	isToggled bool // The output changes at each end of the timer.
}

// initialize sets the functions of the events.
//
// Parameters:
//   - s: the scheduler.
//   - onEnd: runs when the timer is at 0.
func (t *timer) initialize(s *scheduler, onEnd func()) {
	t.scheduler, t.onEnd = s, onEnd
	t.step.run = t.advance
	t.skip.run = func() {
		t.value -= uint16(t.time(phase1) - t.pauseTime)
		t.pauseTime = timerRunning
		t.advance()
	}
}

// reset sets the timer to its start state.
func (t *timer) reset() {
	t.cancel(&t.step)
	t.value, t.start16, t.state, t.control = timerStartValue, timerStartValue, 0, 0
	t.isToggled, t.pauseTime = false, timerRunning
	t.at(&t.step, 1, phase1)
}

// output returns the level at the pin of the timer.
//
// Parameters:
//   - isToggle: the level changes at each end of the timer.
func (t *timer) output(isToggle bool) bool {
	if isToggle {
		return t.isToggled
	}
	return t.state&timerOutput != 0
}

// setControl sets the control register.
//
// Parameters:
//   - value: the value of the register.
func (t *timer) setControl(value uint8) {
	t.state = t.state&^timerRegister | uint32(value)&timerRegister ^ timerCycles
	t.control = value
}

// setLow sets the low byte of the start value.
//
// Parameters:
//   - value: the byte.
func (t *timer) setLow(value uint8) {
	t.start16 = t.start16&0xff00 | uint16(value)
	if t.state&timerLoad2 != 0 {
		t.value = t.start16
	}
}

// setHigh sets the high byte of the start value. The timer gets the new value now if it does not run.
//
// Parameters:
//   - value: the byte.
func (t *timer) setHigh(value uint8) {
	t.start16 = t.start16&0xff | uint16(value)<<8
	if t.state&timerLoad2 != 0 {
		t.value = t.start16
	} else if t.state&timerStart == 0 {
		t.state |= timerLoad1
	}
}

// stop calculates the state for the present cycle and removes the events. Each use of a register needs this.
func (t *timer) stop() {
	if t.pauseTime > 0 {
		elapsed := t.time(phase2) - t.pauseTime
		if t.state == timerStart|timerCount3 {
			// The timer counts one end of the other timer. See countOne.
			if elapsed >= 0 {
				t.value--
				t.state = timerStart
			} else if elapsed < -1 {
				t.state = timerStart | timerCountOne
			}
			t.pauseTime = timerStopped
			return
		}
		t.cancel(&t.skip)
		if elapsed >= 0 {
			t.value -= uint16(elapsed)
			t.count()
		}
	}
	if t.pauseTime == timerRunning {
		t.cancel(&t.step)
	}
	t.pauseTime = timerStopped
}

// start adds the event for the next cycle.
func (t *timer) start() {
	t.pauseTime = timerRunning
	t.at(&t.step, 0, phase1)
}

// countOne counts one end of the other timer.
func (t *timer) countOne() {
	if t.phase() == phase2 {
		if t.state == timerStart|timerCount3 && t.pauseTime > 0 && t.time(phase2) >= t.pauseTime {
			t.value--
			t.state, t.pauseTime = timerStart, timerStopped
		}
		if t.state == timerStart && t.value != 0 && t.pauseTime == timerStopped {
			// The count has no other effect, thus no event is necessary.
			t.state |= timerCount3
			t.pauseTime = t.time(phase1) + 1
			return
		}
	}
	t.stop()
	t.state |= timerCountOne
	t.start()
}

// advance does one cycle and adds the next event.
func (t *timer) advance() {
	t.count()
	const (
		active   = timerOutput | timerLoad | timerLoad1 | timerLoad2
		counting = timerStart | timerCycles | timerCount2 | timerCount3
	)
	switch {
	case t.state&active != 0:
		t.after(&t.step, 1)
	case t.state&timerCount3 != 0 && t.value > 2 && t.state&counting == counting:
		t.pauseTime = t.time(phase1) + 1
		t.after(&t.skip, int(t.value)-1)
	case t.state&timerCount3 != 0, t.state&(timerStart|timerCycles) == timerStart|timerCycles,
		t.state&(timerStart|timerCountOne) == timerStart|timerCountOne:
		t.after(&t.step, 1)
	default:
		t.pauseTime = timerStopped
	}
}

// count calculates the state for the next cycle.
func (t *timer) count() {
	if t.state&timerCount3 != 0 {
		t.value--
	}
	next := t.state & (timerStart | timerOneShot | timerCycles)
	if t.state&(timerStart|timerCycles) == timerStart|timerCycles {
		next |= timerCount2
	}
	if t.state&timerCount2 != 0 || t.state&(timerStart|timerCountOne) == timerStart|timerCountOne {
		next |= timerCount3
	}
	t.state = next | t.state&(timerLoad|timerOneShot|timerLoad1|timerOneShot1)<<8
	if t.value == 0 && t.state&timerCount3 != 0 {
		t.state |= timerLoad2 | timerOutput
		if t.state&(timerOneShot1|timerOneShot2) != 0 {
			t.state &^= timerStart | timerCount2
		}
		t.isToggled = t.control&6 == 6 && !t.isToggled
		t.onEnd()
	}
	if t.state&timerLoad2 != 0 {
		t.value = t.start16
		t.state &^= timerCount3
	}
}

// The parts of the time.
const (
	clockTenths = iota
	clockSeconds
	clockMinutes
	clockHours
	clockParts
)

const (
	clockUnit = 1 << 7 // The unit for a part of a cycle.
	clockPM   = 0x80   // The bit of the hours for the second half of the day.
)

// clock gives the time of day. The alternating current of the power supply drives it.
type clock struct {
	*scheduler
	control *[ciaRegisters]uint8
	onAlarm func()
	tick    event
	period  int64 // The number of cycles between two ticks, in units of clockUnit.
	cycles  int64 // The part of a cycle that is left.
	ticks   uint  // The counter for the ticks of one tenth of a second.

	isLatched, isStopped bool
	value, latch, alarm  [clockParts]uint8 // The numbers are decimal, with 4 bits for a digit.
}

// reset sets the time to 1:00.
func (c *clock) reset() {
	c.cycles, c.ticks = 0, 0
	c.value = [clockParts]uint8{clockHours: 1}
	c.latch, c.alarm = c.value, [clockParts]uint8{}
	c.isLatched, c.isStopped = false, true
	c.at(&c.tick, 0, phase1)
}

// read returns a part of the time. The time that a program reads does not change after it reads the hours and until it reads
// the tenths.
//
// Parameters:
//   - part: the part.
func (c *clock) read(part int) uint8 {
	if !c.isLatched {
		c.latch = c.value
	}
	switch part {
	case clockTenths:
		c.isLatched = false
	case clockHours:
		c.isLatched = true
	}
	return c.latch[part]
}

// write sets a part of the time or of the alarm.
//
// Parameters:
//   - part: the part.
//   - value: the new value.
func (c *clock) write(part int, value uint8) {
	isAlarm := c.control[ciaControlB]&0x80 != 0
	value &= [clockParts]uint8{0x0f, 0x7f, 0x7f, 0x9f}[part]
	if part == clockHours && value&0x1f == 0x12 && !isAlarm {
		value ^= clockPM // The chip changes this bit for the hour 12.
	}
	target := &c.value
	switch {
	case isAlarm:
		target = &c.alarm
	case part == clockTenths && c.isStopped:
		c.ticks, c.isStopped = 0, false
	case part == clockHours:
		c.isStopped = true
	}
	if target[part] != value {
		target[part] = value
		c.compare()
	}
}

// compare makes an interrupt if the time is equal to the alarm.
func (c *clock) compare() {
	if c.value == c.alarm {
		c.onAlarm()
	}
}

// advance counts a tick of the alternating current.
func (c *clock) advance() {
	c.cycles += c.period
	c.after(&c.tick, int(c.cycles/clockUnit))
	c.cycles %= clockUnit
	if c.isStopped {
		return
	}
	// The counter is a ring with 3 bits. It has 5 ticks for 50 Hz and 6 ticks for 60 Hz.
	if c.ticks != uint(1|c.control[ciaControlA]&0x80>>6) {
		c.ticks = c.ticks>>1 | ^c.ticks<<2&4
		return
	}
	c.ticks = 0
	c.addTenth()
}

// addTenth adds a tenth of a second to the time.
func (c *clock) addTenth() {
	defer c.compare()
	// digit adds 1 to a digit. It returns true if the next digit gets a carry.
	digit := func(part, shift int, mask, end uint8) bool {
		value := (c.value[part]>>shift + 1) & mask
		hasCarry := value == end
		if hasCarry {
			value = 0
		}
		c.value[part] = c.value[part]&^(mask<<shift) | value<<shift
		return hasCarry
	}
	if !digit(clockTenths, 0, 15, 10) || !digit(clockSeconds, 0, 15, 10) || !digit(clockSeconds, 4, 7, 6) ||
		!digit(clockMinutes, 0, 15, 10) || !digit(clockMinutes, 4, 7, 6) {
		return
	}
	hours := &c.value[clockHours]
	switch *hours &^ clockPM {
	case 0x12:
		*hours = *hours&clockPM | 0x01
	case 0x09:
		*hours = *hours&clockPM | 0x10
	default:
		*hours = *hours&0x90 | (*hours+1)&15
		if *hours&^clockPM == 0x12 {
			*hours ^= clockPM
		}
	}
}
