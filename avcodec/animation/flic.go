// Autodesk Animator FLI, FLC and FLX decoder
// Copyright (C) 2003, 2004 The FFmpeg project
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

// Ported to Go from libavcodec/flicvideo.c in FFmpeg 9.1.

// Package animation decodes the files of animation and paint programs for old computers. It also encodes the
// video of the Playdate console.
package animation

import (
	"bytes"
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the types of the chunks in a FLIC frame. The formats of Dave's Targa Animator (DTA) count pixels in place of bytes.
const (
	flicColors256 = 4
	flicDelta     = 7
	flicColors64  = 11
	flicLines     = 12
	flicBlack     = 13
	flicRuns      = 15
	flicCopy      = 16
	flicDTARuns   = 25
	flicDTACopy   = 26
	flicDTADelta  = 27
)

// These are the types of FLIC files.
const (
	flicFLI = 0xAF11
	flicFLX = 0xAF12
	// flicMagicCarpet is for the game Magic Carpet, which has colors with 6 bits in all chunks. The demuxer gives short extradata.
	flicMagicCarpet = 0xAF13
)

// flic decodes the animations of Autodesk Animator. A frame has chunks with changes to the last picture.
type flic struct {
	picture.Kept
	kind    int // One of the file types.
	pixel   int // The number of bytes in a pixel. It is 1 for pictures with 1 bit in a pixel.
	row     int // The number of bytes in a row.
	palette [256]uint32
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "flic", LongName: "Autodesk Animator Flic video"}, openFLIC)
}

// openFLIC makes a FLIC decoder.
//
// Parameters:
//   - stream: the format of the stream. The extradata are the header of the file.
func openFLIC(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
	d := &flic{Kept: picture.NewKept(stream), kind: flicFLI, pixel: 1, row: stream.Width}
	depth := 8
	switch data := stream.Extradata; len(data) {
	case 0, 256, 904:
	case 12:
		d.kind = flicMagicCarpet
	case 1024:
		d.kind = 0
		copy(d.palette[:], avutil.View[uint32](bytes.Clone(data)))
	case 128:
		d.kind, depth = int(binary.LittleEndian.Uint16(data[4:])), int(binary.LittleEndian.Uint16(data[12:]))
	default:
		return nil, picture.Invalid("size of the FLIC header")
	}
	switch depth {
	case 0, 8:
		d.Stream.PixelFormat = avutil.PixelFormatPAL8
	case 1:
		d.Stream.PixelFormat, d.row = avutil.PixelFormatMONOBLACK, (stream.Width+7)/8
	case 15, 16:
		d.pixel, d.Stream.PixelFormat = 2, avutil.PixelFormatRGB565LE
		if depth == 15 || d.kind == flicFLX {
			d.Stream.PixelFormat = avutil.PixelFormatRGB555LE // FLX files give a depth of 16, but one bit has no function.
		}
	case 24:
		d.pixel, d.Stream.PixelFormat = 3, avutil.PixelFormatBGR24
	default:
		return nil, picture.Unsupported("number of bits in a pixel")
	}
	d.row *= d.pixel
	return d, nil
}

// flicChunk is a chunk and the picture that it changes.
type flicChunk struct {
	*bitio.Bytes
	*avutil.Frame
	pixels []byte // The memory of the picture with the padding.
	stride int
	end    int // The end of the chunk in the packet.
	at     int // The position in the memory.
	// If isDeep is true, a run that does not fit into the chunk stops the row. If not, the decoder first examines the picture.
	isDeep bool
}

// has tells if the chunk has more data.
//
// Parameters:
//   - size: the number of bytes.
func (c *flicChunk) has(size int) bool { return c.Position()+size <= c.end }

// isInside tells if bytes at the current position are in the memory of the picture.
//
// Parameters:
//   - size: the number of bytes.
func (c *flicChunk) isInside(size int) bool { return c.at+size <= len(c.pixels) }

// These are the results of reading a run.
const (
	runComplete  = iota
	runCut       // The chunk is too short.
	runIncorrect // The run is not in the picture.
)

