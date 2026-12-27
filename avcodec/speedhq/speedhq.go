// NewTek SpeedHQ video decoder
// Copyright 2017 Steinar H. Gunderson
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

// Ported to Go from libavcodec/speedhqdec.c in FFmpeg 9.1.

// Package speedhq has the decoder for NewTek SpeedHQ, which NDI also uses.
package speedhq

import (
	"encoding/binary"
	"math/bits"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// weights has the weights of the coefficients.
var weights = [64]int32{
	16, 16, 19, 22, 26, 27, 29, 34, 16, 16, 22, 24, 27, 29, 34, 37,
	19, 22, 26, 27, 29, 34, 34, 38, 22, 22, 26, 27, 29, 34, 37, 40,
	22, 26, 27, 29, 32, 35, 40, 48, 26, 27, 29, 32, 35, 40, 48, 58,
	26, 27, 29, 34, 38, 46, 56, 69, 27, 29, 35, 38, 46, 56, 69, 83,
}

// Two symbols of the codes for the coefficients. The other symbols have the distance to the last coefficient in the high bits, and the
// value in the low 8 bits.
const (
	endOfBlock = iota
	escape
)

// books has the codes. The first bit in the stream is the lowest bit of a byte.
type books struct {
	means                   [2]*bitio.VLC // The number of bits in the difference of a mean value, for the brightness and for the colors.
	coefficients            *bitio.VLC
	alphaRuns, alphaChanges *bitio.VLC
}

// makeBooks makes the codes.
var makeBooks = sync.OnceValue(func() *books {
	var b books
	for i, sizes := range [2][]mpegtables.Code{mpegtables.LumaSizeCodes[:], mpegtables.ChromaSizeCodes[:]} {
		b.means[i] = newBook(9, mpegtables.List(sizes), bitio.NewSwappedVLC)
	}
	// The coefficients have the codes of MPEG-2 and some more codes.
	var codes []bitio.Code
	for i, c := range mpegtables.IntraCoefficientCodes {
		symbol := int32(endOfBlock)
		switch {
		case i < mpegtables.CoefficientCount:
			symbol = (int32(mpegtables.CoefficientRuns[i])+1)<<8 | int32(mpegtables.CoefficientLevels[i])
		case i == mpegtables.CoefficientCount:
			symbol = escape
		}
		codes = append(codes, bitio.Code{Bits: uint32(c.Bits), Length: int(c.Length), Symbol: symbol})
	}
	for _, extra := range mpegtables.SpeedHQExtras {
		c := extra.Code
		codes = append(codes, bitio.Code{
			Bits: uint32(bits.Reverse16(c.Bits) >> (16 - c.Length)), Length: int(c.Length), Symbol: int32((extra.Run+1)<<8 | extra.Level),
		})
	}
	b.coefficients = newBook(9, codes, bitio.NewSwappedVLC)

	// The number of equal pixels in the alpha plane: 0, 10xx, or 111xxxxxxx. The code 110 is the end of the block.
	runs := []bitio.Code{{Bits: 0, Length: 1, Symbol: 0}, {Bits: 3, Length: 3, Symbol: -1}}
	for i := range int32(4) {
		runs = append(runs, bitio.Code{Bits: uint32(i)<<2 | 1, Length: 4, Symbol: i + 1})
	}
	for i := range int32(128) {
		runs = append(runs, bitio.Code{Bits: uint32(i)<<3 | 7, Length: 10, Symbol: i})
	}
	b.alphaRuns = newBook(10, runs, bitio.NewLittleVLC)
	// The change of an alpha value: 1s for one, 01sxx for 2 to 5, or 00xxxxxxxx for all values.
	var changes []bitio.Code
	for sign := range int32(2) {
		factor := 1 - 2*sign
		changes = append(changes, bitio.Code{Bits: uint32(sign)<<1 | 1, Length: 2, Symbol: factor})
		for i := range int32(4) {
			changes = append(changes, bitio.Code{Bits: uint32(i<<3|sign<<2) | 2, Length: 5, Symbol: factor * (i + 2)})
		}
	}
	for i := range int32(256) {
		changes = append(changes, bitio.Code{Bits: uint32(i) << 2, Length: 10, Symbol: i})
	}
	b.alphaChanges = newBook(10, changes, bitio.NewLittleVLC)
	return &b
})

// newBook makes a table from constant codes.
//
// Parameters:
//   - size, codes: refer to [bitio.NewVLC].
//   - make: the function for the order of the bits.
func newBook(size int, codes []bitio.Code, make func(size int, codes []bitio.Code) (*bitio.VLC, error)) *bitio.VLC {
	book, err := make(size, codes)
	if err != nil {
		panic(err)
	}
	return book
}

// alphaType tells how the stream has the alpha plane.
type alphaType uint8

const (
	noAlpha alphaType = iota
	runAlpha
	blockAlpha // The alpha plane is the same as the brightness.
)

// layout is the format of the pixels.
type layout struct {
	format         avutil.PixelFormat
	shiftX, shiftY int // The logarithm of the number of columns or rows for one value of a color.
	alpha          alphaType
}

// layouts has the formats for the tags.
var layouts = map[string]layout{
	"SHQ0": {avutil.PixelFormatYUV420P, 1, 1, noAlpha}, "SHQ1": {avutil.PixelFormatYUVA420P, 1, 1, runAlpha},
	"SHQ2": {avutil.PixelFormatYUV422P, 1, 0, noAlpha}, "SHQ3": {avutil.PixelFormatYUVA422P, 1, 0, runAlpha},
	"SHQ4": {avutil.PixelFormatYUV444P, 0, 0, noAlpha}, "SHQ5": {avutil.PixelFormatYUVA444P, 0, 0, runAlpha},
	"SHQ7": {avutil.PixelFormatYUVA422P, 1, 0, blockAlpha}, "SHQ9": {avutil.PixelFormatYUVA444P, 0, 0, blockAlpha},
}

// decoder decodes the pictures. All pictures are independent.
type decoder struct {
	picture.Base
	*books
	layout
	threads picture.Threads
	factors [64]int32
}

func init() {
	picture.Register(avcodec.Descriptor{
		ID: avcodec.SpeedHQ, Name: "speedhq", LongName: "NewTek SpeedHQ", Options: []string{"threads"},
	}, func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
		d := &decoder{Base: picture.NewBase(stream), books: makeBooks(), threads: picture.ReadThreads(options)}
		found := false
		if d.layout, found = layouts[d.Tag()]; !found {
			return nil, picture.Invalid("tag")
		}
		d.Stream.PixelFormat = d.format
		// NDI uses this color space.
		d.Stream.Color.Space, d.Stream.Color.Location = avutil.SpaceBT470BG, avutil.ChromaCenter
		return d, nil
	})
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize  = 4
		sliceCount  = 4
		mostQuality = 99
	)
	data, width, height := packet.Data, d.Stream.Width, d.Stream.Height
	if len(data) < max(headerSize, width*height/256) || width < 8 || width%8 != 0 {
		return nil, picture.Invalid("size of the packet or the picture")
	}
	if data[0] > mostQuality {
		return nil, picture.Invalid("quality")
	}
	second := int(little24(data[1:]))
	if second >= len(data)-3 {
		return nil, picture.Invalid("position of the second field")
	}
	for i, weight := range weights {
		d.factors[i] = weight * int32(100-int(data[0]))
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	// If the two fields are at the same position, the picture is progressive. A slice with an error stays as it is.
	fields := [][]byte{data[headerSize:]}
	if second != headerSize && second != len(data)-headerSize {
		if fields = [][]byte{nil, data[second:]}; second > headerSize {
			fields[0] = data[headerSize:second]
		}
	}
	d.threads.Each(sliceCount*len(fields), func(i int) {
		s := slice{decoder: d, frame: f, field: i / sliceCount, step: len(fields)}
		if part := findSlice(fields[s.field], i%sliceCount); part != nil {
			s.LittleReader = bitio.NewLittleReader(part)
			s.read(i % sliceCount)
		}
	})
	return f, nil
}

