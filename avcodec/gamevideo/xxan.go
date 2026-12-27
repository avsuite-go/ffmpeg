// Wing Commander IV video decoder
// Copyright (C) 2011 Konstantin Shishkov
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

// Ported to Go from libavcodec/xxan.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// xxan decodes the videos of the game "Wing Commander IV". The brightness has 6 bits. The data has only each second pixel, and the
// decoder calculates the pixels between them.
type xxan struct {
	picture.Kept
	luma []byte
	data []byte // The data after the decompression.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "xan_wc4", Name: "xan_wc4", LongName: "Wing Commander IV / Xxan"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			if stream.Height < 8 || stream.Width&1 != 0 {
				return nil, picture.Invalid("size of the picture")
			}
			d := &xxan{Kept: picture.NewKept(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			d.luma, d.data = make([]byte, stream.Width*stream.Height), make([]byte, stream.Width*stream.Height)
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *xxan) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		complete = 0
		change   = 1
	)
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	r := bitio.NewBytes(packet.Data)
	kind, chroma, correction := r.Little32(), r.Little32(), uint32(0)
	first := 16
	if kind == complete {
		first, correction = 12, r.Little32()
	} else if kind != change {
		return nil, picture.Invalid("type of the picture")
	}
	if !d.readChroma(f, &r, chroma) {
		return nil, picture.Invalid("colors of the picture")
	}
	r.Seek(first)
	steps := d.data[:len(d.data)/2]
	if !readXXanCodes(steps, &r) {
		return nil, picture.Invalid("data of the picture")
	}
	if kind == change {
		d.changeLuma(steps)
	} else {
		d.startLuma(steps)
	}
	if correction != 0 && int(correction) < len(packet.Data) {
		r.Seek(8 + int(correction))
		if count, isCorrect := unpackXan(steps, &r, false); isCorrect {
			for i, v := range steps[:min(count, len(steps)-1)] {
				d.luma[2*i+1] = (d.luma[2*i+1] + v<<1) & 0x3F
			}
		}
	}
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:f.Width]
		for x, v := range d.luma[y*f.Width:][:f.Width] {
			row[x] = v<<2 | v>>3
		}
	}
	return d.Show()
}

// startLuma makes the brightness from the differences with the row above.
//
// Parameters:
//   - steps: the differences for each second pixel.
func (d *xxan) startLuma(steps []byte) {
	const mask = 0x1F
	width := d.Stream.Width
	last := 0 // The brightness with 5 bits.
	for y := range d.Stream.Height {
		row := d.luma[y*width:][:width]
		if y == 0 {
			last = int(steps[0])
		} else {
			last = (int(d.luma[(y-1)*width]>>1) + int(steps[0])) & mask
		}
		row[0] = byte(last << 1)
		for x := 1; x < width-1; x += 2 {
			above := last
			if y > 0 {
				above = int(d.luma[(y-1)*width+x+1] >> 1)
			}
			v := (above + int(steps[(x+1)/2])) & mask
			row[x], row[x+1] = byte(last+v), byte(v<<1)
			last = v
		}
		row[width-1] = byte(last << 1)
		steps = steps[width/2:]
	}
}

// changeLuma adds differences to the brightness of the last picture.
//
// Parameters:
//   - steps: the differences for each second pixel.
func (d *xxan) changeLuma(steps []byte) {
	const mask = 0x3F
	width := d.Stream.Width
	for y := range d.Stream.Height {
		row := d.luma[y*width:][:width]
		last := (row[0] + steps[0]<<1) & mask
		row[0] = last
		for x := 1; x < width-1; x += 2 {
			v := (row[x+1] + steps[(x+1)/2]<<1) & mask
			row[x], row[x+1] = (last+v)>>1, v
			last = v
		}
		row[width-1] = last
		steps = steps[width/2:]
	}
}

// readChroma reads the color planes. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture. The pixels with the number 0 do not change.
//   - r: the packet.
//   - position: the position of the data. If it is 0, the planes do not change.
func (d *xxan) readChroma(f *avutil.Frame, r *bitio.Bytes, position uint32) bool {
	if position == 0 {
		return true
	}
	if position += 4; int(position) >= r.Left() {
		return false
	}
	r.Seek(int(position))
	size := 1 // The number of rows and columns with the same color.
	if r.Little16() == 0 {
		size = 2
	}
	table := r.Rest()
	last := int(r.Little16()) // The number of the last color.
	if 2*last >= r.Left() {
		return false
	}
	r.Skip(2 * last)
	clear(d.data)
	count, isCorrect := unpackXan(d.data, r, false)
	if !isCorrect {
		return false
	}
	numbers := d.data[:count]
	rows, width := f.Height/2/size*size, f.Width/2
	for y := 0; y < rows; y += size {
		for x := 0; x < width; x += size {
			if len(numbers) == 0 {
				return true
			}
			number := int(numbers[0])
			if numbers = numbers[1:]; number == 0 {
				continue
			}
			if number > last {
				return false
			}
			color := binary.LittleEndian.Uint16(table[2*number:])
			for plane, v := range [3]byte{1: byte(color >> 3 & 0xF8), 2: byte(color >> 8 & 0xF8)} {
				for i := range size {
					if plane > 0 {
						fill(picture.Row(f, plane, y+i)[x:][:size], v|v>>5)
					}
				}
			}
		}
	}
	// The last rows are copies of the rows above them.
	left := (f.Height+1)/2 - rows
	for i := range left {
		for plane := 1; plane < 3; plane++ {
			copy(picture.Row(f, plane, rows+i), picture.Row(f, plane, rows+i-left))
		}
	}
	return true
}

// readXXanCodes decompresses bytes with Huffman codes. It returns false if the number of bytes is not correct.
//
// Parameters:
//   - dst: the bytes.
//   - r: the size of the tree, the first number that is not a value, the tree and the codes.
func readXXanCodes(dst []byte, r *bitio.Bytes) bool {
	tree := *r
	start := r.Position()
	size := int(r.Byte())
	end := int(r.Byte())
	r.Skip(2 * size)
	root := end + size
	at, node := 0, root
	for {
		bits := r.Byte()
		for i := range 8 {
			tree.Seek(start + 2*(node-end) + int(bits>>(7-i)&1))
			switch node = int(tree.Byte()); {
			case node == end:
				return at == len(dst)
			case node < end:
				if at == len(dst) {
					return false
				}
				dst[at], node = byte(node), root
				at++
			}
		}
		if r.Left() == 0 {
			return at == len(dst)
		}
	}
}
