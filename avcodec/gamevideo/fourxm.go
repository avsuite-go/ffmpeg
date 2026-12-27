// 4X Movie video decoder
// Copyright (c) 2003 Michael Niedermayer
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

// Ported to Go from libavcodec/4xm.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegtables"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// movieParts is the largest number of pictures that the stream sends in parts at the same time.
const movieParts = 100

// movie decodes the format of the 4X Movie files. A pixel has 16 bits.
type movie struct {
	picture.Base
	pixels  []uint16 // The memory for the next picture. It has the picture before the last one, and some blocks keep their pixels.
	last    []uint16
	version uint32
	vectors [256]int // The distances for the bytes with vectors.
	types   *[4]*bitio.VLC
	parts   [movieParts]moviePart

	blockTypes bitio.Reader // The types of the blocks.
	bytes      bitio.Bytes  // The vectors.
	words      bitio.Bytes  // The colors.
}

// moviePart has the parts of a picture that is not complete.
type moviePart struct {
	id   int32
	data []byte
}

// movieCodes returns the codes for the block types, for the versions after 1 and for the version 1.
var movieCodes = sync.OnceValue(func() (all [2][4]*bitio.VLC) {
	for i := range all {
		for shape := range all[i] {
			var codes []bitio.Code
			for symbol, c := range movieTypes[i][shape] {
				codes = append(codes, bitio.Code{Bits: uint32(c[0]), Length: int(c[1]), Symbol: int32(symbol)})
			}
			all[i][shape] = bitio.MustVLC(5, codes)
		}
	}
	return all
})

func init() { register("4xm", "4xm", "4X Movie", 0, 0, newMovie) }

// newMovie starts the decoder for 4X Movie.
//
// Parameters:
//   - stream: the parameters of the stream.
func newMovie(stream *avcodec.Parameters) (picture.Reader, error) {
	if len(stream.Extradata) != 4 {
		return nil, picture.Invalid("size of the header")
	}
	if stream.Width%16 != 0 || stream.Height%16 != 0 {
		return nil, picture.Unsupported("picture size")
	}
	d := &movie{Base: picture.NewBase(stream), version: binary.LittleEndian.Uint32(stream.Extradata) >> 16}
	d.pixels, d.last = make([]uint16, stream.Width*stream.Height), make([]uint16, stream.Width*stream.Height)
	if d.Stream.PixelFormat = avutil.PixelFormatBGR555LE; d.version > 2 {
		d.Stream.PixelFormat = avutil.PixelFormatRGB565LE
	}
	codes := movieCodes()
	if d.types = &codes[0]; d.version <= 1 {
		d.types = &codes[1]
	}
	for i, v := range movieVectors {
		if d.vectors[i] = int(v[0]) + int(v[1])*stream.Width; d.version <= 1 {
			d.vectors[i] = i&15 - 8 + (i>>4-8)*stream.Width
		}
	}
	return d, nil
}

// ReadPicture implements [picture.Reader].
func (d *movie) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 12 // The type and the size of the chunk, and a size that the decoder does not need.
		partSize   = 20
	)
	data := packet.Data
	if len(data) < partSize || uint64(len(data)) < uint64(binary.LittleEndian.Uint32(data[4:])+8) {
		return nil, picture.Invalid("size of the packet")
	}
	kind, body := string(data[:4]), data[headerSize:]
	if kind == "cfrm" {
		complete, err := d.addPart(data)
		if complete == nil {
			return nil, err
		}
		kind, body = "pfrm", complete
	}
	isCorrect, isKey := false, false
	switch kind {
	case "ifr2":
		isKey, isCorrect = true, d.readColors(data[8:])
	case "ifrm":
		isKey, isCorrect = true, d.readCoefficients(body)
	case "pfrm", "pfr2":
		isCorrect = d.readChanges(body, data)
	}
	if !isCorrect {
		return nil, picture.Invalid("data of the picture")
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	if f.Key, f.Picture = isKey, avutil.PictureP; isKey {
		f.Picture = avutil.PictureI
	}
	for y := range f.Height {
		copy(picture.Row(f, 0, y), avutil.Bytes(d.pixels[y*f.Width:][:f.Width]))
	}
	d.pixels, d.last = d.last, d.pixels
	return f, nil
}

