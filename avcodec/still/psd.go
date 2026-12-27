// PSD pictures (Photoshop)
// Copyright (c) 2016 Jokyo Images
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

// Ported to Go from libavcodec/psd.c in FFmpeg 9.1.

package still

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// psdMode is the type of the colors in a Photoshop file.
type psdMode uint16

// These are the types that the decoder supports.
const (
	psdBitmap  psdMode = 0
	psdGray    psdMode = 1
	psdIndexed psdMode = 2
	psdRGB     psdMode = 3
	psdCMYK    psdMode = 4
	psdDuotone psdMode = 8 // The decoder shows only the shades of gray.
)

const psdLargestSize = 30000 // The largest width and height.

// psdHeader has the properties of a Photoshop file.
type psdHeader struct {
	width, height int
	channels      int // The number of components in the file.
	depth         int // The number of bits in a sample.
	mode          psdMode
	palette       [256]uint32
	hasAlpha      bool // The first component after the colors is the transparency.
	isPacked      bool // The rows have a compression with runs.
	rowSize       int  // The number of bytes in a row of one component.
}

// read reads the header and moves r to the image.
//
// Parameters:
//   - r: the file.
//   - b: receives the size.
func (h *psdHeader) read(r *bitio.Bytes, b *picture.Base) error {
	if r.Left() < 30 || string(r.Next(4)) != "8BPS" || r.Big16() != 1 {
		return picture.Invalid("signature")
	}
	r.Skip(6)
	if h.channels = int(r.Big16()); h.channels < 1 || h.channels > 56 {
		return picture.Invalid("number of channels")
	}
	h.height, h.width = int(int32(r.Big32())), int(int32(r.Big32()))
	if h.height > psdLargestSize || h.width > psdLargestSize {
		return picture.Unsupported("picture with more than 30000 rows or columns")
	}
	if err := b.SetSize(h.width, h.height); err != nil {
		return err
	}
	h.depth, h.mode = int(r.Big16()), psdMode(r.Big16())
	switch h.mode {
	case psdBitmap, psdGray, psdIndexed, psdRGB, psdCMYK, psdDuotone:
	case 7, 9:
		return picture.Unsupported("color mode")
	default:
		return picture.Invalid("color mode")
	}

	colors, err := readPSDSection(r)
	if err != nil {
		return err
	}
	if len(colors) > 0 {
		count := min(len(colors)/3, len(h.palette))
		for i := range h.palette {
			h.palette[i] = math.MaxUint32
			if i < count {
				h.palette[i] = picture.Opaque | uint32(colors[i])<<16 | uint32(colors[count+i])<<8 | uint32(colors[2*count+i])
			}
		}
	}
	if _, err := readPSDSection(r); err != nil { // Resources, such as a small picture.
		return err
	}
	size := int(r.Big32())
	if size >= 6 {
		r.Skip(4)
		h.hasAlpha = int16(r.Big16()) < 0
		size -= 6
	}
	if r.Left() < size {
		return picture.Invalid("size of the layers")
	}
	r.Skip(size)
	if r.Left() < 2 {
		return picture.Invalid("size of the file")
	}
	switch r.Big16() {
	case 0:
	case 1:
		h.isPacked = true
	case 2, 3:
		return picture.Unsupported("deflate compression")
	default:
		return picture.Invalid("type of compression")
	}
	return nil
}

// readPSDSection returns the contents of a part of the header. There must be 4 bytes after it.
//
// Parameters:
//   - r: the file at the size of the part.
func readPSDSection(r *bitio.Bytes) ([]byte, error) {
	size := int(r.Big32())
	if r.Left() < size+4 {
		return nil, picture.Invalid("size of a part of the header")
	}
	return r.Next(size), nil
}

// psdFormats gives the pixel formats for each type of colors: without and with transparency, for 8, 16 and 32 bits.
var psdFormats = map[psdMode][2][3]avutil.PixelFormat{
	psdGray: {
		{avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY16BE, avutil.PixelFormatGRAYF32BE},
		{avutil.PixelFormatYA8, avutil.PixelFormatYA16BE, avutil.PixelNone},
	},
	psdRGB: {
		{avutil.PixelFormatGBRP, avutil.PixelFormatGBRP16BE, avutil.PixelNone},
		{avutil.PixelFormatGBRAP, avutil.PixelFormatGBRAP16BE, avutil.PixelNone},
	},
}

