// Westwood Studios VQA video decoder
// Copyright (c) 2003 Mike Melanson <melanson@pcisys.net>
// Copyright (c) 2021 Pekka Väänänen <pekka.vaananen@iki.fi>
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

// Ported to Go from libavcodec/vqavideo.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// westwood decodes the videos of games from Westwood Studios. A picture has blocks with 4 columns and 2 or 4 rows. The pixels of the
// blocks come from a table, the codebook. A new codebook can come in parts, with one part in each packet.
type westwood struct {
	screen
	version   byte
	rows      int            // The number of rows in a block.
	isDeep    bool           // The pixels have 16 bits.
	codebook  []byte         // The pixels of all blocks.
	next      []byte         // The parts of the next codebook.
	parts     int            // The number of parts in a codebook.
	countdown int            // The number of parts before the codebook changes.
	blocks    []byte         // The numbers of the blocks.
	chunks    map[string]int // The positions of the chunks in the packet.

}

const (
	vqaColumns  = 4                   // The number of columns in a block.
	vqaCodebook = 0x10000 * 4 * 4 * 2 // The size of the largest codebook.
	vqaPixels   = 640 * 480           // The largest number of pixels.
)

func init() {
	picture.Register(avcodec.Descriptor{ID: "ws_vqa", Name: "vqavideo", LongName: "Westwood Studios VQA (Vector Quantized Animation) video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			return newWestwood(stream)
		})
}

// newWestwood starts the decoder.
//
// Parameters:
//   - stream: the parameters of the stream.
func newWestwood(stream *avcodec.Parameters) (picture.Reader, error) {
	header := stream.Extradata
	if len(header) != 42 {
		return nil, picture.Invalid("size of the header")
	}
	copied := *stream
	copied.Width, copied.Height = int(binary.LittleEndian.Uint16(header[6:])), int(binary.LittleEndian.Uint16(header[8:]))
	d := &westwood{version: header[0], rows: int(header[11]), parts: int(header[13]), countdown: int(header[13])}
	if d.version < 1 || d.version > 3 {
		return nil, picture.Unsupported("version of VQA")
	}
	if err := avutil.CheckImageSize(copied.Width, copied.Height); err != nil {
		return nil, err
	}
	if header[10] != vqaColumns || d.rows != 2 && d.rows != 4 || copied.Width%vqaColumns != 0 || copied.Height%d.rows != 0 {
		return nil, picture.Invalid("size of the blocks")
	}
	if copied.Width*copied.Height > vqaPixels {
		return nil, picture.Invalid("size of the picture")
	}
	if d.isDeep = header[14]|header[15] == 0; d.isDeep {
		d.screen = newPaddedScreen(&copied, avutil.PixelFormatRGB555LE, 2)
	} else {
		d.screen = newScreen(&copied)
	}
	d.codebook, d.blocks = make([]byte, vqaCodebook), make([]byte, copied.Width/vqaColumns*(copied.Height/d.rows)*2)
	// The last 256 blocks have only one color.
	first := 0xFF00 * 16
	if d.rows == 2 {
		first = 0xF00 * 8
	}
	for i := range 256 * vqaColumns * d.rows {
		d.codebook[first+i] = byte(i / (vqaColumns * d.rows))
	}
	return d, nil
}

// ReadPicture implements [picture.Reader].
func (d *westwood) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	d.chunks = map[string]int{}
	for r.Left() >= 8 {
		tag := string(r.Next(4))
		d.chunks[tag] = r.Position()
		size := r.Big32()
		r.Skip(int(size + size&1))
	}
	isCorrect := d.readCodebook(&r)
	if isCorrect && d.isDeep {
		isCorrect = d.readDeep(&r)
	} else if isCorrect {
		isCorrect = d.readSmall(&r)
	}
	if !isCorrect {
		return nil, picture.Invalid("data of the picture")
	}
	return d.show()
}

