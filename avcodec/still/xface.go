// X-Face pictures
// Copyright (c) 1990 James Ashton - Sydney University
// Copyright (c) 2012 Stefano Sabatini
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

// Ported to Go from libavcodec/xfacedec.c and libavcodec/xface.c in FFmpeg 9.1.

package still

import (
	"math/big"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "xface", LongName: "X-face image"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &faceReader{Base: picture.NewBase(stream)}
			if s := &d.Stream; s.Width != 0 && s.Width != faceSize || s.Height != 0 && s.Height != faceSize || (s.Width == 0) != (s.Height == 0) {
				return nil, picture.Invalid("size of the picture")
			}
			d.Stream.Width, d.Stream.Height, d.Stream.PixelFormat = faceSize, faceSize, avutil.PixelFormatMONOWHITE
			return d, nil
		})
}

const (
	faceSize      = 48  // The number of rows and of columns.
	faceBlock     = 16  // The size of a block.
	faceMostChars = 666 // The largest number of characters.

	// The digits of the number are the visible characters.
	faceFirstDigit = '!'
	faceLastDigit  = '~'
)

// faceReader decodes the small pictures in the header of an e-mail.
type faceReader struct{ picture.Base }

// faceBitmap has a byte for each pixel. A black pixel is 1.
type faceBitmap [faceSize * faceSize]byte

// faceNumber is the compressed picture: one large number. The low 8 bits select a symbol. The number then becomes smaller by the
// information that the symbol has.
type faceNumber struct{ big.Int }

// faceRange has the values of the low 8 bits that select a symbol.
type faceRange struct{ count, first uint8 }

// faceKinds gives the ranges for black, mixed and white blocks. The index is the number of times that the decoder divided the block.
var faceKinds = [4][3]faceRange{
	{{1, 255}, {251, 0}, {4, 251}},
	{{1, 255}, {200, 0}, {55, 200}},
	{{33, 223}, {159, 0}, {64, 159}},
	{{131, 0}, {0, 0}, {125, 131}},
}

// faceSquares gives the ranges for the pixels in a square of 2 rows and 2 columns. The bits of the index are the pixels.
var faceSquares = [16]faceRange{
	{0, 0}, {38, 0}, {38, 38}, {13, 152}, {38, 76}, {13, 165}, {13, 178}, {6, 230},
	{38, 114}, {13, 191}, {13, 204}, {6, 236}, {13, 217}, {6, 242}, {5, 248}, {3, 253},
}

// symbol reads a symbol.
//
// Parameters:
//   - ranges: the range for each symbol. They contain all values from 0 to 255.
func (n *faceNumber) symbol(ranges []faceRange) int {
	low := uint8(0)
	if bits := n.Bits(); len(bits) > 0 {
		low = uint8(bits[0])
	}
	n.Rsh(&n.Int, 8)
	i := 0
	for low < ranges[i].first || int(low) >= int(ranges[i].first)+int(ranges[i].count) {
		i++
	}
	n.Mul(&n.Int, big.NewInt(int64(ranges[i].count)))
	n.Add(&n.Int, big.NewInt(int64(low-ranges[i].first)))
	return i
}

// block reads a block.
//
// Parameters:
//   - bitmap: the picture, starting with the first pixel of the block.
//   - size: the number of rows and columns.
//   - level: the number of times that the decoder divided the block.
func (n *faceNumber) block(bitmap []byte, size, level int) {
	const black, mixed = 0, 1
	switch n.symbol(faceKinds[level][:]) {
	case black:
		n.squares(bitmap, size)
	case mixed:
		size /= 2
		for i := range 4 {
			n.block(bitmap[i&1*size+i>>1*size*faceSize:], size, level+1)
		}
	}
}

// squares reads the pixels of a block that is not white.
//
// Parameters:
//   - bitmap: the picture, starting with the first pixel of the block.
//   - size: the number of rows and columns.
func (n *faceNumber) squares(bitmap []byte, size int) {
	if size > 2 {
		size /= 2
		for i := range 4 {
			n.squares(bitmap[i&1*size+i>>1*size*faceSize:], size)
		}
		return
	}
	pixels := n.symbol(faceSquares[:])
	for i := range 4 {
		bitmap[i&1+i>>1*faceSize] = byte(pixels >> i & 1)
	}
}

