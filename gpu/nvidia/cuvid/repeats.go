// Repeated frames of VP9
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

package cuvid

import (
	"github.com/avsuite-go/ffmpeg/avcodec/vpx"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// noSurface is the number of a surface that is not known.
const noSurface = -1

// repeats finds the surfaces for the VP9 packets that only show a reference again. The parser of the driver ignores these
// packets. Thus this type follows the references, in the same way as a decoder.
type repeats struct {
	references [8]int // The surface of each reference.
	last       int    // The surface of the last picture that the card decoded.
	pending    int    // The number of pictures that the parser must still show.
	held       []heldFrame
}

// heldFrame is a repeated frame that comes after pictures that the parser must still show.
type heldFrame struct {
	frame *avutil.Frame
	after int // The number of these pictures.
}

// reset forgets all references.
func (r *repeats) reset() {
	for i := range r.references {
		r.references[i] = noSurface
	}
}

// hold keeps a frame until the parser showed all pictures that come before it. It returns the frame immediately if there are
// no such pictures.
//
// Parameters:
//   - frame: the frame.
func (r *repeats) hold(frame *avutil.Frame) (ready []*avutil.Frame) {
	r.held = append(r.held, heldFrame{frame, r.pending})
	return r.release()
}

// shown counts a picture that the parser showed, and returns the frames that follow it.
func (r *repeats) shown() []*avutil.Frame {
	r.pending = max(r.pending-1, 0)
	for i := range r.held {
		r.held[i].after--
	}
	return r.release()
}

// flush returns all frames, because the parser showed its last picture.
func (r *repeats) flush() []*avutil.Frame {
	r.pending = 0
	for i := range r.held {
		r.held[i].after = 0
	}
	return r.release()
}

// release returns the frames that wait for no picture.
func (r *repeats) release() (ready []*avutil.Frame) {
	for len(r.held) > 0 && r.held[0].after <= 0 {
		ready = append(ready, r.held[0].frame)
		r.held = r.held[1:]
	}
	return ready
}

// parseVP9 gives a VP9 frame to the parser, or shows a reference again. The context of the device must be active.
//
// Parameters:
//   - data, flags, time: refer to parse.
func (e *events) parseVP9(data []byte, flags driver.PacketFlags, time int64) error {
	if flags&driver.EndOfStream != 0 {
		err := e.parse(data, flags, time)
		e.ready = append(e.ready, e.repeats.flush()...)
		return err
	}
	h, err := vpx.ReadFrameHeader(data)
	if err != nil {
		return err
	}
	if h.Repeats {
		return e.showAgain(e.repeats.references[h.Reference], time)
	}
	r := e.repeats
	r.last = noSurface
	if h.Shown {
		r.pending++
	}
	err = e.parse(data, flags, time)
	if r.last == noSurface { // The parser did not accept the frame.
		if h.Shown {
			r.pending = max(r.pending-1, 0)
		}
		return err
	}
	for i := range r.references {
		if h.Refresh>>i&1 != 0 {
			r.references[i] = r.last
		}
	}
	return err
}

// showAgain makes a frame from a reference.
//
// Parameters:
//   - surface: the surface of the reference. If it is not known, there is no frame.
//   - time: the time of the packet for the clock of the parser.
func (e *events) showAgain(surface int, time int64) error {
	if surface == noSurface || e.session == 0 {
		return nil
	}
	if e.timed && e.hidden[time] {
		delete(e.hidden, time)
		return nil
	}
	frame, err := e.copyPicture(&driver.Shown{Index: int32(surface), Progressive: 1}, 0)
	if err != nil {
		return err
	}
	e.setTime(frame, time, false)
	e.ready = append(e.ready, e.repeats.hold(frame)...)
	return nil
}
