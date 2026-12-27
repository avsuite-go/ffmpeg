// Chronomaster DFA decoder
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

// Ported to Go from libavcodec/dfa.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// chronomaster decodes the videos of the game "Chronomaster". A packet has chunks, and each chunk changes the screen.
type chronomaster struct {
	screen
	isPlanar bool // The screen has one column of four in each quarter, as in some modes of the VGA card.
}

func init() {
	register("dfa", "dfa", "Chronomaster DFA", 0, 0, func(stream *avcodec.Parameters) (picture.Reader, error) {
		if max(stream.Width, stream.Height) >= 1<<16 {
			return nil, picture.Invalid("size of the picture")
		}
		version := stream.Extradata
		return &chronomaster{newScreen(stream), len(version) == 2 && binary.LittleEndian.Uint16(version) == 0x100}, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *chronomaster) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 12
		end        = 0
		palette    = 1
		plain      = 2
		words      = 3 // TSW1
		rows       = 4 // BDLT
		wordRows   = 5 // WDLT
		changes    = 6 // TDLT
		skipWords  = 7 // DSW1
		black      = 8
		doubled    = 9 // DDS1
	)
	r := bitio.NewBytes(packet.Data)
	for kind := uint32(plain); r.Left() > 0 && kind != end; {
		if r.Left() < headerSize {
			return nil, picture.Invalid("size of a chunk")
		}
		r.Skip(4)
		size := int(r.Little32())
		isCorrect := true
		switch kind = r.Little32(); kind {
		case palette:
			for i := range min(size/3, len(d.palette)) {
				d.palette[i] = sixBits(r.Big24())
			}
		case plain:
			isCorrect = r.Read(d.pixels) == len(d.pixels)
		case words:
			isCorrect = d.readWords(&r)
		case rows:
			isCorrect = d.readRows(&r)
		case wordRows:
			isCorrect = d.readWordRows(&r)
		case changes:
			isCorrect = d.readChanges(&r)
		case skipWords:
			isCorrect = d.readSkipWords(&r)
		case black:
			clear(d.pixels)
		case doubled:
			isCorrect = d.readDoubled(&r)
		}
		if !isCorrect {
			return nil, picture.Invalid("chunk")
		}
	}
	f, err := d.show()
	if err != nil || !d.isPlanar {
		return f, err
	}
	columns, quarter := f.Width/4, f.Height/4*f.Width
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:f.Width]
		first := y&3*columns + y/4*f.Width
		for x := range row {
			row[x] = 0
			if at := first + x/4 + x&3*quarter; at < len(d.pixels) {
				row[x] = d.pixels[at]
			}
		}
	}
	return f, nil
}

// flagReader reads flags from words with 16 bits. The words are between the other data.
type flagReader struct {
	*bitio.Bytes
	flags uint32 // The next flags, with one more bit after the last one.
}

// next returns the next flags. It returns false if the data is too short.
//
// Parameters:
//   - bits: the number of flags.
func (f *flagReader) next(bits int) (uint32, bool) {
	if f.Left() < 2 {
		return 0, false
	}
	if f.flags <= 1 {
		f.flags = uint32(f.Little16()) | 1<<16
	}
	v := f.flags & (1<<bits - 1)
	f.flags >>= bits
	return v, true
}

// copyWords reads a command that copies words from an earlier position. It returns the new position, or false if the data is not
// correct.
//
// Parameters:
//   - r: the data.
//   - at: the position.
func (d *chronomaster) copyWords(r *bitio.Bytes, at int) (int, bool) {
	v := int(r.Little16())
	offset, count := v&0x1FFF*2, (v>>13+2)*2
	if at < offset || len(d.pixels)-at < count {
		return at, false
	}
	if offset == 0 {
		return at + count, true
	}
	repeat(d.pixels, at, offset, count)
	return at + count, true
}

// readWords reads new words, or copies of earlier words. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readWords(r *bitio.Bytes) bool {
	count, at := r.Little32(), int(r.Little32())
	if count == 0 && at == len(d.pixels) {
		return true
	}
	if at >= len(d.pixels) {
		return false
	}
	flags := flagReader{Bytes: r}
	for ; count > 0; count-- {
		flag, ok := flags.next(1)
		if !ok || len(d.pixels)-at < 2 {
			return false
		}
		if flag != 0 {
			if at, ok = d.copyWords(r, at); !ok {
				return false
			}
			continue
		}
		d.pixels[at], d.pixels[at+1] = r.Byte(), r.Byte()
		at += 2
	}
	return true
}