// ReadPicture implements [picture.Reader].
func (d *faceReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	var number faceNumber
	digits, base := 0, big.NewInt(faceLastDigit-faceFirstDigit+1)
	for _, c := range packet.Data {
		if c == 0 || digits == faceMostChars {
			break
		}
		if c < faceFirstDigit || c > faceLastDigit {
			continue
		}
		digits++
		number.Mul(&number.Int, base)
		number.Add(&number.Int, big.NewInt(int64(c-faceFirstDigit)))
	}
	var bitmap faceBitmap
	for i := range 9 {
		number.block(bitmap[i%3*faceBlock+i/3*faceBlock*faceSize:], faceBlock, 0)
	}
	bitmap.predict()
	for y := range faceSize {
		row := picture.Row(f, 0, y)
		for x := range faceSize {
			row[x/8] |= bitmap[y*faceSize+x] << (7 - x%8)
		}
	}
	return f, nil
}

// predict changes the difference of each pixel to its value.
func (b *faceBitmap) predict() {
	for i := range b {
		b[i] ^= b.prediction(i%faceSize, i/faceSize)
	}
}

// unpredict changes the value of each pixel to its difference. It starts with the last pixel, because a prediction uses the values of the
// pixels before it.
func (b *faceBitmap) unpredict() {
	for i := len(b) - 1; i >= 0; i-- {
		b[i] ^= b.prediction(i%faceSize, i/faceSize)
	}
}

// prediction gets a pixel from the 12 pixels before it: two in the same row, and five in each of the two rows above it.
//
// Parameters:
//   - x, y: the position of the pixel.
func (b *faceBitmap) prediction(x, y int) byte {
	pixels := 0
	for column := x - 2; column <= x+2; column++ {
		for row := y - 2; row <= y; row++ {
			// As in FFmpeg, the first row and the first column have no effect.
			if column > 0 && column <= faceSize && row > 0 && (column < x || row < y) {
				pixels = pixels<<1 | int(b[row*faceSize+column])
			}
		}
	}
	kind := 3
	switch x {
	case 1, 2:
		kind = x - 1
	case faceSize - 1:
		kind = 2
	}
	table := facePredictions[kind][2]
	if y == 1 || y == 2 {
		table = facePredictions[kind][y-1]
	}
	return table[pixels>>3] >> (7 - pixels&7) & 1
}

