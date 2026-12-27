// Animations of IFF files
// Copyright (c) 2010 Peter Ross <pross@xvid.org>
// Copyright (c) 2010 Sebastian Vater <cdgs.basty@googlemail.com>
// Copyright (c) 2016 Paul B Mahol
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

// Ported to Go from libavcodec/iff.c in FFmpeg 9.1.

package iff

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// animation has the pictures and the parameters of an animation. A packet changes the picture before the last picture, because the
// Amiga shows one picture while it changes the other one.
type animation struct {
	size         int       // The size of a picture, or 0 if the file is not an animation.
	pictures     [2][]byte // The bit planes. The next change is for the first picture.
	palette      [256]uint32
	rowSize      int // The number of bytes in one row of a bit plane.
	lineSize     int // The number of bytes in one row of all bit planes.
	depth        int // The number of bit planes.
	isShort      bool
	isBrush      bool // The changes are all for one picture.
	isInterlaced bool
}

// start makes the pictures.
//
// Parameters:
//   - rowSize: the number of bytes in one row of a bit plane.
//   - depth: the number of bit planes.
//   - height: the number of rows.
func (a *animation) start(rowSize, depth, height int) {
	a.rowSize, a.depth, a.lineSize = rowSize, depth, rowSize*depth
	for i := range a.pictures {
		a.pictures[i] = make([]byte, max(a.size, a.lineSize*height))
	}
}

// copyPicture copies the first picture to the second one.
func (a *animation) copyPicture() { copy(a.pictures[1], a.pictures[0]) }

// readChunks reads the chunks before the data of the picture.
//
// Parameters:
//   - r: the packet. After the function, it is at the data of the picture.
func (d *decoder) readChunks(r *bitio.Bytes) error {
	const headerSize, headerPart = 40, 24
	a := &d.animation
	r.Skip(4)
	for r.Left() > 0 {
		id, size := r.Next(4), r.Big32()
		skip := size + size&1
		switch string(id) {
		case "ANHD":
			if size < headerSize {
				return picture.Invalid("size of the header")
			}
			d.compression = int(r.Byte())<<8 | d.compression&0xFF
			r.Skip(19)
			flags := r.Big32()
			a.isShort, a.isBrush, a.isInterlaced = flags&1 == 0, flags == 2, flags&0x40 != 0
			skip -= headerPart
		case "BODY":
			d.compression &= 0xFF
			return nil
		case "DLTA":
			return nil
		case "CMAP":
			count := int(size / 3)
			if count > len(a.palette) {
				return picture.Invalid("size of the palette")
			}
			for i := range count {
				if d.holdBits != 0 {
					a.palette[i] = r.Little24() | picture.Opaque
				} else {
					a.palette[i] = r.Big24() | picture.Opaque
				}
			}
			skip = size & 1
		}
		r.Skip(int(skip))
	}
	return nil
}

// readChange reads a picture that changes a picture before it.
//
// Parameters:
//   - f: the new picture. All its pixels are 0.
//   - data: the changes.
func (d *decoder) readChange(f *avutil.Frame, data []byte) error {
	a := &d.animation
	isIndexed := f.PixelFormat == avutil.PixelFormatPAL8 || f.PixelFormat == avutil.PixelFormatGRAY8
	if d.compression&0xFF > 1 {
		return picture.Unsupported("type of compression")
	}
	switch d.compression >> 8 {
	case 3:
		a.readHorizontal(data)
	case 5:
		vertical{unit: 1, number: 1, isXOR: a.isBrush}.read(a, data)
	case 7:
		vertical{unit: a.width(), number: 1, isSplit: true}.read(a, data)
	case 8:
		vertical{unit: a.width(), number: a.width()}.read(a, data)
	case 'J':
		a.readJ(data, f.Width)
	case 'd', 'e':
		if a.isInterlaced {
			return picture.Unsupported("type of compression")
		}
		a.readRunsAt(data, (f.Width+7)/8, d.compression>>8 == 'd')
	case 'l':
		a.readL(data, (f.Width+7)/8)
	default:
		return picture.Unsupported("type of compression")
	}
	if !isIndexed && d.holdBits == 0 {
		return picture.Unsupported("type of picture")
	}
	if d.holdBits != 0 && !isIndexed {
		d.ham.start(a.palette[:1<<d.holdBits], d.holdBits)
		d.ham.addMask(d.depth, d.masking == maskPlane)
	}
	data = a.pictures[0]
	for y := range f.Height {
		row := picture.Row(f, 0, y)
		pixels := d.codes
		if isIndexed {
			pixels = row[:f.Width]
		} else {
			clear(pixels)
		}
		for i := range min(d.depth, 8) {
			picture.AddPlane(pixels, data[y*a.lineSize+i*a.rowSize:][:a.rowSize], i)
		}
		if !isIndexed {
			d.ham.paint(row, d.codes[:f.Width])
		}
	}
	if f.PixelFormat == avutil.PixelFormatPAL8 {
		copy(picture.Palette(f), a.palette[:])
	}
	if !a.isBrush {
		a.pictures[0], a.pictures[1] = a.pictures[1], a.pictures[0]
	}
	return nil
}