// chunk goes to a chunk of the packet. It returns the size of the chunk, and false if the packet does not have the chunk.
//
// Parameters:
//   - r: the packet.
//   - tag: the type of the chunk.
func (d *westwood) chunk(r *bitio.Bytes, tag string) (int, bool) {
	at, isFound := d.chunks[tag]
	if !isFound {
		return 0, false
	}
	r.Seek(at)
	return int(r.Big32()), true
}

// readCodebook reads the palette and a complete codebook. It returns false if the data is not correct.
//
// Parameters:
//   - r: the packet.
func (d *westwood) readCodebook(r *bitio.Bytes) bool {
	if !d.isDeep {
		size, hasPalette := d.chunk(r, "CPL0")
		if _, isPacked := d.chunks["CPLZ"]; hasPalette && (isPacked || size/3 > len(d.palette) || size > r.Left()) {
			return false
		}
		for i := range size / 3 {
			d.palette[i] = sixBits(r.Big24() & 0x3F3F3F)
		}
	}
	packed, isPacked := d.chunk(r, "CBFZ")
	if _, isPlain := d.chunks["CBF0"]; isPlain && isPacked {
		return false
	}
	if isPacked && !unpackVQA(d.codebook, r, packed) {
		return false
	}
	if size, isPlain := d.chunk(r, "CBF0"); isPlain {
		if size > len(d.codebook) {
			return false
		}
		r.Read(d.codebook[:size])
	}
	return true
}

// readSmall reads a picture with a palette, and a part of the next codebook. It returns false if the data is not correct.
//
// Parameters:
//   - r: the packet.
func (d *westwood) readSmall(r *bitio.Bytes) bool {
	const oneColor = 0xFF
	size, isFound := d.chunk(r, "VPTZ")
	if !isFound {
		return false
	}
	written, isCorrect := unpackLCW(d.blocks, r, size)
	if !isCorrect || d.version == 3 {
		return false
	}
	clear(d.blocks[written:])
	half := len(d.blocks) / 2
	number := 0
	for y := 0; y < d.Stream.Height; y += d.rows {
		for x := 0; x < d.Stream.Width; x += vqaColumns {
			low, high, at := d.blocks[number], d.blocks[half+number], y*d.stride+x
			block := int(high)<<8 | int(low)
			if d.version == 1 {
				low, high = d.blocks[2*number], d.blocks[2*number+1]
				block = (int(high)<<8 | int(low)) >> 3
			}
			number++
			if d.version == 1 && high == oneColor {
				for i := range d.rows {
					fill(d.pixels[at+i*d.stride:][:vqaColumns], ^low)
				}
				continue
			}
			src := d.codebook[block*vqaColumns*d.rows:]
			for i := range d.rows {
				copy(d.pixels[at+i*d.stride:][:vqaColumns], src[i*vqaColumns:])
			}
		}
	}
	return d.readPart(r)
}

// readPart reads a part of the next codebook. It returns false if the data is not correct.
//
// Parameters:
//   - r: the packet.
func (d *westwood) readPart(r *bitio.Bytes) bool {
	plain, isPlain := d.chunk(r, "CBP0")
	packed, isPacked := d.chunk(r, "CBPZ")
	size := max(plain, packed)
	if isPlain && isPacked {
		return false
	}
	if isPlain {
		d.chunk(r, "CBP0")
	}
	if !isPlain && !isPacked {
		return true
	}
	if size > len(d.codebook)-len(d.next) || size > r.Left() {
		return false
	}
	d.next = append(d.next, r.Next(size)...)
	if d.countdown--; d.countdown > 0 {
		return true
	}
	d.countdown = d.parts
	next := d.next
	d.next = d.next[:0]
	if isPlain {
		copy(d.codebook, next)
		return true
	}
	all := bitio.NewBytes(next)
	return unpackVQA(d.codebook, &all, len(next))
}