// readSkipWords reads new words, copies of earlier words, or the distance to the next word that changes. It returns false if the data
// is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readSkipWords(r *bitio.Bytes) bool {
	flags, at := flagReader{Bytes: r}, 0
	for range r.Little16() {
		flag, ok := flags.next(2)
		if !ok || len(d.pixels)-at < 2 {
			return false
		}
		switch flag {
		case 1, 3:
			if at, ok = d.copyWords(r, at); !ok {
				return false
			}
		case 2:
			at += int(r.Little16())
		default:
			d.pixels[at], d.pixels[at+1] = r.Byte(), r.Byte()
			at += 2
		}
	}
	return true
}

// readDoubled reads pixels that each have two rows and two columns. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readDoubled(r *bitio.Bytes) bool {
	width, at := d.Stream.Width, 0
	if (width|d.Stream.Height)&1 != 0 {
		return false
	}
	put := func(color byte) {
		d.pixels[at], d.pixels[at+1], d.pixels[at+width], d.pixels[at+width+1] = color, color, color, color
		at += 2
	}
	flags := flagReader{Bytes: r}
	for range r.Little16() {
		flag, ok := flags.next(2)
		if !ok {
			return false
		}
		switch flag {
		case 1, 3:
			v := int(r.Little16())
			offset, count := v&0x1FFF*4, (v>>13+2)*2
			if at < offset || len(d.pixels)-at < 2*count+width {
				return false
			}
			for range count {
				put(d.pixels[at-offset])
			}
		case 2:
			// The C version permits only a distance of 0 at the end of the picture.
			if at-len(d.pixels) < 2*int(r.Little16()) {
				return false
			}
		default:
			if width < 4 || len(d.pixels)-at < width+4 {
				return false
			}
			put(r.Byte())
			put(r.Byte())
		}
	}
	return true
}

// readRowParts reads the parts of a row that change. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - row: the row.
//   - count: the number of parts.
//   - size: the number of bytes in a value.
func readRowParts(r *bitio.Bytes, row []byte, count, size int) bool {
	for range count {
		if len(row) <= int(r.PeekByte()) {
			return false
		}
		row = row[r.Byte():]
		values := int(int8(r.Byte()))
		length := size * abs(values)
		if len(row) < length {
			return false
		}
		if values >= 0 {
			if r.Read(row[:length]) != length {
				return false
			}
		} else if size == 1 {
			fill(row[:length], r.Byte())
		} else {
			picture.Repeat(row[:length], binary.LittleEndian.AppendUint16(nil, r.Little16()))
		}
		row = row[length:]
	}
	return true
}

// readRows reads changes for some of the rows. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readRows(r *bitio.Bytes) bool {
	first := int(r.Little16())
	if first >= d.Stream.Height {
		return false
	}
	count := int(r.Little16())
	if first+count > d.Stream.Height {
		return false
	}
	for i := range count {
		if r.Left() < 1 || !readRowParts(r, d.row(first+i), int(r.Byte()), 1) {
			return false
		}
	}
	return true
}

// readWordRows reads changes for rows, with commands to skip rows. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readWordRows(r *bitio.Bytes) bool {
	count, height, y := int(r.Little16()), d.Stream.Height, 0
	if count > height {
		return false
	}
	for left := count - 1; left >= 0; left-- {
		if r.Left() < 2 {
			return false
		}
		command := r.Little16()
		for command&0xC000 == 0xC000 {
			skip := -int(int16(command))
			if height-y <= skip || y+left+skip > height {
				return false
			}
			y += skip
			command = r.Little16()
		}
		if y >= height {
			return false
		}
		row := d.row(y)
		if command&0x8000 != 0 {
			row[len(row)-1] = byte(command)
			command = r.Little16()
		}
		y++
		if !readRowParts(r, row, int(command), 2) {
			return false
		}
	}
	return true
}

// readChanges reads new words with the distance between them. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
func (d *chronomaster) readChanges(r *bitio.Bytes) bool {
	dst := d.pixels
	for count := r.Little32(); count > 0; count-- {
		if r.Left() < 2 {
			return false
		}
		size, skip := 2*int(r.Byte()), 2*int(r.Byte())
		if len(dst) < size+skip || r.Left() < size {
			return false
		}
		r.Read(dst[skip:][:size])
		dst = dst[skip+size:]
	}
	return true
}