// facePredictions has one bit for each combination of the pixels before a pixel. The first index is the column. The second index is the
// row: the second row, the third row, and all other rows.
var facePredictions = [4][3]string{
	{ // This is for the first visible column.
		"\x00",
		"\x17",
		"\x04\x00\x01\x01\x43\x2E\xFF\x3F",
	},
	{ // This is for the second visible column.
		"\x40",
		"\x01\x13\x03\x7F",
		"\x00\x00\x00\x00\x50\x00\xF3\x5F\x84\x04\x17\x9F\x04\x23\x05\xFF\x00\x00\x00\x02\x03\x03\x33\xD7\x05\x03\x5F\x3F\x17\x33\xFF\xFF" +
			"\x00\x80\x02\x04\x12\x00\x11\x57\x05\x25\x05\x03\x35\xBF\x9F\xFF\x07\x6F\x20\x40\x17\x06\xFA\xE8\x01\x07\x1F\x9F\x1F\xFF\xFF\xFF",
	},
	{ // This is for the last column.
		"\x10",
		"\x01\x01\x01\x1F\x03\x1F\x3F\xFF",
		"\x00\x0F\x00\x09\x00\x0D\x00\x0D\x00\x0F\x00\x4E\xE4\x0D\x10\x0F\x00\x0F\x44\x4F\x00\x1E\x0F\x0F\xAE\xAF\x45\x7F\xEF\xFF\x0F\xFF" +
			"\x00\x09\x01\x11\x00\x01\x1C\xDD\x00\x15\x00\xFF\x00\x10\x00\xFD\x00\x0F\x4F\x5F\x3D\xFF\xFF\xFF\x4F\xFF\x1C\xFF\xDF\xFF\x8F\xFF" +
			"\x00\x0D\x00\x00\x00\x15\x01\x07\x00\x01\x02\x1F\x01\x11\x05\x7F\x00\x1F\x41\x57\x1F\xFF\x05\x77\x0D\x5F\x4D\xFF\x4F\xFF\x0F\xFF" +
			"\x00\x00\x02\x05\x00\x11\x05\x7D\x10\x15\x2F\xFF\x40\x50\x0D\xFD\x04\x0F\x07\x1F\x07\x7F\x0F\xBF\x0D\x7F\x0F\xFF\x4D\x7D\x0F\xFF",
	},
	{ // This is for all other columns.
		"\x50",
		"\x37\x73\x00\x19\x57\x7F\xF5\xFB\x70\x33\xF0\xF9\x7F\xFF\xFF\xFF",
		"\x00\x00\x01\x01\x00\x00\xE3\xDF\x05\x17\x05\x0F\x00\x1B\x0F\xDF\x00\x04\x00\x00\x0D\x0F\x03\x7F\x00\x00\x00\x01\x00\x1D\x45\x2F" +
			"\x00\x00\x00\x0D\x00\x0A\xFF\xFF\x00\x04\x00\x05\x01\x3F\xCF\xFF\x10\x01\x80\xC9\x0F\x0F\xFF\xFF\x00\x00\x00\x00\x1B\x1F\xFF\xFF" +
			"\x4F\x54\x07\x1F\x57\x47\xD7\x3D\xFF\xFF\x5F\x1F\x7F\xFF\x7F\x7F\x05\x0F\x01\x0F\x0F\x5F\x9B\xDF\x7F\xFF\x5F\x1D\x5F\xFF\x0F\x1F" +
			"\x0F\x5F\x03\x1F\x4F\x5F\xF7\x7F\x7F\xFF\x0D\x0F\xFB\xFF\xF7\xBF\x0F\x4F\xD7\x3F\x4F\x7F\xFF\xFF\x67\xBF\x56\x25\x1F\x7F\x9F\xFF" +
			"\x00\x00\x00\x05\x5F\x7F\x01\xDF\x14\x00\x05\x0F\x07\xA2\x09\x0F\x00\x00\x00\x00\x0F\x5F\x18\xD7\x94\x71\x00\x05\x1F\xB7\x0C\x07" +
			"\x0F\x0F\x00\x0F\x0F\x1F\x84\x8F\x05\x15\x05\x0F\x4F\xFF\x87\xDF\x05\x01\x10\x00\x0F\x0F\x00\x08\x05\x04\x04\x01\x4F\xFF\x9F\x8F" +
			"\x4A\x40\x5F\x5F\xFF\xFE\xDF\xFF\x7F\xF7\xFF\x7F\xFF\xFF\x7B\xFF\x0F\xFD\xD7\x5F\x4F\x7F\x7F\xDF\xFF\xFF\xFF\xFF\xFF\x77\xDF\x7F" +
			"\x4F\xEF\xFF\xFF\x77\xFF\xFF\xFF\x6F\xFF\x0F\x4F\xFF\xFF\x9D\xFF\x0F\xEF\xFF\xDF\x6F\xFF\xFF\xFF\x4F\xFF\xCD\x0F\x4F\xFF\xFF\xDF" +
			"\x00\x00\x00\x0B\x05\x02\x02\x0F\x04\x00\x00\x0C\x01\x06\x00\x0F\x20\x03\x00\x00\x05\x0F\x40\x08\x00\x00\x00\x01\x00\x01\x0C\x0F" +
			"\x01\x00\x80\x00\x00\x00\x80\x00\x00\x14\x01\x05\x01\x15\xAF\x0F\x00\x01\x10\x00\x08\x00\x46\x0C\x20\x00\x88\x00\x0F\x15\xFF\xDF" +
			"\x02\x00\x00\x0F\x7F\x5F\xDB\xFF\x4F\x3E\x05\x0F\x7F\xF7\x95\x4F\x0D\x0F\x01\x0F\x4F\x5F\x9F\xDF\x25\x0E\x0D\x0D\x4F\x7F\x8F\x0F" +
			"\x0F\xFA\x04\x4F\x4F\xFF\xF7\x77\x47\xED\x05\x0F\xFF\xFF\xDF\xFF\x4F\x6F\xD8\x5F\x0F\x7F\xDF\x5F\x07\x0F\x94\x0D\x1F\xFF\xFF\xFF" +
			"\x00\x02\x00\x03\x46\x57\x01\x0D\x01\x08\x01\x0F\x47\x6C\x0D\x0F\x02\x00\x00\x00\x0B\x4F\x00\x08\x05\x00\x95\x01\x0F\x7F\x0C\x0F" +
			"\x01\x0E\x00\x00\x0F\x41\x00\x00\x04\x24\x0D\x0F\x0F\x7F\xCF\xDF\x00\x00\x00\x00\x04\x40\x00\x00\x06\x26\xCF\x05\xCF\x7F\xDF\xDF" +
			"\x00\x00\x17\x5F\xFF\xFD\xFF\xFF\x46\x09\x4F\x5F\x7F\xFD\xDF\xFF\x0A\x88\xA7\x7F\x7F\xFF\xFF\xFF\x0F\x04\xDF\x7F\x4F\xFF\x9F\xFF" +
			"\x0E\xE6\xDF\xFF\x7F\xFF\xFF\xFF\x0F\xEC\x8F\x4F\x7F\xFF\xDF\xFF\x0F\xCF\xDF\xFF\x6F\x7F\xFF\xFF\x03\x0C\x9D\x0F\x7F\xFF\xFF\xFF",
	},
}
