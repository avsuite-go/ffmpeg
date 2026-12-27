// Sequence of the events in the Commodore 64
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

// Ported to Go from EventScheduler.h and EventScheduler.cpp in libsidplayfp 3.2.0.

package c64

// clockPhase is one half of a clock cycle. The processor uses the bus in the second half, and the video chip in the first half.
type clockPhase int64

const (
	phase1 clockPhase = iota
	phase2
)

// event is a function that runs at a given time. The times are numbers of half cycles.
type event struct {
	run       func()
	time      int64
	next      *event
	isPending bool
}

// scheduler runs events in the sequence of their times. Events with the same time run in the sequence in which they came.
//
// The processor runs one instruction step in each cycle. To make this fast, it does not make an event for each step. It
// continues in a loop with nextStep while no other event comes before the next step.
type scheduler struct {
	first *event
	now   int64
	limit int // The number of steps that the processor can do in the present event.
	count int
}

// at adds an event at a phase of a cycle.
//
// Parameters:
//   - e: the event.
//   - cycles: the number of cycles after the present cycle.
//   - phase: the phase.
func (s *scheduler) at(e *event, cycles int, phase clockPhase) {
	s.insert(e, s.now+(s.now&1^int64(phase))+int64(cycles)<<1)
}

// after adds an event after a number of cycles, at the present phase.
//
// Parameters:
//   - e: the event.
//   - cycles: the number of cycles.
func (s *scheduler) after(e *event, cycles int) { s.insert(e, s.now+int64(cycles)<<1) }

// insert adds an event to the list. An event that is in the list moves to the new time.
//
// Parameters:
//   - e: the event.
//   - time: the time.
func (s *scheduler) insert(e *event, time int64) {
	s.cancel(e)
	link := &s.first
	for *link != nil && (*link).time <= time {
		link = &(*link).next
	}
	e.time, e.next, e.isPending = time, *link, true
	*link = e
}

// cancel removes an event from the list.
//
// Parameters:
//   - e: the event.
func (s *scheduler) cancel(e *event) {
	if !e.isPending {
		return
	}
	link := &s.first
	for *link != e {
		link = &(*link).next
	}
	*link, e.isPending = e.next, false
}

// runNext runs the next event. It returns the number of steps that the processor did, or 1.
//
// Parameters:
//   - limit: the largest number of steps.
func (s *scheduler) runNext(limit int) int {
	e := s.first
	s.first, s.now, s.limit, s.count = e.next, e.time, limit, 1
	e.isPending = false
	e.run()
	return s.count
}

// nextStep advances the time by one cycle if no event comes before the next step of the processor.
func (s *scheduler) nextStep() bool {
	next := s.now + 2
	if s.count >= s.limit || s.first != nil && s.first.time <= next {
		return false
	}
	s.now = next
	s.count++
	return true
}

// skipLoops advances the time by full turns of a loop that does nothing, but not after the next event.
//
// Parameters:
//   - cycles: the number of cycles in the loop.
func (s *scheduler) skipLoops(cycles int) {
	available := s.limit - s.count
	if s.first != nil {
		gap := s.first.time - s.now
		if gap <= 0 {
			return
		}
		available = int(min(int64(available), (gap-1)/2))
	}
	skipped := available / cycles * cycles
	s.now += int64(skipped) * 2
	s.count += skipped
}

// time returns the number of the cycle for a phase.
//
// Parameters:
//   - phase: the phase.
func (s *scheduler) time(phase clockPhase) int64 { return (s.now + int64(phase^1)) >> 1 }

// phase returns the present phase.
func (s *scheduler) phase() clockPhase { return clockPhase(s.now & 1) }