// repeat writes the same pixel again and again.
//
// Parameters:
//   - count: the number of pixels.
//   - size: the number of bytes in a pixel.
func (c *flicChunk) repeat(count, size int) int {
	var pixel [3]byte
	c.Read(pixel[:size])
	if !c.isInside(count * size) {
		return runIncorrect
	}
	picture.Repeat(c.pixels[c.at:][:count*size], pixel[:size])
	c.at += count * size
	return runComplete
}

// copy writes the pixels in the chunk.
//
// Parameters:
//   - size: the number of bytes in the picture.
//   - need: the number of bytes that the chunk must have.
func (c *flicChunk) copy(size, need int) int {
	switch {
	case c.isDeep && !c.has(need):
		return runCut
	case !c.isInside(size):
		return runIncorrect
	case !c.has(need):
		return runCut
	}
	dst := c.pixels[c.at:][:size]
	if n := c.Read(dst); n < size {
		clear(dst[n-n%3:]) // Only a picture with 3 bytes in a pixel can have a short packet.
	}
	c.at += size
	return runComplete
}

// ReadPicture implements [picture.Reader].
func (d *flic) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	const header = 16
	r := bitio.NewBytes(packet.Data)
	size := min(int(r.Little32()), len(packet.Data)) - header
	if size < 0 {
		return nil, picture.Invalid("size of the FLIC frame")
	}
	r.Skip(2) // The type of the frame.
	chunks := int(r.Little16())
	r.Seek(header)
	c := flicChunk{Bytes: &r, Frame: f, stride: f.Linesize[0], pixels: f.Data[0][:f.Height*f.Linesize[0]], isDeep: d.pixel > 1}
	smallest := 6 // The size of the smallest chunk.
	if c.isDeep {
		smallest = 1
	}
	for ; size >= smallest && chunks > 0 && r.Left() >= 4; chunks-- {
		start := r.Position()
		length := min(int(r.Little32()), size)
		c.end, c.at = start+length, 0
		if !d.readChunk(&c, int(r.Little16()), length-6) {
			return nil, picture.Invalid("FLIC chunk")
		}
		if r.Position() > c.end {
			break
		}
		r.Seek(c.end)
		size -= length
	}
	if f.PixelFormat == avutil.PixelFormatPAL8 {
		copy(picture.Palette(f), d.palette[:])
	}
	return d.Show()
}

// readChunk changes the picture. It returns false if the chunk is not correct.
//
// Parameters:
//   - c: the chunk after its header.
//   - kind: the type of the chunk.
//   - size: the number of bytes after the header.
func (d *flic) readChunk(c *flicChunk, kind, size int) bool {
	isMono, hasPalette := c.PixelFormat == avutil.PixelFormatMONOBLACK, c.PixelFormat == avutil.PixelFormatPAL8
	switch {
	case (kind == flicColors256 || kind == flicColors64) && hasPalette:
		d.readPalette(c, kind == flicColors64 || d.kind == flicMagicCarpet)
	case kind == flicDelta && !isMono, kind == flicDTADelta && c.isDeep:
		return d.readDelta(c)
	case kind == flicLines && !c.isDeep:
		return c.readLines()
	case kind == flicBlack && !isMono:
		for y := range c.Height {
			clear(c.pixels[y*c.stride:][:d.row])
		}
	case kind == flicRuns:
		return c.readRuns(d.row, 1)
	case kind == flicDTARuns && c.isDeep:
		return c.readRuns(c.Width, d.pixel)
	case kind == flicCopy && !isMono, kind == flicDTACopy && c.isDeep:
		return d.copyPicture(c, size)
	}
	return true
}

// readPalette changes colors.
//
// Parameters:
//   - c: the chunk.
//   - isShort: the colors have 6 bits.
func (d *flic) readPalette(c *flicChunk, isShort bool) {
	at := 0
	for range c.Little16() {
		at += int(c.Byte()) // The number of colors that do not change.
		count := int(c.Byte())
		if count == 0 {
			count = 256
		}
		if !c.has(3 * count) {
			return
		}
		for range count {
			if at >= 256 {
				at = 0
			}
			color := c.Big24()
			if isShort {
				color = color << 2 & 0xFCFCFC
				color |= color >> 6 & 0x030303
			}
			d.palette[at] = color | picture.Opaque
			at++
		}
	}
}

