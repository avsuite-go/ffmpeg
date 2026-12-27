// Discworld II BMV decoder
// Copyright (c) 2011 Konstantin Shishkov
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

// Ported to Go from libavcodec/bmvvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the sizes in a picture of the game "Discworld II".
const (
	bmvWidth  = 640
	bmvHeight = 429
)

// bmv decodes the videos of the game "Discworld II". A packet changes the screen from the first pixel to the last one, or from the
// last one to the first one.
type bmv struct {
	screen
	// memory has one more row before the screen, because a command can copy pixels from there. It also has one more byte after the
	// screen. The first command in a packet can repeat this byte, which is a part of the palette in the C version.
	memory []byte
}

func init() {
	register("bmv_video", "bmv_video", "Discworld II BMV video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if stream.Width != bmvWidth || stream.Height != bmvHeight {
			return nil, picture.Invalid("size of the picture")
		}
		d := &bmv{screen: newScreen(stream), memory: make([]byte, bmvWidth*(bmvHeight+1)+1)}
		d.pixels = d.memory[bmvWidth:][:bmvWidth*bmvHeight]
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *bmv) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		isScrolled = 0x04
		isComplete = 0x03
		hasPalette = 0x08
		hasCommand = 0x10
		hasSound   = 0x20
		isPrinted  = 0x80
		blockSize  = 65 // The size of a block of sound.
	)
	r := bitio.NewBytes(packet.Data)
	flags := r.Byte()
	skip := func(size int) error {
		if size > r.Left() {
			return picture.Invalid("size of the packet")
		}
		r.Skip(size)
		return nil
	}
	if flags&hasSound != 0 {
		if len(packet.Data) < 2 {
			return nil, picture.Invalid("size of the packet")
		}
		if err := skip(int(r.Byte()) * blockSize); err != nil {
			return nil, err
		}
	}
	if flags&hasCommand != 0 {
		size := 10
		if flags&isPrinted != 0 {
			size = 8
		}
		if err := skip(size); err != nil {
			return nil, err
		}
	}
	if flags&hasPalette != 0 {
		if r.Left() < 3*len(d.palette) {
			return nil, picture.Invalid("size of the palette")
		}
		for i := range d.palette {
			d.palette[i] = r.Big24() | picture.Opaque
		}
	}
	offset := 0
	if flags&isScrolled != 0 {
		if r.Left() < 2 {
			return nil, picture.Invalid("size of the packet")
		}
		offset = int(int16(r.Little16()))
	} else if flags&isComplete == isComplete {
		offset = -bmvWidth
	}
	d.memory[len(d.memory)-1] = byte(d.palette[0])
	if !d.readPixels(r.Rest(), offset) {
		return nil, picture.Invalid("data of the picture")
	}
	return d.show()
}

// readPixels reads the commands that change the screen. It returns false if the data is not correct.
//
// Parameters:
//   - src: the commands.
//   - offset: the distance to the pixels that a command copies.
func (d *bmv) readPixels(src []byte, offset int) bool {
	const (
		copyScreen = 1
		copyData   = 2
		repeatLast = 3

		size = bmvWidth * bmvHeight
	)
	// The variable at is the position on the screen, and the memory has one row before it.
	step, from, at, end := 1, 0, 0, size
	isForward := offset <= -bmvWidth || offset >= 0
	if !isForward {
		step, from, at, end = -1, len(src)-1, size-1, -1
	}
	screen := d.memory
	const start = bmvWidth
	// A number has a variable count of groups with 4 bits. The last group of the number has one of its two high bits. The function reads
	// complete bytes, thus one group can be for the next number.
	var kept uint32
	isKept, mode := false, 0
	for {
		var value uint32
		shift, isBetween := 0, false
		isNew := mode == 0 || !isKept
		if isNew {
			if from < 0 || from >= len(src) {
				return false
			}
			value = uint32(src[from])
		} else {
			value = kept
		}
		if value&0xC == 0 {
			for isFirst := isNew; ; isFirst = false {
				if shift > 22 {
					return false
				}
				if !isFirst {
					if from < 0 || from >= len(src) {
						return false
					}
					shift += 2
					value |= uint32(src[from]) << shift
					if src[from]&0xC != 0 {
						break
					}
				}
				shift += 2
				mask := uint32(1)<<shift - 1
				value = value>>2&^mask | value&mask
				from += step
				if value&(0xC<<shift) != 0 {
					isBetween = true
					break
				}
			}
		} else if mode != 0 {
			isBetween = isKept
		}
		if isKept = !isBetween; isKept {
			kept = value >> (4 + shift)
			value &= 1<<(shift+4) - 1
			from += step
		}
		count := int(value>>1) - 1
		if mode += 1 + int(value&1); mode >= 4 {
			mode -= 3
		}
		if count <= 0 || (end-at)*step < count {
			return false
		}
		first := at // The first position of the pixels that change.
		if !isForward {
			first -= count
		}
		dst := screen[start+first:][:count]
		switch mode {
		case copyScreen:
			if first+bmvWidth < offset || first+bmvWidth+offset < 0 || size-first < offset+count || size-first < count {
				return false
			}
			if isForward {
				for i := range dst {
					dst[i] = screen[start+first+offset+i]
				}
			} else {
				for i := count - 1; i >= 0; i-- {
					dst[i] = screen[start+first+offset+i]
				}
			}
		case copyData:
			if isForward {
				if len(src)-from < count {
					return false
				}
				copy(dst, src[from:])
			} else {
				if from < count {
					return false
				}
				copy(dst, src[from-count:])
			}
			from += count * step
		case repeatLast:
			fill(dst, screen[start+at-step])
		}
		if at += count * step; at == end {
			return true
		}
	}
}
