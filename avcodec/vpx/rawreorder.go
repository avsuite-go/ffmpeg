// Bitstream filter vp9_raw_reorder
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

// Ported to Go from libavcodec/bsf/vp9_raw_reorder.c in FFmpeg 9.1.

package vpx

import (
	"errors"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterBitstreamFilter(&avcodec.BitstreamFilterDescriptor{
		Name: "vp9_raw_reorder", Codecs: []avcodec.ID{avcodec.VP9},
		New: func(*avcodec.BitstreamFormat, *avutil.Options) (avcodec.BitstreamFilter, error) {
			return &reorderer{}, nil
		},
	})
}

// waitingFrame is a frame that the filter must send or show later.
type waitingFrame struct {
	packet       *avcodec.Packet
	pts          int64
	sequence     int // The position in the order of decoding.
	needsOutput  bool
	needsDisplay bool

	header FrameHeader
	slots  uint8 // The references that contain the frame now.
}

// FrameHeader contains the first properties of a VP9 frame.
type FrameHeader struct {
	Profile uint32
	Shown   bool  // The decoder shows the frame.
	Refresh uint8 // The references that the frame replaces. Each bit is for one reference.

	// Repeats tells that the packet has no picture. The decoder shows the reference with the number Reference again.
	Repeats   bool
	Reference int
}

// ReadFrameHeader reads the start of the uncompressed header.
//
// Parameters:
//   - data: the frame. It must not be a superframe.
func ReadFrameHeader(data []byte) (h FrameHeader, err error) {
	const marker, syncCode, colorRGB = 2, 0x498342, 7
	r := bitio.NewReader(data)
	if r.Bits(2) != marker {
		return h, fmt.Errorf("the marker of a VP9 frame is not correct: %w", avutil.ErrInvalidData)
	}
	h.Profile = r.Bits(1) | r.Bits(1)<<1
	if h.Profile == 3 && r.Flag() {
		return h, fmt.Errorf("the profile of a VP9 frame is not supported: %w", avutil.ErrInvalidData)
	}
	if r.Flag() {
		h.Shown, h.Repeats, h.Reference = true, true, int(r.Bits(3))
		return h, nil
	}
	isKey := !r.Flag()
	h.Shown = r.Flag()
	isResilient := r.Flag()
	isIntra := isKey || !h.Shown && r.Flag()
	if !isKey && !isResilient {
		r.Skip(2) // The contexts that the decoder resets.
	}
	if isIntra && r.Bits(24) != syncCode {
		return h, fmt.Errorf("the code for synchronization of a VP9 frame is not correct: %w", avutil.ErrInvalidData)
	}
	if isKey {
		h.Refresh = 0xFF
		return h, nil
	}
	if isIntra && h.Profile > 0 {
		if h.Profile >= 2 {
			r.Skip(1) // The number of bits in each sample.
		}
		hasSubsampling := h.Profile&1 != 0
		if r.Bits(3) != colorRGB {
			r.Skip(1)
			if hasSubsampling {
				r.Skip(3)
			}
		} else if hasSubsampling {
			r.Skip(1)
		}
	}
	h.Refresh = uint8(r.Bits(8))
	return h, nil
}

// reorderer changes a stream in which each packet has its presentation time, but not the packets that show a frame again. It
// adds these packets, so that a decoder shows all frames at the correct time.
type reorderer struct {
	sequence int
	slots    [refFrames]*waitingFrame // The frames in the references of the decoder.
}