// readDeep reads a picture with 16 bits for each pixel. Some blocks do not change. It returns false if the data is not correct.
//
// Parameters:
//   - r: the packet.
func (d *westwood) readDeep(r *bitio.Bytes) bool {
	const (
		skip     = 0
		same     = 1 // A number of equal blocks.
		list     = 2 // Some blocks with numbers of 8 bits.
		one      = 3
		oneToo   = 4
		longSame = 5 // The count comes after the number of the block.
		longToo  = 6
		pixel    = 2 // The number of bytes in a pixel.
	)
	if size, isPlain := d.chunk(r, "VPTR"); isPlain {
		if size > len(d.blocks) {
			return false
		}
		r.Read(d.blocks[:size])
	} else if size, isPacked := d.chunk(r, "VPRZ"); !isPacked || !unpackVQA(d.blocks, r, size) {
		return false
	}
	b := bitio.NewBytes(d.blocks)
	for y := 0; y < d.Stream.Height; y += d.rows {
		for x := 0; x < d.Stream.Width; {
			if b.Left() < 2 {
				return false
			}
			code := int(b.Little16())
			kind, block, count := code>>13, code&0x1FFF, 1
			switch kind {
			case skip:
				x += vqaColumns * block
				continue
			case same, list:
				count = block>>8<<1 + 1 + kind
				block &= 0xFF
			case one, oneToo:
			case longSame, longToo:
				count = int(b.Byte())
			default:
				return false
			}
			if count > (d.Stream.Width-x)/vqaColumns {
				return false
			}
			for i := range count {
				if i > 0 && kind == list {
					block = int(b.Byte())
				}
				src := d.codebook[block*vqaColumns*pixel*d.rows:]
				for j := range d.rows {
					copy(d.pixels[(y+j)*d.stride+x*pixel:][:vqaColumns*pixel], src[j*vqaColumns*pixel:])
				}
				x += vqaColumns
			}
		}
	}
	return true
}

// unpackVQA does the same as [unpackLCW], but it only tells if the data is correct.
//
// Parameters:
//   - dst: the result.
//   - r: the data.
//   - size: the size of the compressed data.
func unpackVQA(dst []byte, r *bitio.Bytes, size int) bool {
	_, isCorrect := unpackLCW(dst, r, size)
	return isCorrect
}

// unpackLCW decompresses data with the method "format 80" of Westwood Studios. It returns the number of bytes in the result, and false
// if the data is not correct.
//
// Parameters:
//   - dst: the result. The bytes that the data does not have do not change.
//   - r: the data.
//   - size: the size of the compressed data.
func unpackLCW(dst []byte, r *bitio.Bytes, size int) (int, bool) {
	const (
		end      = 0x80
		longCopy = 0xFF
		longRun  = 0xFE
	)
	if size > r.Left() {
		return 0, false
	}
	// A byte with the value 0 shows that the positions are relative.
	isRelative := r.PeekByte() == 0
	if isRelative {
		r.Skip(1)
	}
	at := 0
	for start := r.Position(); r.Position()-start < size; {
		command := r.Byte()
		if command == end {
			break
		}
		if at >= len(dst) {
			return at, false
		}
		position := func() int {
			if v := int(r.Little16()); !isRelative {
				return v
			} else {
				return at - v
			}
		}
		count, from := 0, 0
		switch {
		case command == longCopy:
			count = int(r.Little16())
			from = position()
		case command == longRun:
			count = int(r.Little16())
			color := r.Byte()
			if at+count > len(dst) {
				return at, false
			}
			fill(dst[at:at+count], color)
			at += count
			continue
		case command >= 0xC0:
			count, from = int(command&0x3F)+3, position()
		case command > end:
			if count = int(command & 0x3F); at+count > len(dst) {
				return at, false
			}
			r.Read(dst[at : at+count])
			at += count
			continue
		default:
			count, from = int(command>>4)+3, at-(int(command&15)<<8|int(r.Byte()))
		}
		if from < 0 || max(from, at)+count > len(dst) {
			return at, false
		}
		// The pixels repeat if the two parts overlap.
		for i := range count {
			dst[at+i] = dst[from+i]
		}
		at += count
	}
	return at, true
}
