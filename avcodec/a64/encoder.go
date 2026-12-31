// a64 video encoder: the modes with multiple colors
// Copyright (c) 2009 Tobias Bindhammer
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

// Ported to Go from libavcodec/a64multienc.c in FFmpeg 9.1.

// Package a64 makes video for the home computer Commodore 64.
//
// A screen of this computer has 40x25 characters. A character has 8 rows of 4 wide pixels with 2 bits each. The encoder finds 256
// characters that are sufficient for some successive pictures, and then it gives the numbers of the characters for each picture.
package a64

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/elbg"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
)

const (
	size           = 8               // The number of rows in a character. In a picture, this is also the number of columns.
	columns, lines = 40, 25          // The number of characters on the screen.
	cells          = columns * lines // The number of characters in a picture.
	wide           = size / 2        // The number of pixels in a row of a character.
	area           = size * wide     // The number of pixels in a character.
	characters     = 256             // The number of different characters.
	fieldSize      = characters * 8  // The number of bytes of the characters for one field.
	charsetSize    = 2 * fieldSize   // The computer shows two different sets, one after the other.
	colorSize      = 256             // The number of bytes for the fifth color of a picture.
	identifier     = 'a' | '6'<<8 | '4'<<16 | 'm'<<24
)

// levels has the brightness of the colors black, dark gray, gray, light gray and white.
var levels = [5]int32{0, 68, 108, 149, 255}

// dither has the patterns for a brightness between two colors. Each row has the bits for four pixels. The even rows of a pattern are for
// the first field, and the odd rows are for the second field.
var dither = [size][size]uint8{
	{0b0000, 0b0000, 0b0000, 0b0000, 0b0000, 0b0000, 0b0000, 0b0000},
	{0b1010, 0b0000, 0b0000, 0b0000, 0b1010, 0b0000, 0b0000, 0b0000},
	{0b1010, 0b0000, 0b0000, 0b0101, 0b1010, 0b0000, 0b0000, 0b0101},
	{0b1010, 0b0101, 0b0101, 0b0000, 0b1010, 0b0101, 0b0101, 0b0000},
	{0b1010, 0b0101, 0b0101, 0b1010, 0b1010, 0b0101, 0b0101, 0b1010},
	{0b1010, 0b0101, 0b1111, 0b1010, 0b1010, 0b0101, 0b1111, 0b1010},
	{0b1010, 0b1111, 0b1111, 0b0101, 0b1010, 0b1111, 0b1111, 0b0101},
	{0b1111, 0b1111, 0b1111, 0b0101, 0b1111, 0b1111, 0b1111, 0b0101},
}

func init() {
	register("a64multi", "a64_multi", "Multicolor charset for Commodore 64", 4)
	register("a64multi5", "a64_multi5", "Multicolor charset for Commodore 64, extended with 5th color (colram)", 5)
}

// register adds an encoder.
//
// Parameters:
//   - name, id, longName: the names of the encoder and of the codec.
//   - colors: the number of colors.
func register(name string, id avcodec.ID, longName string, colors int) {
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			ID: id, Name: name, LongName: longName, Type: avcodec.Video, Options: []string{"q", "global_quality", "b"},
		},
		VideoSupport: picture.Formats(avutil.PixelFormatGRAY8),
		New: func(frames *avcodec.Parameters, options *avutil.Options) (avcodec.Encoder, error) {
			return newEncoder(frames, options, id, colors)
		},
	})
}