// addPart adds a part of a picture. If the picture is complete, the function returns its data.
//
// Parameters:
//   - packet: the packet with the part.
func (d *movie) addPart(packet []byte) ([]byte, error) {
	if d.version <= 1 {
		return nil, picture.Invalid("type of the picture")
	}
	id, size := int32(binary.LittleEndian.Uint32(packet[12:])), int32(binary.LittleEndian.Uint32(packet[16:]))
	if size < 0 {
		return nil, picture.Invalid("size of the picture")
	}
	var part *moviePart
	for i := range d.parts {
		if p := &d.parts[i]; p.id == id {
			part = p
			break
		} else if len(p.data) == 0 {
			part = p
		}
	}
	if part == nil {
		return nil, picture.Invalid("number of incomplete pictures")
	}
	part.id = id
	if part.data = append(part.data, packet[20:]...); len(part.data) < int(size) {
		return nil, nil
	}
	data := part.data
	*part = moviePart{}
	return data, nil
}

// readChanges reads a picture that depends on the last picture. It returns false if the data is not correct.
//
// Parameters:
//   - data: the data of the picture.
//   - packet: the packet, which has the sizes for the version 1.
func (d *movie) readChanges(data, packet []byte) bool {
	const headerSize = 20
	var types, words, vectors int
	if d.version > 1 {
		if len(data) < headerSize {
			return false
		}
		types = int(binary.LittleEndian.Uint32(data[8:]))
		words = int(binary.LittleEndian.Uint32(data[12:]))
		vectors = int(binary.LittleEndian.Uint32(data[16:]))
		data = data[headerSize:]
	} else {
		types, words = int(binary.LittleEndian.Uint16(packet[8:])), int(binary.LittleEndian.Uint16(packet[10:]))
		vectors = max(len(data)-types-words, 0)
	}
	if types+words+vectors > len(data) {
		return false
	}
	d.blockTypes = bitio.NewReader(losslessvideo.SwapWords(nil, data[:types]))
	d.words, d.bytes = bitio.NewBytes(data[types:]), bitio.NewBytes(data[types+words:])
	for y := 0; y < d.Stream.Height; y += 8 {
		for x := 0; x < d.Stream.Width; x += 8 {
			if !d.readBlock(y*d.Stream.Width+x, 3, 3) {
				return false
			}
		}
	}
	return true
}

// movieShapes gives the shape for the logarithms of the height and of the width.
var movieShapes = [4][4]uint8{{0, 3, 1, 1}, {3, 0, 0, 0}, {2, 0, 0, 0}, {2, 0, 0, 0}}

// readBlock reads a block, which can have smaller blocks. It returns false if the data is not correct.
//
// Parameters:
//   - at: the position of the first pixel.
//   - width, height: the logarithms of the size.
func (d *movie) readBlock(at, width, height int) bool {
	const (
		copied     = 0
		twoRows    = 1 // The block has two blocks, one below the other.
		twoColumns = 2
		unchanged  = 3
		changed    = 4 // A copy, and a color that the decoder adds.
		filled     = 5
		twoPixels  = 6
	)
	stride := d.Stream.Width
	if d.blockTypes.Left() < 1 {
		return false
	}
	vector, color, isCopy := 0, uint16(0), true
	switch kind := d.blockTypes.VLC(d.types[movieShapes[height][width]]); kind {
	case twoRows:
		height--
		return d.readBlock(at, width, height) && d.readBlock(at+stride<<height, width, height)
	case twoColumns:
		width--
		return d.readBlock(at, width, height) && d.readBlock(at+1<<width, width, height)
	case twoPixels:
		if d.words.Left() < 4 {
			return false
		}
		next := at + 1
		if width == 0 {
			next = at + stride
		}
		d.pixels[at] = d.words.Little16()
		d.pixels[next] = d.words.Little16()
		return true
	case unchanged:
		if d.version >= 2 {
			return true
		}
	case copied, changed:
		if d.bytes.Left() < 1 {
			return false
		}
		vector = d.vectors[d.bytes.Byte()]
		if kind == copied {
			break
		}
		fallthrough
	case filled:
		if d.words.Left() < 2 {
			return false
		}
		color, isCopy = d.words.Little16(), kind != filled
	}
	columns, rows := 1<<width, 1<<height
	from := at + vector
	if from < 0 || from > stride*(d.Stream.Height-rows+1)-columns {
		return false
	}
	for y := range rows {
		dst := d.pixels[at+y*stride:][:columns]
		if !isCopy {
			for x := range dst {
				dst[x] = color
			}
			continue
		}
		src := d.last[from+y*stride:][:columns]
		if color == 0 {
			copy(dst, src)
			continue
		}
		if columns == 1 {
			dst[0] = src[0] + color
			continue
		}
		// The C version adds two pixels at the same time. Thus the carry of the first pixel goes into the second pixel.
		for x := 0; x < columns; x += 2 {
			sum := uint32(src[x]) + uint32(color)
			dst[x], dst[x+1] = uint16(sum), src[x+1]+color+uint16(sum>>16)
		}
	}
	return true
}