// format returns the pixel format and the number of components that the picture uses.
func (h *psdHeader) format() (format avutil.PixelFormat, used int, err error) {
	mode, colors := h.mode, 1
	switch mode {
	case psdBitmap:
		if h.depth != 1 {
			return avutil.PixelNone, 0, picture.Invalid("number of bits")
		}
		return avutil.PixelFormatMONOWHITE, 1, nil
	case psdIndexed:
		if h.depth != 8 {
			return avutil.PixelNone, 0, picture.Invalid("number of bits")
		}
		return avutil.PixelFormatPAL8, 1, nil
	case psdDuotone:
		mode = psdGray
	case psdRGB:
		colors = 3
	case psdCMYK:
		mode, colors = psdRGB, 4
	}
	if h.channels < colors {
		return avutil.PixelNone, 0, picture.Invalid("number of channels")
	}
	alpha := 0
	if h.hasAlpha && h.channels > colors {
		alpha = 1
	}
	format = avutil.PixelNone
	switch formats := psdFormats[mode][alpha]; h.depth {
	case 8:
		format = formats[0]
	case 16:
		format = formats[1]
	case 32:
		format = formats[2]
	}
	if format == avutil.PixelNone {
		return format, 0, picture.Unsupported("number of bits")
	}
	return format, colors + alpha, nil
}

// unpack decompresses the image.
//
// Parameters:
//   - r: the compressed image.
//   - dst: the destination.
func (h *psdHeader) unpack(r *bitio.Bytes, dst []byte) error {
	rows := h.height * h.channels
	if r.Left() < rows*2 {
		return picture.Invalid("size of the table of rows")
	}
	r.Skip(rows * 2) // The size of each row.
	at := 0
	for range rows {
		for count := 0; count < h.rowSize; {
			code := int(int8(r.Byte()))
			// As in FFmpeg, the code -128 is a run of 129 bytes.
			size, needed := max(code, -code)+1, max(code, 1)
			if r.Left() < needed || at+size > len(dst) {
				return picture.Invalid("run")
			}
			if part := dst[at : at+size]; code <= 0 {
				picture.Repeat(part, []byte{r.Byte()})
			} else {
				clear(part[r.Read(part):]) // The last byte can be missing.
			}
			at += size
			count += size
		}
	}
	return nil
}

// readPSD reads the complete picture in a Photoshop file. It does not read the layers. Refer to [picture.Function].
func readPSD(b *picture.Base, data []byte) (*avutil.Frame, error) {
	r, h := bitio.NewBytes(data), psdHeader{}
	if err := h.read(&r, b); err != nil {
		return nil, err
	}
	format, used, err := h.format()
	if err != nil {
		return nil, err
	}
	b.Stream.PixelFormat = format
	h.rowSize = (h.width*h.depth + 7) / 8
	total := h.rowSize * h.height * h.channels
	if total > math.MaxInt32 {
		return nil, picture.Invalid("size of the image")
	}
	src := r.Rest()
	if h.isPacked {
		src = make([]byte, total)
		if err := h.unpack(&r, src); err != nil {
			return nil, err
		}
	} else if len(src) < total {
		return nil, picture.Invalid("size of the image")
	}
	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	channels := make([][]byte, used)
	for i := range channels {
		channels[i] = src[i*h.rowSize*h.height:]
	}
	for y := range h.height {
		row := func(channel int) []byte { return channels[channel][y*h.rowSize:][:h.rowSize] }
		switch {
		case format == avutil.PixelFormatYA8 || format == avutil.PixelFormatYA16BE:
			interleavePSD(picture.Row(f, 0, y), row(0), row(1), h.depth/8)
		case h.mode == psdCMYK:
			for i, plane := range []int{2, 0, 1} {
				multiplyPSD(picture.Row(f, plane, y), row(i), row(3), h.depth/8)
			}
			if used == 5 {
				copy(picture.Row(f, 3, y), row(4))
			}
		case used == 1:
			copy(picture.Row(f, 0, y), row(0))
		default:
			for i := range used {
				copy(picture.Row(f, [4]int{2, 0, 1, 3}[i], y), row(i))
			}
		}
	}
	if h.mode == psdIndexed {
		copy(picture.Palette(f), h.palette[:])
	}
	return f, nil
}

// interleavePSD writes a row with gray and alpha.
//
// Parameters:
//   - dst: the destination.
//   - gray, alpha: the samples.
//   - size: the number of bytes in a sample.
func interleavePSD(dst, gray, alpha []byte, size int) {
	for i := 0; i < len(gray); i += size {
		copy(dst[2*i:], gray[i:i+size])
		copy(dst[2*i+size:], alpha[i:i+size])
	}
}

// multiplyPSD converts a row of cyan, magenta or yellow to red, green or blue. The file has the values 255 minus ink.
//
// Parameters:
//   - dst: the destination.
//   - color, black: the samples.
//   - size: the number of bytes in a sample.
func multiplyPSD(dst, color, black []byte, size int) {
	if size == 1 {
		for x, v := range color {
			dst[x] = byte(int(v) * int(black[x]) * 257 >> 16)
		}
		return
	}
	for x := 0; x < len(color); x += 2 {
		v := uint64(binary.BigEndian.Uint16(color[x:])) * uint64(binary.BigEndian.Uint16(black[x:]))
		binary.BigEndian.PutUint16(dst[x:], uint16(v*65537>>32))
	}
}