// encoder collects some pictures and makes one packet from them.
type encoder struct {
	parameters avcodec.Parameters
	levels     []int32
	lifetime   int // The number of pictures that have the same characters.
	book       *elbg.Codebook

	pixels         []int32 // The characters of the pictures. The memory has space for all pictures of a packet.
	count          int     // The number of pictures that wait.
	time, duration int64
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - options: the options. The quality is the number of pictures that have the same characters.
//   - id: the codec.
//   - colors: the number of colors.
func newEncoder(frames *avcodec.Parameters, options *avutil.Options, id avcodec.ID, colors int) (*encoder, error) {
	const usualRate, usualLifetime, mostLifetime = 200000, 4, math.MaxUint8
	random := lfg.New(1)
	e := &encoder{
		parameters: *frames, levels: levels[:colors], lifetime: usualLifetime, book: elbg.New(characters, area, &random),
	}
	if quality := avcodec.ReadQuality(options); quality >= 1 {
		e.lifetime = min(max(quality/avcodec.QualityScale, 1), mostLifetime)
	}
	e.pixels = make([]int32, e.lifetime*cells*area)
	p := &e.parameters
	p.ID, p.Extradata = id, make([]byte, 32)
	binary.BigEndian.PutUint32(p.Extradata, uint32(e.lifetime))
	binary.BigEndian.PutUint32(p.Extradata[16:], 1) // There are two fields.
	if p.Tag == 0 {
		p.Tag = identifier
	}
	if p.BitRate == 0 {
		p.BitRate = int64(options.Int("b", usualRate, 0, math.MaxInt64))
	}
	return e, options.Err()
}

// Parameters implements [avcodec.Encoder].
func (e *encoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode implements [avcodec.Encoder].
func (e *encoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if f != nil {
		if p := e.parameters; f.Width != p.Width || f.Height != p.Height || f.PixelFormat != p.PixelFormat {
			return picture.Unsupported("change of the format of the pictures")
		}
		if e.count == 0 {
			e.time, e.duration = f.PTS, 0
		}
		e.duration += f.Duration
		e.load(f)
		e.count++
	}
	if e.count == 0 || f != nil && e.count < e.lifetime {
		return nil
	}
	packet := avcodec.Packet{PTS: e.time, DTS: e.time, Duration: e.duration, Key: true, Data: e.write()}
	e.count = 0
	return emit(&packet)
}

// load reads the characters of a frame. A wide pixel is the mean value of two pixels.
//
// Parameters:
//   - f: the frame. Only the visible part of the screen is important.
func (e *encoder) load(f *avutil.Frame) {
	pixels := e.pixels[e.count*cells*area:][:cells*area]
	width := min(f.Width, columns*size)
	for y := range min(f.Height, lines*size) {
		row := picture.Row(f, 0, y)
		for x := 0; x < width; x += 2 {
			sum := int32(row[x]) + int32(row[min(x+1, width-1)])
			pixels[(y/size*columns+x/size)*area+y%size*wide+x%size/2] = sum / 2
		}
	}
}

// write returns the packet for the pictures that wait.
func (e *encoder) write() []byte {
	const steps = 50
	width, height := min(e.parameters.Width/size, columns), min(e.parameters.Height/size, lines)
	e.book.Find(e.pixels[:e.count*cells*area], steps)
	out := make([]byte, charsetSize, charsetSize+e.count*(cells+colorSize))
	var isBright [characters]bool
	for i := range isBright {
		isBright[i] = e.render(out[i*size:], e.book.Entries[i*area:][:area])
	}
	for i := range e.count {
		numbers := e.book.Nearest[i*cells:][:cells]
		for y := range height {
			for _, number := range numbers[y*columns:][:width] {
				out = append(out, byte(number))
			}
		}
		if len(e.levels) == len(levels) {
			out = appendColors(out, numbers, &isBright)
		}
	}
	return out
}

// render writes the pixels of a character. A character can have only four of the five colors. The result is true if it has white in
// place of black.
//
// Parameters:
//   - dst: gets the rows for the first field, and after [fieldSize] bytes the rows for the second field.
//   - pixels: the brightness of the pixels. The function can change them.
func (e *encoder) render(dst []byte, pixels []int32) (isBright bool) {
	dark, bright := int32(0), int32(0)
	for _, v := range pixels {
		dark += max(e.levels[1]-v, 0)
		bright += max(v-levels[3], 0)
	}
	if dark > 0 && bright > 0 && len(e.levels) == len(levels) {
		// The smaller error decides which color the character does not have.
		isDark := dark > bright
		for i, v := range pixels {
			if isDark {
				pixels[i] = min(v, levels[3])
			} else {
				pixels[i] = max(v, levels[1])
			}
		}
		if isDark {
			bright = 0
		}
	}
	last := len(e.levels) - 1
	for y := range size {
		for x, v := range pixels[y*wide:][:wide] {
			color := last
			for v < e.levels[color] {
				color--
			}
			next, pattern := min(color+1, last), int32(0)
			if color < last {
				pattern = (v - e.levels[color]) * (size - 1) / (e.levels[next] - e.levels[color])
			}
			for field := range 2 {
				chosen := color
				if dither[pattern][y%4*2+field]>>(wide-1-x)&1 != 0 {
					chosen = next
				}
				dst[field*fieldSize+y] |= byte(3-chosen&3) << (2 * (wide - 1 - x))
			}
		}
	}
	return bright > 0
}

// appendColors adds the bits for the characters that have white. The computer keeps four parts of the screen in one byte.
//
// Parameters:
//   - out: the packet.
//   - numbers: the characters of the picture.
//   - isBright: tells which characters have white.
func appendColors(out []byte, numbers []int32, isBright *[characters]bool) []byte {
	const firstBit = 2
	for i := range colorSize {
		bits := byte(0)
		for part := range 4 {
			if at := part*colorSize + i; at < len(numbers) && isBright[numbers[at]] {
				bits |= 1 << (firstBit + part)
			}
		}
		out = append(out, bits)
	}
	return out
}