// mixColors returns the color that has 2 parts of the first color and 1 part of the second color.
//
// Parameters:
//   - a, b: the colors.
func mixColors(a, b uint16) uint16 {
	blue := 2*(a&0x1F) + b&0x1F
	green := (2*(a&0x3E0) + b&0x3E0) >> 5
	red := 2*(a>>10) + b>>10
	return red/3<<10 + green/3<<5 + blue/3
}

// readColors reads a picture that has blocks with 4 colors. A block has 16x16 pixels. The function returns false if the data is too short.
//
// Parameters:
//   - data: the data of the picture.
func (d *movie) readColors(data []byte) bool {
	const blockBytes = 8
	width, height := d.Stream.Width, d.Stream.Height
	if len(data) < width/16*(height/16)*blockBytes {
		return false
	}
	r := bitio.NewBytes(data)
	for y := 0; y < height; y += 16 {
		for x := 0; x < width; x += 16 {
			a, b := r.Little16(), r.Little16()
			colors := [4]uint16{a, b, mixColors(a, b), mixColors(b, a)}
			indexes := r.Little32()
			for row := range 16 {
				dst := d.pixels[(y+row)*width+x:][:16]
				for i := range dst {
					dst[i] = colors[indexes>>(2*(i/4)+8*(row/4))&3]
				}
			}
		}
	}
	return true
}

// readCodes reads the frequencies of the symbols and makes the Huffman code. The result is nil if the data is not correct.
//
// Parameters:
//   - r: the data. After the call, its position is after the frequencies.
func (d *movie) readCodes(r *bitio.Bytes) *bitio.VLC {
	const (
		symbols = 257 // The last symbol is the end of the picture.
		most    = 1 << 16
	)
	var frequencies, parents [2 * symbols]int
	var isSecond [2 * symbols]bool
	if r.Left() < 2 {
		return nil
	}
	for start, end := int(r.Byte()), int(r.Byte()); ; end = int(r.Byte()) {
		if r.Left() < max(end-start+1, 0)+1 {
			return nil
		}
		for i := start; i <= end; i++ {
			frequencies[i] = int(r.Byte())
		}
		if start = int(r.Byte()); start == 0 {
			break
		}
	}
	frequencies[symbols-1] = 1
	if skip := -r.Position() & 3; skip > r.Left() {
		return nil
	} else {
		r.Skip(skip)
	}
	// The algorithm connects the two nodes with the smallest frequencies until there is one node.
	for node := symbols; node < 512; node++ {
		first, second := most, most
		var a, b int
		for i, frequency := range frequencies[:node] {
			switch {
			case frequency == 0 || frequency >= second:
			case frequency < first:
				first, second, a, b = frequency, first, i, a
			default:
				second, b = frequency, i
			}
		}
		if second == most {
			break
		}
		frequencies[node] = first + second
		parents[a], parents[b], isSecond[b] = node, node, true
		frequencies[a], frequencies[b] = 0, 0
	}
	var codes []bitio.Code
	for symbol := range symbols {
		c := bitio.Code{Symbol: int32(symbol)}
		for node := symbol; parents[node] != 0; node = parents[node] {
			if isSecond[node] {
				c.Bits |= 1 << c.Length
			}
			c.Length++
		}
		if c.Length > 0 {
			codes = append(codes, c)
		}
	}
	codesTable, err := bitio.NewVLC(9, codes)
	if err != nil {
		return nil
	}
	return codesTable
}

// movieReader reads the coefficients of a picture.
type movieReader struct {
	prefixes bitio.Reader // The codes with the runs and the sizes of the coefficients.
	values   bitio.Reader // The coefficients.
	codes    *bitio.VLC
	last     int32 // The last first coefficient.
}

