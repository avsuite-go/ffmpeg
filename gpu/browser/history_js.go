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

package browser

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
)

const (
	// replayLimit is the largest number of bytes in the packets that a history keeps.
	replayLimit = 64 << 20
	// delayLimit is the largest number of packets between a packet and its frame.
	delayLimit = 64
)

// entry contains the properties of a packet that its frame needs.
type entry struct {
	timestamp     int64 // The time for the browser in microseconds. Each entry has a different one.
	pts, duration int64
	key, discard  bool
	source        *avutil.FrameSource
	done          bool            // The program has the frame.
	packet        *avcodec.Packet // The full packet. It is nil if the history has no memory for it.
}

// history connects the frames of a browser with their packets. A frame of a browser has only a time. The history also keeps the packets
// from the last key frames, so that a different decoder can continue if the browser stops.
type history struct {
	entries []*entry
	bytes   int  // The size of the packets.
	full    bool // The history keeps no packets until the next key frame.
	next    int64
}

// add records a packet.
//
// Parameters:
//   - p: the packet.
//   - base: the time base of the packet.
func (h *history) add(p *avcodec.Packet, base avutil.Rational) *entry {
	e := &entry{timestamp: h.next, pts: p.PTS, duration: p.Duration, key: p.Key, discard: p.Discard, source: p.Source()}
	if p.PTS != avutil.NoTimestamp {
		e.timestamp = p.PTS
		if base.Num > 0 && base.Den > 0 {
			e.timestamp = avutil.RescaleTime(p.PTS, base, avutil.Microseconds)
		}
	}
	for h.find(e.timestamp) != nil {
		e.timestamp++
	}
	h.next = e.timestamp + 1
	if e.key {
		h.forget()
		h.full = false
	}
	if !h.full && h.bytes+len(p.Data) > replayLimit {
		h.full = true
		for _, old := range h.entries {
			h.release(old)
		}
	}
	if h.full {
		h.trim(len(h.entries))
	} else {
		e.packet = p.Share()
		h.bytes += len(p.Data)
	}
	h.entries = append(h.entries, e)
	return e
}

// forget removes the entries before the last key frame.
func (h *history) forget() {
	last := 0
	for i, e := range h.entries {
		if e.key {
			last = i
		}
	}
	h.trim(last)
}

// trim removes the oldest entries. It keeps the entries whose frames can still arrive.
//
// Parameters:
//   - most: the largest number of entries to remove.
func (h *history) trim(most int) {
	count := 0
	for count < most && (h.entries[count].done || len(h.entries)-count > delayLimit) {
		h.release(h.entries[count])
		count++
	}
	h.entries = slices.Delete(h.entries, 0, count)
}

// release releases the packet of an entry.
//
// Parameters:
//   - e: the entry.
func (h *history) release(e *entry) {
	if e.packet != nil {
		h.bytes -= len(e.packet.Data)
		e.packet.Release()
		e.packet = nil
	}
}

// find returns the entry with a time, or nil.
//
// Parameters:
//   - timestamp: the time for the browser.
func (h *history) find(timestamp int64) *entry {
	// The search starts at the newest entry, because the frame of an old one is usually complete.
	for _, e := range slices.Backward(h.entries) {
		if e.timestamp == timestamp {
			return e
		}
	}
	return nil
}

// clear removes all entries.
func (h *history) clear() {
	for _, e := range h.entries {
		h.release(e)
	}
	h.entries = nil
}