// readRuns reads runs for all rows.
//
// Parameters:
//   - columns: the number of pixels in a row.
//   - pixel: the number of bytes in a pixel.
func (c *flicChunk) readRuns(columns, pixel int) bool {
	for y := range c.Height {
		c.at = y * c.stride
		c.Skip(1) // The number of runs. It is too small for large pictures.
		for left := columns; left > 0; {
			if !c.has(1) {
				break
			}
			count, result := int(int8(c.Byte())), runComplete
			switch {
			case count > 0:
				result = c.repeat(count, pixel)
			case count < 0 || c.isDeep:
				count = -count
				result = c.copy(count*pixel, count*pixel)
			default:
				return false
			}
			if result == runIncorrect {
				return false
			} else if result == runCut {
				break
			}
			left -= count
		}
	}
	return true
}

// readLines reads the changes to adjacent rows of a picture with one byte in a pixel.
func (c *flicChunk) readLines() bool {
	first := int(c.Little16())
	if first >= c.Height {
		return false
	}
	count := int(c.Little16())
	for y := first; y < first+count; y++ {
		if c.at = y * c.stride; !c.isInside(0) {
			return false
		}
		if !c.has(1) {
			break
		}
		for range c.Byte() {
			if !c.has(1) {
				break
			}
			c.at += int(c.Byte())
			result := runComplete
			if count := int(int8(c.Byte())); count > 0 {
				result = c.copy(count, count)
			} else if count < 0 {
				result = c.repeat(-count, 1)
			}
			if result == runIncorrect {
				return false
			} else if result == runCut {
				break
			}
		}
	}
	return true
}

// readDelta reads the changes to rows of the picture.
//
// Parameters:
//   - c: the chunk.
func (d *flic) readDelta(c *flicChunk) bool {
	// The unit of a run is a pixel, or two pixels if a pixel has one byte.
	unit := max(d.pixel, 2)
	for y, rows := 0, int(c.Little16()); rows > 0 && c.has(2); {
		if c.at = y * c.stride; !c.isInside(0) {
			return false
		}
		code := int(int16(c.Little16()))
		if code < 0 && (c.isDeep || code&0x4000 != 0) {
			if -code > c.Height {
				return false
			}
			y -= code // Rows without a change.
			continue
		}
		if !c.isDeep && code < 0 {
			// This is the last pixel of a picture with an odd number of columns.
			if c.at += c.stride - 1; !c.isInside(0) {
				return false
			}
			if c.isInside(1) {
				c.pixels[c.at] = byte(code)
			}
			continue
		} else if !c.isDeep && code&0x4000 != 0 {
			continue // There is no such command.
		}
		rows--
		y++
		for range code {
			if !c.has(2) {
				break
			}
			c.at += int(c.Byte()) * d.pixel
			result := runComplete
			if count := int(int8(c.Byte())); count < 0 {
				result = c.repeat(-count, unit)
			} else {
				result = c.copy(count*unit, 2*count)
			}
			if result == runIncorrect {
				return false
			} else if result == runCut {
				break
			}
		}
	}
	return true
}

// copyPicture reads a picture without compression.
//
// Parameters:
//   - c: the chunk.
//   - size: the number of bytes in the chunk.
func (d *flic) copyPicture(c *flicChunk, size int) bool {
	columns := (c.Width + 1) &^ 1 * d.pixel
	if d.pixel == 1 {
		columns = (c.Width + 3) &^ 3
	}
	if want := columns * c.Height; size < 0 || size > want || size != want && d.pixel == 1 {
		return true // FFmpeg ignores such a chunk.
	}
	if d.pixel == 2 && c.Left() < d.row*c.Height {
		return false
	}
	for y := range c.Height {
		row := c.pixels[y*c.stride:][:d.row]
		n := c.Read(row)
		if d.pixel == 2 {
			clear(row[n&^1:])
		}
		c.Skip(columns - d.row)
	}
	return true
}