// readCoefficients reads a picture with coefficients. It returns false if the data is not correct.
//
// Parameters:
//   - data: the data of the picture.
func (d *movie) readCoefficients(data []byte) bool {
	const (
		headerSize = 12
		mostBytes  = 1 << 26
	)
	size := int(binary.LittleEndian.Uint32(data))
	if size > mostBytes || len(data) < size+headerSize {
		return false
	}
	prefixes := binary.LittleEndian.Uint32(data[size+4:]) * 4
	if uint32(size)+headerSize+prefixes != uint32(len(data)) || prefixes > mostBytes {
		return false
	}
	rest := bitio.NewBytes(data[size+headerSize:])
	r := movieReader{codes: d.readCodes(&rest), values: bitio.NewReader(data[4:][:size])}
	if r.codes == nil {
		return false
	}
	r.prefixes = bitio.NewReader(losslessvideo.SwapWords(nil, rest.Rest()))
	for y := 0; y < d.Stream.Height; y += 16 {
		for x := 0; x < d.Stream.Width; x += 16 {
			var blocks [6][64]int16
			for i := range blocks {
				if !r.readBlock(&blocks[i]) {
					return false
				}
			}
			d.putBlocks(d.pixels[y*d.Stream.Width+x:], &blocks)
		}
	}
	return true
}

// value reads a coefficient with a number of bits. If the first bit is 0, the coefficient is negative.
//
// Parameters:
//   - size: the number of bits.
func (r *movieReader) value(size int32) int32 {
	v := int32(r.values.Bits(int(size)))
	if v>>(size-1) == 0 {
		v -= 1<<size - 1
	}
	return v
}

// readBlock reads the coefficients of a block. It returns false if the data is not correct.
//
// Parameters:
//   - block: the block. All coefficients are 0.
func (r *movieReader) readBlock(block *[64]int16) bool {
	const longRun = 0xF0
	if r.prefixes.Left() < 2 {
		return false
	}
	v := r.prefixes.VLC(r.codes)
	if v>>4 != 0 {
		return false
	}
	if v != 0 {
		v = r.value(v)
	}
	r.last += v * movieFactors[0]
	block[0] = int16(r.last)
	for i := int32(1); i < 64; i++ {
		code := r.prefixes.VLC(r.codes)
		if code == 0 {
			break
		}
		if code == longRun {
			i += 15
			continue
		}
		size := code & 15
		if size == 0 {
			return false
		}
		level := r.value(size)
		if i += code >> 4; i >= 64 {
			break
		}
		position := mpegtables.ZigzagOrder[i]
		block[position] = int16(level * movieFactors[position])
	}
	return true
}

// putBlocks transforms the blocks and calculates the colors of 16x16 pixels.
//
// Parameters:
//   - dst: the pixels.
//   - blocks: four blocks for the brightness and two blocks for the colors.
func (d *movie) putBlocks(dst []uint16, blocks *[6][64]int16) {
	const middle = 0x80 * 64
	for i := range blocks {
		if i < 4 {
			blocks[i][0] += middle
		}
		transformMovie(&blocks[i])
	}
	for y := range 16 {
		row := dst[y*d.Stream.Width:][:16]
		for x := range row {
			blue, red := int32(blocks[4][y/2*8+x/2]), int32(blocks[5][y/2*8+x/2])
			green := (blue + red) >> 1
			v := int32(blocks[y/8*2+x/8][y%8*8+x%8])
			row[x] = uint16((v+2*blue)>>3 + (v-green)&0xFC<<3 + (v+red)&0xF8<<8)
		}
	}
}

// transformMovie does the inverse cosine transform.
//
// Parameters:
//   - block: the coefficients, and then the result.
func transformMovie(block *[64]int16) {
	const finalShift = 6
	var temp [64]int32
	for i := range 8 {
		b := (*[57]int16)(block[i:])
		t := (*[57]int32)(temp[i:])
		if b[8]|b[16]|b[24]|b[32]|b[40]|b[48]|b[56] == 0 {
			v := int32(b[0])
			t[0], t[8], t[16], t[24], t[32], t[40], t[48], t[56] = v, v, v, v, v, v, v, v
			continue
		}
		t[0], t[8], t[16], t[24], t[32], t[40], t[48], t[56] = transformMovieRow(int32(b[0]), int32(b[8]), int32(b[16]), int32(b[24]),
			int32(b[32]), int32(b[40]), int32(b[48]), int32(b[56]))
	}
	for i := 0; i < 64; i += 8 {
		t, b := (*[8]int32)(temp[i:]), (*[8]int16)(block[i:])
		t[0], t[1], t[2], t[3], t[4], t[5], t[6], t[7] = transformMovieRow(t[0], t[1], t[2], t[3], t[4], t[5], t[6], t[7])
		for j, v := range t {
			b[j] = int16(v >> finalShift)
		}
	}
}

