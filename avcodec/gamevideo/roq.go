// id RoQ video decoder
// Copyright (C) 2003 The FFmpeg project
// Copyright (C) 2003 Mike Melanson
// Copyright (C) 2003 Dr. Tim Ferguson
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

// Ported to Go from libavcodec/roqvideodec.c and libavcodec/roqvideo.c in FFmpeg 9.1.

package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// roqSmall is the number of small cells in a block of the codebook.
const roqSmall = 4

// roqCell has two rows and two columns of brightness, and one color.
type roqCell struct {
	luma   [4]byte
	chroma [2]byte
}

// roq decodes the videos of the game "Quake III" and of other games from id Software. The packet has a codebook with cells of 2x2
// pixels, and a codebook with groups of four cells. A block is a copy from the last picture, or it comes from a codebook.
type roq struct {
	picture.Base
	roqPictures
	count  int // The number of pictures, but not more than 2.
	cells  [256]roqCell
	groups [256][roqSmall]byte
}

// roqPictures has the last two pictures. The decoder and the encoder use it. A block that does not change stays as it is in the picture
// before the last one, because the two pictures exchange their memory.
type roqPictures struct {
	width, height int
	current       []byte // The three planes of the current picture. They have the same size.
	last          []byte // The planes of the last picture.
}

// newRoqPictures returns two pictures in which all values are zero.
//
// Parameters:
//   - width, height: the size.
func newRoqPictures(width, height int) roqPictures {
	size := 3 * width * height
	return roqPictures{width: width, height: height, current: make([]byte, size), last: make([]byte, size)}
}

// roqCommands reads the commands. Each command has two bits.
type roqCommands struct {
	bitio.Bytes
	bits  uint16
	count int
	end   int // The end of the data of the picture.
}

func init() {
	register("roq", "roqvideo", "id RoQ video", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if stream.Width%16 != 0 || stream.Height%16 != 0 {
			return nil, picture.Unsupported("size that is not a multiple of 16")
		}
		d := &roq{Base: picture.NewBase(stream), roqPictures: newRoqPictures(stream.Width, stream.Height)}
		d.Stream.PixelFormat = avutil.PixelFormatYUVJ444P
		d.Stream.Color.Range = avutil.RangeFull
		return d, nil
	})
}

// next returns the next command, and false at the end of the data.
func (c *roqCommands) next() (byte, bool) {
	if c.Position() >= c.end {
		return 0, false
	}
	if c.count == 0 {
		c.bits, c.count = uint16(c.Little16()), 8
	}
	command := byte(c.bits >> 14)
	c.bits <<= 2
	c.count--
	return command, true
}

// ReadPicture implements [picture.Reader].
func (d *roq) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	if d.count == 1 {
		copy(d.current, d.last)
	}
	d.count = min(d.count+1, 2)
	d.readChunks(bitio.NewBytes(packet.Data))
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	pixels := d.current
	for plane := range 3 {
		for y := range f.Height {
			copy(picture.Row(f, plane, y), pixels[:f.Width])
			pixels = pixels[f.Width:]
		}
	}
	// The next picture changes the picture before this one.
	d.current, d.last = d.last, d.current
	return f, nil
}

// readChunks reads the codebooks and the picture.
//
// Parameters:
//   - r: the packet.
func (d *roq) readChunks(r bitio.Bytes) {
	const (
		codebook  = 0x1002
		blocks    = 0x1011
		cellSize  = 6
		blockSize = 16
	)
	size, vector := 0, 0
	for kind := 0; r.Left() >= 8 && kind != blocks; {
		kind = int(r.Little16())
		size = int(r.Little32())
		vector = int(r.Little16())
		if kind != codebook {
			continue
		}
		cells, groups := vector>>8, vector&0xFF
		if cells == 0 {
			cells = len(d.cells)
		}
		if groups == 0 && cells*cellSize < size {
			groups = len(d.groups)
		}
		for i := range d.cells[:cells] {
			readZeros(&r, d.cells[i].luma[:])
			readZeros(&r, d.cells[i].chroma[:])
		}
		for i := range d.groups[:groups] {
			readZeros(&r, d.groups[i][:])
		}
	}
	c := roqCommands{Bytes: r, end: r.Position() + min(size, r.Left())}
	for y := 0; y < d.Stream.Height; y += blockSize {
		for x := 0; x < d.Stream.Width; x += blockSize {
			for i := range 4 {
				if !d.readBlock(&c, x+i&1*8, y+i>>1*8, 8, vector) {
					return
				}
			}
		}
	}
}

// readBlock reads one block. It returns false at the end of the data.
//
// Parameters:
//   - c: the commands.
//   - x, y: the position.
//   - size: the number of rows and columns.
//   - vector: the vector that applies to all blocks.
func (d *roq) readBlock(c *roqCommands, x, y, size, vector int) bool {
	const (
		keep  = 0
		move  = 1
		group = 2
	)
	command, isFound := c.next()
	if !isFound {
		return false
	}
	half := size / 2
	switch command {
	case keep:
	case move:
		v := int(c.Byte())
		if d.count >= 2 {
			d.copyBlock(x, y, 8-v>>4-int(int8(vector>>8)), 8-v&15-int(int8(vector)), size)
		}
	case group:
		for i, cell := range d.groups[c.Byte()] {
			d.paint(x+i&1*half, y+i>>1*half, half/2, &d.cells[cell])
		}
	default:
		for i := range 4 {
			if size == 4 {
				d.paint(x+i&1*half, y+i>>1*half, 1, &d.cells[c.Byte()])
			} else if !d.readBlock(c, x+i&1*half, y+i>>1*half, half, vector) {
				return false
			}
		}
	}
	return true
}

// copyBlock copies a block from the last picture. It does nothing if the source is not completely in the picture.
//
// Parameters:
//   - x, y: the position.
//   - moveX, moveY: the vector.
//   - size: the number of rows and columns.
func (p *roqPictures) copyBlock(x, y, moveX, moveY, size int) {
	fromX, fromY := x+moveX, y+moveY
	if fromX < 0 || fromX > p.width-size || fromY < 0 || fromY > p.height-size {
		return
	}
	for plane := range 3 {
		for i := range size {
			row := (plane*p.height + i) * p.width
			copy(p.current[row+y*p.width+x:][:size], p.last[row+fromY*p.width+fromX:])
		}
	}
}

// paint writes the pixels of a cell.
//
// Parameters:
//   - x, y: the position.
//   - scale: the number of rows and columns for each pixel of the cell.
//   - cell: the cell.
func (p *roqPictures) paint(x, y, scale int, cell *roqCell) {
	size := p.width * p.height
	for i := range 2 * scale {
		at := (y+i)*p.width + x
		luma := cell.luma[i/scale*2:]
		fill(p.current[at:][:scale], luma[0])
		fill(p.current[at+scale:][:scale], luma[1])
		fill(p.current[size+at:][:2*scale], cell.chroma[0])
		fill(p.current[2*size+at:][:2*scale], cell.chroma[1])
	}
}