// little24 returns a number with 24 bits.
//
// Parameters:
//   - data: the bytes.
func little24(data []byte) uint32 {
	return uint32(binary.LittleEndian.Uint16(data)) | uint32(data[2])<<16
}

// findSlice returns the data of a slice. The result is nil if the sizes of the slices are not correct.
//
// Parameters:
//   - data: the data of a field.
//   - number: the number of the slice.
func findSlice(data []byte, number int) (part []byte) {
	const sizeBytes = 3
	for i := range 4 {
		size := len(data)
		if i < 3 && size >= sizeBytes {
			size = int(little24(data))
		}
		if size < sizeBytes || i < 3 && size > len(data)-sizeBytes {
			return nil
		}
		if i == number {
			part = data[sizeBytes:size]
		}
		data = data[size:]
	}
	return part
}

// slice reads each fourth row of macroblocks of a field.
type slice struct {
	*decoder
	bitio.LittleReader
	frame *avutil.Frame
	field int // The number of the field.
	step  int // The number of fields.
	means [4]int32
	alpha [16]byte // The last row of alpha values.
}

// read reads a slice, up to the first error.
//
// Parameters:
//   - number: the number of the slice.
func (s *slice) read(number int) {
	width := s.frame.Width
	border := width % 16 // Half of a macroblock can be at the right side. If the colors have fewer columns, it comes later.
	if s.shiftX == 0 {
		border = 0
	}
	for y := number * 16 * s.step; y < s.frame.Height; y += 64 * s.step {
		s.reset()
		for x := 0; x < width-border; x += 16 {
			if !s.readMacroblock(x, y) {
				return
			}
		}
	}
	if border == 0 || number != 3 {
		return
	}
	for y := 0; y < s.frame.Height; y += 16 * s.step {
		if s.reset(); !s.readMacroblock(width-border, y) {
			return
		}
	}
}