// Filter implements [avcodec.BitstreamFilter].
func (o *reorderer) Filter(p *avcodec.Packet, emit func(*avcodec.Packet) error) error {
	if p == nil {
		for {
			if sent, err := o.send(nil, emit); !sent || err != nil {
				return err
			}
		}
	}
	if len(p.Data) == 0 {
		return fmt.Errorf("a VP9 packet has no data: %w", avutil.ErrInvalidData)
	}
	if p.Data[len(p.Data)-1]&indexMask == indexMarker {
		return fmt.Errorf("the filter vp9_raw_reorder does not support superframes: %w", errors.ErrUnsupported)
	}
	o.sequence++
	f := &waitingFrame{
		packet: p.Share(), pts: p.PTS, sequence: o.sequence, needsOutput: true, needsDisplay: p.PTS != avutil.NoTimestamp,
	}
	var err error
	if f.header, err = ReadFrameHeader(p.Data); err != nil {
		f.packet.Release()
		return err
	}
	if f.header.Refresh == 0 {
		return o.sendTransient(f, emit)
	}
	for i, old := range o.slots {
		if f.header.Refresh>>i&1 == 0 || old == nil {
			continue
		}
		// This is the last reference that has the old frame. Thus the decoder must show the old frame first.
		for old.needsDisplay && old.slots == 1<<i {
			if _, err := o.send(old, emit); err != nil {
				return err
			}
		}
		o.clear(i)
	}
	f.slots = f.header.Refresh
	for i := range o.slots {
		if f.header.Refresh>>i&1 != 0 {
			o.slots[i] = f
		}
	}
	return nil
}

// sendTransient sends a frame that no reference will contain, after the frames that come before it.
//
// Parameters:
//   - f: the frame.
//   - emit: gets the packets.
func (o *reorderer) sendTransient(f *waitingFrame, emit func(*avcodec.Packet) error) error {
	defer f.packet.Release()
	for {
		if _, err := o.send(f, emit); err != nil || !f.needsDisplay {
			return err
		}
	}
}

// send sends the next packet: a frame, or a packet that shows a frame again. The result is false if there is no packet to send.
//
// Parameters:
//   - last: the frame that must be sent and shown soon, or nil.
//   - emit: gets the packet.
func (o *reorderer) send(last *waitingFrame, emit func(*avcodec.Packet) error) (bool, error) {
	output, display := last, last
	for _, f := range o.slots {
		if f == nil {
			continue
		}
		if f.needsOutput && (output == nil || f.sequence < output.sequence) {
			output = f
		}
		if f.needsDisplay && (display == nil || f.pts < display.pts) {
			display = f
		}
	}
	f := display
	if display == nil || output != nil && output.sequence < display.sequence {
		f = output
	}
	switch {
	case f == nil:
		return false, nil
	case f.needsOutput:
		if f.needsDisplay && output == display {
			f.needsDisplay = false
		} else {
			f.packet.PTS = f.packet.DTS // The decoder does not show the frame now.
		}
		f.needsOutput = false
		return true, emit(f.packet)
	}
	f.needsDisplay = false
	if f.slots == 0 {
		return true, fmt.Errorf("the decoder cannot show a VP9 frame, because no reference contains it: %w", avutil.ErrInvalidData)
	}
	return true, emit(&avcodec.Packet{Data: showAgain(f), PTS: f.pts, DTS: f.pts, Position: -1})
}

// showAgain makes a frame that only shows a frame in a reference.
//
// Parameters:
//   - f: the frame in the reference.
func showAgain(f *waitingFrame) []byte {
	header, size := uint16(2<<2|f.header.Profile&1<<1|f.header.Profile>>1&1), 4
	if f.header.Profile == 3 {
		header, size = header<<1, size+1
	}
	header = header<<1 | 1
	slot := 0
	for f.slots>>slot&1 == 0 {
		slot++
	}
	header = header<<3 | uint16(slot)
	header <<= 16 - (size + 4)
	return []byte{byte(header >> 8), byte(header)}
}

// clear removes the frame from a reference.
//
// Parameters:
//   - i: the index of the reference.
func (o *reorderer) clear(i int) {
	f := o.slots[i]
	if f == nil {
		return
	}
	o.slots[i] = nil
	if f.slots &^= 1 << i; f.slots == 0 {
		f.packet.Release()
	}
}

// Flush implements [avcodec.Flusher].
func (o *reorderer) Flush() {
	for i := range o.slots {
		o.clear(i)
	}
	o.sequence = 0
}
