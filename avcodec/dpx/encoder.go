// DPX image encoder
// Copyright (c) 2011 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/dpxenc.c in FFmpeg 9.1.

package dpx

import (
	"encoding/binary"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "dpx", LongName: "DPX (Digital Picture Exchange) image", Options: []string{"flags", "bitexact"}},
		picture.Formats(
			avutil.PixelFormatGRAY8, avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatABGR, avutil.PixelFormatGRAY16LE,
			avutil.PixelFormatGRAY16BE, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGB48BE, avutil.PixelFormatRGBA64LE,
			avutil.PixelFormatRGBA64BE, avutil.PixelFormatGBRP10LE, avutil.PixelFormatGBRP10BE, avutil.PixelFormatGBRP12LE,
			avutil.PixelFormatGBRP12BE,
		), openWriter)
}

// These are positions in the header that only the encoder uses.
const (
	positionVersion   = 8
	positionFileSize  = 16
	positionIsNew     = 20
	positionFixedSize = 24
	positionKey       = 660 // The key of the encryption.
	positionElements  = 770 // The number of types of pixels.
	fullHeaderSize    = 1664
)

// unspecifiedVideo is the number in the header for a transfer curve or for colors that the file does not tell.
const unspecifiedVideo = 4

// transferNumbers and primaryNumbers give the numbers in the header for the properties of the colors.
var (
	transferNumbers = map[avutil.ColorTransfer]byte{
		avutil.TransferLinear: 2, avutil.TransferBT709: 6, avutil.TransferSMPTE170M: 9, avutil.TransferGamma28: 10,
	}
	primaryNumbers = map[avutil.ColorPrimaries]byte{avutil.PrimariesBT709: 6, avutil.PrimariesSMPTE170M: 9, avutil.PrimariesBT470BG: 10}
)

// writer writes DPX files.
type writer struct {
	header [fullHeaderSize]byte // The header without the size of the file.
	order  binary.ByteOrder
	depth  int
}

// openWriter makes the function that writes the pictures. Refer to [picture.OpenWriter].
func openWriter(stream *avcodec.Parameters, options *avutil.Options) (picture.Writer, error) {
	isExact, d := avcodec.IsBitExact(options), stream.PixelFormat.Descriptor()
	w := &writer{order: binary.LittleEndian, depth: d.Component[0].Depth}
	if d.Flags&avutil.PixelBigEndian != 0 {
		w.order = binary.BigEndian
	}
	if stream.PixelFormat == avutil.PixelFormatRGB48LE || stream.PixelFormat == avutil.PixelFormatRGB48BE {
		switch stream.BitsPerRawSample {
		case 0, 16:
		case 10:
			w.depth = 10
		default:
			return nil, picture.Unsupported("number of bits")
		}
	}
	kind := byte(50)
	switch {
	case stream.PixelFormat == avutil.PixelFormatABGR:
		kind = 52
	case d.Components == 4:
		kind = 51
	case d.Components == 1:
		kind = 6
	}

	h, transfer, colors := w.header[:], byte(unspecifiedVideo), byte(unspecifiedVideo)
	if number, ok := transferNumbers[stream.Color.Transfer]; ok {
		transfer = number
	}
	if number, ok := primaryNumbers[stream.Color.Primaries]; ok {
		colors = number
	}
	const signature = 'S'<<24 | 'D'<<16 | 'P'<<8 | 'X'
	copy(h[positionVersion:], "V1.0")
	if !isExact {
		copy(h[positionCreator:positionCreator+100], avcodec.Version)
	}
	copy(h[positionElement:], []byte{kind, transfer, colors, byte(w.depth)})
	w.order.PutUint16(h[positionElements:], 1)
	if w.depth == 10 || w.depth == 12 {
		w.order.PutUint16(h[positionElement+4:], 1) // The unused bits of a word are the lowest ones.
	}
	for position, value := range map[int]uint32{
		0: signature, positionStart: fullHeaderSize, positionIsNew: 1, positionFixedSize: fullHeaderSize, positionKey: unknown,
		positionSize: uint32(stream.Width), positionSize + 4: uint32(stream.Height), positionElement + 8: fullHeaderSize,
		positionAspect: uint32(stream.SampleAspect.Num), positionAspect + 4: uint32(stream.SampleAspect.Den),
	} {
		w.order.PutUint32(h[position:], value)
	}
	return w.write, nil
}

// write writes a file. Refer to [picture.Writer].
func (w *writer) write(out []byte, f *avutil.Frame) ([]byte, error) {
	d, start := f.PixelFormat.Descriptor(), len(out)
	out = append(out, w.header[:]...)
	switch w.depth {
	case 10, 12:
		size := 4 * f.Width
		if w.depth == 12 {
			size = (6*f.Width + 3) &^ 3
		}
		image := len(out)
		out = append(out, make([]byte, size*f.Height)...)
		for y := range f.Height {
			w.packRow(out[image+y*size:][:size], colorsOf(f, y), f.Width)
		}
	default:
		size := f.Width * d.BitsPerPixel() / 8
		out = picture.AppendRows(out, f, size, (size+3)&^3, false)
	}
	w.order.PutUint32(out[start+positionFileSize:], uint32(len(out)-start))
	return out, nil
}

// colorValues has the values with 16 bits of a row.
type colorValues struct {
	colors [3][]byte // Red, green and blue.
	step   int       // The number of bytes from one value to the next.
	shift  int       // The number of low bits without information.
}

// colorsOf returns the values of a row.
//
// Parameters:
//   - f: the frame.
//   - y: the number of the row.
func colorsOf(f *avutil.Frame, y int) colorValues {
	if f.PixelFormat.Descriptor().Flags&avutil.PixelPlanar != 0 {
		return colorValues{[3][]byte{picture.Row(f, 2, y), picture.Row(f, 0, y), picture.Row(f, 1, y)}, 2, 0}
	}
	row := picture.Row(f, 0, y)
	return colorValues{[3][]byte{row, row[2:], row[4:]}, 6, 6}
}

// packRow writes a row with 10 or 12 bits for each value.
//
// Parameters:
//   - dst: the row in the file.
//   - values: the values.
//   - width: the number of pixels.
func (w *writer) packRow(dst []byte, values colorValues, width int) {
	little, isBig, step, shift := binary.LittleEndian, w.order == binary.BigEndian, values.step, values.shift
	size := width*step - step + 2
	red, green, blue := values.colors[0][:size], values.colors[1][:size], values.colors[2][:size]
	for x := range width {
		// The function uses the order of the bytes directly, because the calls through an interface are slow.
		r, g, b := little.Uint16(red[x*step:]), little.Uint16(green[x*step:]), little.Uint16(blue[x*step:])
		if isBig {
			r, g, b = bits.ReverseBytes16(r), bits.ReverseBytes16(g), bits.ReverseBytes16(b)
		}
		if w.depth == 10 {
			word := uint32(r>>shift)<<22 | uint32(g>>shift)<<12 | uint32(b>>shift)<<2
			if isBig {
				word = bits.ReverseBytes32(word)
			}
			little.PutUint32(dst[4*x:], word)
			continue
		}
		r, g, b = r<<4, g<<4, b<<4
		if isBig {
			r, g, b = bits.ReverseBytes16(r), bits.ReverseBytes16(g), bits.ReverseBytes16(b)
		}
		pixel := dst[6*x:][:6]
		little.PutUint16(pixel, r)
		little.PutUint16(pixel[2:], g)
		little.PutUint16(pixel[4:], b)
	}
}