// transformMovieRow does the transform for one row or column.
//
// Parameters:
//   - s0 to s7: the coefficients.
func transformMovieRow(s0, s1, s2, s3, s4, s5, s6, s7 int32) (d0, d1, d2, d3, d4, d5, d6, d7 int32) {
	const (
		scale = 16
		c1    = 70936 // 1.082392200
		c2    = 92682 // 1.414213562
		c3    = 121095
		c4    = 171254
	)
	// The even part.
	a0, a1 := s0+s4, s0-s4
	a3 := s2 + s6
	a2 := (s2-s6)*c2>>scale - a3
	e0, e3 := a0+a3, a0-a3
	e1, e2 := a1+a2, a1-a2
	// The odd part.
	z13, z10 := s5+s3, s5-s3
	z11, z12 := s1+s7, s1-s7
	z5 := (z10 + z12) * c3 >> scale
	o7 := z11 + z13
	o6 := z10*-c4>>scale + z5 - o7
	o5 := (z11-z13)*c2>>scale - o6
	o4 := z12*c1>>scale - z5 + o5
	return e0 + o7, e1 + o6, e2 + o5, e3 - o4, e3 + o4, e2 - o5, e1 - o6, e0 - o7
}

// movieVectors has the vectors of the versions 2 and later.
var movieVectors = [256][2]int8{
	{0, 0}, {0, -1}, {-1, 0}, {1, 0}, {0, 1}, {-1, -1}, {1, -1}, {-1, 1},
	{1, 1}, {0, -2}, {-2, 0}, {2, 0}, {0, 2}, {-1, -2}, {1, -2}, {-2, -1},
	{2, -1}, {-2, 1}, {2, 1}, {-1, 2}, {1, 2}, {-2, -2}, {2, -2}, {-2, 2},
	{2, 2}, {0, -3}, {-3, 0}, {3, 0}, {0, 3}, {-1, -3}, {1, -3}, {-3, -1},
	{3, -1}, {-3, 1}, {3, 1}, {-1, 3}, {1, 3}, {-2, -3}, {2, -3}, {-3, -2},
	{3, -2}, {-3, 2}, {3, 2}, {-2, 3}, {2, 3}, {0, -4}, {-4, 0}, {4, 0},
	{0, 4}, {-1, -4}, {1, -4}, {-4, -1}, {4, -1}, {4, 1}, {-1, 4}, {1, 4},
	{-3, -3}, {-3, 3}, {3, 3}, {-2, -4}, {-4, -2}, {4, -2}, {-4, 2}, {-2, 4},
	{2, 4}, {-3, -4}, {3, -4}, {4, -3}, {-5, 0}, {-4, 3}, {-3, 4}, {3, 4},
	{-1, -5}, {-5, -1}, {-5, 1}, {-1, 5}, {-2, -5}, {2, -5}, {5, -2}, {5, 2},
	{-4, -4}, {-4, 4}, {-3, -5}, {-5, -3}, {-5, 3}, {3, 5}, {-6, 0}, {0, 6},
	{-6, -1}, {-6, 1}, {1, 6}, {2, -6}, {-6, 2}, {2, 6}, {-5, -4}, {5, 4},
	{4, 5}, {-6, -3}, {6, 3}, {-7, 0}, {-1, -7}, {5, -5}, {-7, 1}, {-1, 7},
	{4, -6}, {6, 4}, {-2, -7}, {-7, 2}, {-3, -7}, {7, -3}, {3, 7}, {6, -5},
	{0, -8}, {-1, -8}, {-7, -4}, {-8, 1}, {4, 7}, {2, -8}, {-2, 8}, {6, 6},
	{-8, 3}, {5, -7}, {-5, 7}, {8, -4}, {0, -9}, {-9, -1}, {1, 9}, {7, -6},
	{-7, 6}, {-5, -8}, {-5, 8}, {-9, 3}, {9, -4}, {7, -7}, {8, -6}, {6, 8},
	{10, 1}, {-10, 2}, {9, -5}, {10, -3}, {-8, -7}, {-10, -4}, {6, -9}, {-11, 0},
	{11, 1}, {-11, -2}, {-2, 11}, {7, -9}, {-7, 9}, {10, 6}, {-4, 11}, {8, -9},
	{8, 9}, {5, 11}, {7, -10}, {12, -3}, {11, 6}, {-9, -9}, {8, 10}, {5, 12},
	{-11, 7}, {13, 2}, {6, -12}, {10, 9}, {-11, 8}, {-7, 12}, {0, 14}, {14, -2},
	{-9, 11}, {-6, 13}, {-14, -4}, {-5, -14}, {5, 14}, {-15, -1}, {-14, -6}, {3, -15},
	{11, -11}, {-7, 14}, {-5, 15}, {8, -14}, {15, 6}, {3, 16}, {7, -15}, {-16, 5},
	{0, 17}, {-16, -6}, {-10, 14}, {-16, 7}, {12, 13}, {-16, 8}, {-17, 6}, {-18, 3},
	{-7, 17}, {15, 11}, {16, 10}, {2, -19}, {3, -19}, {-11, -16}, {-18, 8}, {-19, -6},
	{2, -20}, {-17, -11}, {-10, -18}, {8, 19}, {-21, -1}, {-20, 7}, {-4, 21}, {21, 5},
	{15, 16}, {2, -22}, {-10, -20}, {-22, 5}, {20, -11}, {-7, -22}, {-12, 20}, {23, -5},
	{13, -20}, {24, -2}, {-15, 19}, {-11, 22}, {16, 19}, {23, -10}, {-18, -18}, {-9, -24},
	{24, -10}, {-3, 26}, {-23, 13}, {-18, -20}, {17, 21}, {-4, 27}, {27, 6}, {1, -28},
	{-11, 26}, {-17, -23}, {7, 28}, {11, -27}, {29, 5}, {-23, -19}, {-28, -11}, {-21, 22},
	{-30, 7}, {-17, 26}, {-27, 16}, {13, 29}, {19, -26}, {10, -31}, {-14, -30}, {20, -27},
	{-29, 18}, {-16, -31}, {-28, -22}, {21, -30}, {-25, 28}, {26, -29}, {25, -32}, {-32, -32},
}