// width returns the number of bytes that a change writes at a time.
func (a *animation) width() int {
	if a.isShort {
		return 2
	}
	return 4
}

// writer writes big-endian numbers to a picture. A number that is not fully in the picture stops the writer until the next Seek.
type writer struct {
	data   []byte
	at     int
	isFull bool
}

// Seek moves the position. A position before the picture goes to the start of the picture.
//
// Parameters:
//   - at: the position. The C version uses it as a number with a sign.
func (w *writer) Seek(at uint32) {
	position := int(int32(at))
	w.isFull = position > len(w.data)
	w.at = min(max(position, 0), len(w.data))
}

// Left returns the number of bytes after the position.
func (w *writer) Left() int { return len(w.data) - w.at }

// Skip moves the position forward.
//
// Parameters:
//   - n: the number of bytes. A negative number goes to the end.
func (w *writer) Skip(n int) {
	if !w.isFull {
		w.isFull = n < 0 || n > w.Left()
		if w.isFull {
			n = w.Left()
		}
		w.at += n
	}
}

// Write writes a number.
//
// Parameters:
//   - v: the number.
//   - size: the number of bytes.
func (w *writer) Write(v uint32, size int) {
	if w.isFull || w.Left() < size {
		w.isFull = true
		return
	}
	switch dst := w.data[w.at:]; size {
	case 1:
		dst[0] = byte(v)
	case 2:
		binary.BigEndian.PutUint16(dst, uint16(v))
	default:
		binary.BigEndian.PutUint32(dst, v)
	}
	w.at += size
}

// read reads a big-endian number.
//
// Parameters:
//   - r: the data.
//   - size: the number of bytes.
func read(r *bitio.Bytes, size int) uint32 {
	switch size {
	case 1:
		return uint32(r.Byte())
	case 2:
		return uint32(r.Big16())
	}
	return r.Big32()
}

// place converts a position in a bit plane to a position in the picture.
//
// Parameters:
//   - offset: the position.
//   - rowSize: the number of bytes in a row for the position.
//   - plane: the number of the bit plane.
func (a *animation) place(offset, rowSize uint32, plane int) uint32 {
	return offset/rowSize*uint32(a.lineSize) + offset%rowSize + uint32(plane*a.rowSize)
}

// readHorizontal reads changes that go from the left to the right.
//
// Parameters:
//   - data: the changes.
func (a *animation) readHorizontal(data []byte) {
	table, w := bitio.NewBytes(data), writer{data: a.pictures[0][:a.size]}
	for plane := range a.depth {
		start := table.Big32()
		if start == 0 || int(start) >= len(data) {
			continue
		}
		r := bitio.NewBytes(data[start:])
		position := uint32(0)
		put := func() {
			w.Seek(a.place(position, uint32(a.rowSize), plane))
			w.Write(uint32(r.Big16()), 2)
		}
		for r.Left() > 3 {
			offset := int16(r.Big16())
			if offset == -1 {
				break
			}
			if offset >= 0 {
				position += uint32(offset) * 2
				put()
				continue
			}
			count := r.Big16()
			position += uint32(-2 * (int32(offset) + 2))
			for range count {
				position += 2
				put()
			}
		}
	}
}

// vertical reads changes that go from the top to the bottom of a column.
type vertical struct {
	unit    int  // The number of bytes in the width of a column.
	number  int  // The number of bytes in a command.
	isSplit bool // The commands and the values are in different parts of the data.
	isXOR   bool // A value inverts bits. If not, it replaces the bits.
}