// reset sets the last values at the start of a row.
func (s *slice) reset() {
	const middle = 1024
	s.means = [4]int32{middle, middle, middle, middle}
	for i := range s.alpha {
		s.alpha[i] = 0xFF
	}
}

// readMacroblock reads a macroblock. It returns false if the data is not correct.
//
// Parameters:
//   - x, y: the position in pixels. The row is that of the first field.
func (s *slice) readMacroblock(x, y int) bool {
	if !s.readBlocks(0, x, y, 0) || !s.readBlocks(0, x, y, 8) {
		return false
	}
	x, colorY := x>>s.shiftX, y>>s.shiftY
	for column := 0; column < 16>>s.shiftX; column += 8 {
		for row := 0; row < 16>>s.shiftY; row += 8 {
			if !s.readBlock(1, x+column, colorY, row) || !s.readBlock(2, x+column, colorY, row) {
				return false
			}
		}
	}
	x <<= s.shiftX
	switch s.layout.alpha {
	case runAlpha:
		return s.readAlpha(x, y, 0) && s.readAlpha(x, y, 8)
	case blockAlpha:
		return s.readBlocks(3, x, y, 0) && s.readBlocks(3, x, y, 8)
	}
	return true
}

// target returns the memory for a block, and the distance between two rows of the field.
//
// Parameters:
//   - plane, x, y: the plane, and the position of the macroblock in it.
//   - row: the first row in the field after the start of the macroblock.
func (s *slice) target(plane, x, y, row int) (dst []byte, stride int) {
	stride = s.frame.Linesize[plane]
	return s.frame.Data[plane][(y+s.field+row*s.step)*stride+x:], stride * s.step
}

// readBlocks reads two blocks, one beside the other. The parameters and the result are the same as for readBlock.
func (s *slice) readBlocks(plane, x, y, row int) bool {
	return s.readBlock(plane, x, y, row) && s.readBlock(plane, x+8, y, row)
}

// readBlock reads a block. It returns false if the data is not correct.
//
// Parameters:
//   - plane, x, y, row: refer to target.
func (s *slice) readBlock(plane, x, y, row int) bool {
	const middle = 2048 // The number 0 in a coefficient without a code.
	book := s.books.means[0]
	if plane == 1 || plane == 2 {
		book = s.books.means[1]
	}
	if size := int(s.VLC(book)); size > 0 {
		// Different from most codecs, the change has the opposite sign.
		change := int32(s.Bits(size))
		if change>>(size-1) == 0 {
			change -= 1<<size - 1
		}
		s.means[plane] -= change
	}
	var block blocks.Block
	block[0] = int16(s.means[plane])
	for i := int32(0); ; {
		symbol := s.VLC(s.coefficients)
		if symbol == endOfBlock {
			break
		}
		if symbol < 0 {
			return false
		}
		run, level := symbol>>8, symbol&0xFF
		if symbol == escape {
			run = int32(s.Bits(6)) + 1
			level = int32(s.Bits(12)) - middle
		} else if s.Flag() {
			level = -level
		}
		if i += run; i > 63 {
			return false
		}
		position := mpegtables.ZigzagOrder[i]
		block[position] = int16(level * s.factors[position] >> 4)
	}
	blocks.Inverse.Best(&block)
	dst, stride := s.target(plane, x, y, row)
	blocks.Write.Best(dst, stride, &block)
	return true
}

// readAlpha reads the alpha values of 16x8 pixels. It returns false if the data is not correct.
//
// Parameters:
//   - x, y, row: refer to target.
func (s *slice) readAlpha(x, y, row int) bool {
	var changes [128]byte
	for i := 0; ; i++ {
		run := int(s.VLC(s.alphaRuns))
		if run < 0 {
			break
		}
		if i += run; i >= len(changes) {
			return false
		}
		changes[i] = byte(s.VLC(s.alphaChanges))
	}
	dst, stride := s.target(3, x, y, row)
	for y := range 8 {
		for x, change := range changes[16*y:][:16] {
			s.alpha[x] -= change
		}
		copy(dst[y*stride:][:16], s.alpha[:])
	}
	return true
}