// movieFactors has the factors of the coefficients.
var movieFactors = [64]int32{
	16, 15, 13, 19, 24, 31, 28, 17,
	17, 23, 25, 31, 36, 63, 45, 21,
	18, 24, 27, 37, 52, 59, 49, 20,
	16, 28, 34, 40, 60, 80, 51, 20,
	18, 31, 48, 66, 68, 86, 56, 21,
	19, 38, 56, 59, 64, 64, 48, 20,
	27, 48, 55, 55, 56, 51, 35, 15,
	20, 35, 34, 32, 31, 22, 15, 8,
}

// movieTypes has the codes of the block types, for the versions after 1 and for the version 1, and for the four shapes of a block.
var movieTypes = [2][4][7][2]uint8{
	{
		{{0, 1}, {2, 2}, {6, 3}, {14, 4}, {30, 5}, {31, 5}, {0, 0}},
		{{0, 1}, {0, 0}, {2, 2}, {6, 3}, {14, 4}, {15, 4}, {0, 0}},
		{{0, 1}, {2, 2}, {0, 0}, {6, 3}, {14, 4}, {15, 4}, {0, 0}},
		{{0, 1}, {0, 0}, {0, 0}, {2, 2}, {6, 3}, {14, 4}, {15, 4}},
	},
	{
		{{1, 2}, {4, 3}, {5, 3}, {0, 2}, {6, 3}, {7, 3}, {0, 0}},
		{{1, 2}, {0, 0}, {2, 2}, {0, 2}, {6, 3}, {7, 3}, {0, 0}},
		{{1, 2}, {2, 2}, {0, 0}, {0, 2}, {6, 3}, {7, 3}, {0, 0}},
		{{1, 2}, {0, 0}, {0, 0}, {0, 2}, {2, 2}, {6, 3}, {7, 3}},
	},
}