// read changes the first picture.
//
// Parameters:
//   - a: the pictures.
//   - data: the changes.
func (v vertical) read(a *animation, data []byte) {
	const secondTable = 32
	if v.isSplit && len(data) <= 2*secondTable {
		return
	}
	table, valueTable, w := bitio.NewBytes(data), bitio.NewBytes(data), writer{data: a.pictures[0][:a.size]}
	valueTable.Seek(secondTable)
	columns := (a.rowSize + v.unit - 1) / v.unit
	isHalf := a.rowSize%v.unit != 0 // The last column has only one half of its width.
	copyBit := uint32(1) << (8*v.number - 1)
	for plane := range a.depth {
		start, valueStart := table.Big32(), uint32(0)
		if v.isSplit {
			valueStart = valueTable.Big32()
		}
		if start == 0 {
			continue
		}
		if int(start) >= len(data) || int(valueStart) >= len(data) {
			if v.isSplit {
				return
			}
			continue
		}
		commands := bitio.NewBytes(data[start:])
		values := &commands
		if v.isSplit {
			r := bitio.NewBytes(data[valueStart:])
			values = &r
		}
		for column := range columns {
			c := verticalColumn{vertical: v, animation: a, writer: &w, commands: &commands, values: values,
				at: uint32(column*v.unit + plane*a.rowSize), size: v.unit}
			if isHalf && column == columns-1 {
				c.size = v.unit / 2
				copyBit = min(copyBit, 0x8000) // The next bit planes also use this value.
			}
			if c.copyBit = copyBit; !c.read() {
				return
			}
		}
	}
}

// verticalColumn is one column of a bit plane.
type verticalColumn struct {
	vertical
	*animation
	*writer
	commands, values *bitio.Bytes
	copyBit          uint32 // This bit of a command shows that there is a value for each row.
	at               uint32 // The position in the picture.
	size             int    // The number of bytes in the width of the column.
}

// value reads the value for one row.
func (c *verticalColumn) value() uint32 {
	v := read(c.values, c.size)
	if c.isSplit {
		c.values.Skip(c.unit - c.size)
	}
	return v
}

// put writes the value for one row and goes to the next row.
//
// Parameters:
//   - v: the value.
func (c *verticalColumn) put(v uint32) {
	c.Seek(c.at)
	if c.isXOR && int(c.at) < len(c.data) {
		v ^= uint32(c.data[c.at])
	}
	c.Write(v, c.size)
	c.at += uint32(c.lineSize)
}

// read reads the commands. It returns false if the data is not correct.
func (c *verticalColumn) read() bool {
	// The commands with more than one byte stop at the end of the data and at the end of the picture.
	isBounded := c.number > 1
	for i := int32(read(c.commands, c.number)); i > 0 && !(isBounded && c.commands.Left() <= 4); i-- {
		command := read(c.commands, c.number)
		switch {
		case command == 0:
			count := read(c.commands, min(c.number, c.size))
			v := c.value()
			if c.unit == 4 && int64(c.at)+(int64(count)-1)*int64(c.lineSize) > int64(len(c.data)) {
				return false
			}
			for ; count > 0 && !(isBounded && c.Left() <= 1); count-- {
				c.put(v)
			}
		case command < c.copyBit:
			c.at += command * uint32(c.lineSize)
		default:
			for count := command & (c.copyBit - 1); count > 0; count-- {
				if isBounded && (c.values.Left() <= 1 || c.Left() <= 1) {
					break
				}
				c.put(c.value())
			}
		}
	}
	return true
}

// readJ reads changes for groups of bytes in all bit planes.
//
// Parameters:
//   - data: the changes.
//   - width: the number of pixels in a row.
func (a *animation) readJ(data []byte, width int) {
	const screenWidth = 320
	r, dst := bitio.NewBytes(data), a.pictures[0][:a.size]
	rowSize, margin := (width+7)/8, 0
	if width < screenWidth {
		// The positions are for a full screen, and the picture is in the center.
		rowSize, margin = screenWidth/8, (screenWidth-width)/8/2
		if margin == 0 {
			rowSize = (width + 7) / 8
		}
	}
	for r.Left() >= 2 {
		kind := r.Big16()
		if kind != 1 && kind != 2 {
			return
		}
		// A group of the first type has one byte in each row. A group of the second type has more bytes.
		isXOR, rows, count := r.Big16() != 0, int(r.Big16()), 1
		if kind == 2 {
			count = int(r.Big16())
		}
		groups := int(r.Big16())
		for range groups {
			offset := a.place(uint32(r.Big16()), uint32(rowSize), 0) - uint32(margin)
			if kind == 1 && (rows == 0 || r.Left() < rows*a.depth) {
				return
			}
			for row := range rows {
				for plane := range a.depth {
					if r.Left() < count || count == 0 {
						return
					}
					at := offset + uint32(row*a.lineSize+plane*a.rowSize)
					for _, v := range r.Next(count) {
						if int(at) >= len(dst) {
							return
						}
						if isXOR {
							v ^= dst[at]
						}
						dst[at] = v
						at++
					}
				}
			}
			r.Skip(rows * count * a.depth & 1)
		}
	}
}

// readRunsAt reads runs that have a position.
//
// Parameters:
//   - data: the changes.
//   - rowSize: the number of bytes in a row for the positions.
//   - isLong: the numbers have 4 bytes. If not, they have 2 bytes.
func (a *animation) readRunsAt(data []byte, rowSize int, isLong bool) {
	if len(data) <= 4*a.depth {
		return
	}
	unit := 2
	if isLong {
		unit = 4
	}
	table, w := bitio.NewBytes(data), writer{data: a.pictures[0][:a.size]}
	for plane := range a.depth {
		start := table.Big32()
		if start == 0 || int(start) >= len(data) {
			continue
		}
		r := bitio.NewBytes(data[start:])
		entries := int(read(&r, unit))
		if isLong && entries*8 > r.Left() {
			return
		}
		for entries > 0 && r.Left() >= unit+4 {
			count := int(int32(read(&r, unit)))
			if !isLong {
				count = int(int16(count))
			}
			w.Seek(a.place(r.Big32(), uint32(rowSize), plane))
			if count >= 0 {
				v := read(&r, unit)
				if isLong && count > 0 && 4+(count-1)*a.lineSize > w.Left() {
					continue
				}
				for ; count > 0 && w.Left() > 0; count-- {
					w.Write(v, unit)
					w.Skip(a.lineSize - unit)
				}
			} else {
				for ; count < 0 && r.Left() > 0; count++ {
					w.Write(read(&r, unit), unit)
					w.Skip(a.lineSize - unit)
				}
			}
			entries--
		}
	}
}

// readL reads runs that have the positions and the values in different parts of the data.
//
// Parameters:
//   - data: the changes.
//   - rowSize: the number of bytes in a row for the positions.
func (a *animation) readL(data []byte, rowSize int) {
	const secondTable, unit = 32, 2
	if len(data) <= 2*secondTable {
		return
	}
	table, positionTable, w := bitio.NewBytes(data), bitio.NewBytes(data), writer{data: a.pictures[0][:a.size]}
	positionTable.Seek(secondTable)
	step := unit // The distance to the next word.
	if a.isShort {
		step = rowSize * a.depth
	}
	total := 0
	for plane := range a.depth {
		start, positionStart := int(table.Big32()), int(positionTable.Big32())
		if start == 0 {
			continue
		}
		if 2*start >= len(data) || 2*positionStart >= len(data) {
			return
		}
		values, positions := bitio.NewBytes(data[2*start:]), bitio.NewBytes(data[2*positionStart:])
		for positions.Left() >= 4 {
			offset, count := uint32(positions.Big16()), int(int16(positions.Big16()))
			if offset == 0xFFFF || total > a.size {
				break
			}
			isRun := count < 0
			if isRun && values.Left() < unit || !isRun && values.Left() < unit*count {
				break
			}
			w.Seek(a.place(unit*offset, uint32(rowSize), plane))
			var v uint32
			if isRun {
				v = uint32(values.Big16())
				if count = -count; count > 0x7FFF {
					count = -count // This is the overflow of a number with 16 bits.
				}
			}
			total += count
			for range max(count, 0) {
				if !isRun {
					v = uint32(values.Big16())
				}
				w.Write(v, unit)
				w.Skip(step - unit)
			}
		}
	}
}
