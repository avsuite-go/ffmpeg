// DPX pictures
// Copyright (c) 2009 Jimmy Christensen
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

// Ported to Go from libavcodec/dpx.c in FFmpeg 9.1.

// Package dpx decodes and encodes DPX pictures, which film scanners make.
package dpx

import (
	"encoding/binary"
	"math"
	"math/bits"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterFunction("dpx", "DPX (Digital Picture Exchange) image", read)
}

// These are positions in the header.
const (
	positionStart     = 4
	positionCreator   = 160
	positionSize      = 772
	positionElement   = 800 // The type of the pixels, the transfer curve, the colors, the number of bits and the packing.
	positionAspect    = 1628
	positionDevice    = 1556
	positionFilmRate  = 1724
	positionTimecode  = 1920
	positionVideoRate = 1940
	positionBlack     = 1952
	positionWhite     = 1964
	headerSize        = 1635
	unknown           = math.MaxUint32 // The value of a field without information.
)

// transfers and primaries give the properties of the colors for the numbers in the header. Zero has no effect.
var (
	transfers = [256]avutil.ColorTransfer{
		2: avutil.TransferLinear, 5: avutil.TransferBT709, 6: avutil.TransferBT709, 7: avutil.TransferSMPTE170M,
		8: avutil.TransferSMPTE170M, 9: avutil.TransferSMPTE170M, 10: avutil.TransferGamma28,
	}
	primaries = [256]avutil.ColorPrimaries{
		5: avutil.PrimariesBT709, 6: avutil.PrimariesBT709, 7: avutil.PrimariesBT470BG, 8: avutil.PrimariesSMPTE170M,
		9: avutil.PrimariesSMPTE170M, 10: avutil.PrimariesBT470BG,
	}
	spaces = [256]avutil.ColorSpace{
		5: avutil.SpaceBT709, 6: avutil.SpaceBT709, 7: avutil.SpaceBT470BG, 8: avutil.SpaceSMPTE170M,
		9: avutil.SpaceSMPTE170M, 10: avutil.SpaceBT470BG,
	}
)

// element is a type of pixels.
type element struct {
	components int
	isRGB      bool
	// formats gives the pixel format for each number of bits. The second format is for big-endian files.
	formats map[int][2]avutil.PixelFormat
}

// both returns the entry of a table for a format that does not depend on the sequence of the bytes.
//
// Parameters:
//   - f: the format.
func both(f avutil.PixelFormat) [2]avutil.PixelFormat { return [2]avutil.PixelFormat{f, f} }

// onlyBig returns the entry of a table for a format that is only possible in a big-endian file.
//
// Parameters:
//   - f: the format.
func onlyBig(f avutil.PixelFormat) [2]avutil.PixelFormat {
	return [2]avutil.PixelFormat{avutil.PixelNone, f}
}

// elements has the types of pixels.
var elements = func() map[byte]element {
	component := element{1, false, map[int][2]avutil.PixelFormat{8: both(avutil.PixelFormatGRAY8)}}
	return map[byte]element{
		1: component, 2: component, 3: component, 4: component, // Red, green, blue and alpha.
		6: {1, false, map[int][2]avutil.PixelFormat{
			8:  both(avutil.PixelFormatGRAY8),
			10: both(avutil.PixelFormatGRAY10LE),
			12: both(avutil.PixelFormatGRAY12LE),
			16: {avutil.PixelFormatGRAY16LE, avutil.PixelFormatGRAY16BE},
		}},
		50: {3, true, map[int][2]avutil.PixelFormat{
			8:  both(avutil.PixelFormatRGB24),
			10: both(avutil.PixelFormatGBRP10LE),
			12: both(avutil.PixelFormatGBRP12LE),
			16: {avutil.PixelFormatRGB48LE, avutil.PixelFormatRGB48BE},
		}},
		51: {4, true, map[int][2]avutil.PixelFormat{
			8:  both(avutil.PixelFormatRGBA),
			10: both(avutil.PixelFormatGBRAP10LE),
			12: both(avutil.PixelFormatGBRAP12LE),
			16: {avutil.PixelFormatRGBA64LE, avutil.PixelFormatRGBA64BE},
		}},
		52:  {4, true, map[int][2]avutil.PixelFormat{8: both(avutil.PixelFormatABGR)}},
		100: {2, false, map[int][2]avutil.PixelFormat{8: onlyBig(avutil.PixelFormatUYVY422)}},
		102: {3, false, map[int][2]avutil.PixelFormat{8: onlyBig(avutil.PixelFormatYUV444P)}},
		103: {4, false, map[int][2]avutil.PixelFormat{8: onlyBig(avutil.PixelFormatYUVA444P)}},
	}
}()

// header reads the fields.
type header struct {
	binary.ByteOrder
	isBig bool // The byte order is big-endian.
	data  []byte
	start uint32 // The position of the pixels.

	packing      uint16 // Zero if all bits have data. If it is 1, the unused bits of a word are the lowest ones.
	isContinuous bool   // The rows with 10 bits do not start at a new word.
}

// field returns a number of the header, or unknown if the header ends before it.
//
// Parameters:
//   - position: the position of the number.
func (h *header) field(position int) uint32 {
	if h.start < uint32(position+4) {
		return unknown
	}
	return h.Uint32(h.data[position:])
}

// text returns a text of the header.
//
// Parameters:
//   - position: the position of the text.
//   - size: the largest number of characters.
func (h *header) text(position, size int) string {
	text, _, _ := strings.Cut(string(h.data[position:][:size]), "\x00")
	return text
}

// read reads a picture. Refer to [picture.Function].
func read(b *picture.Base, data []byte) (*avutil.Frame, error) {
	if len(data) < headerSize {
		return nil, picture.Invalid("size of the DPX header")
	}
	h := header{data: data, ByteOrder: binary.BigEndian, isBig: true}
	switch string(data[:4]) {
	case "SDPX":
	case "XPDS":
		h.ByteOrder, h.isBig = binary.LittleEndian, false
	default:
		return nil, picture.Invalid("DPX signature")
	}
	if h.start = h.Uint32(data[positionStart:]); int64(len(data)) <= int64(h.start) {
		return nil, picture.Invalid("start of the DPX image")
	}
	width, height := int(int32(h.Uint32(data[positionSize:]))), int(int32(h.Uint32(data[positionSize+4:])))
	if err := b.SetSize(width, height); err != nil {
		return nil, err
	}
	kind, depth := data[positionElement], int(data[positionElement+3])
	b.Stream.BitsPerRawSample = depth
	h.packing = h.Uint16(data[positionElement+4:])
	if h.Uint16(data[positionElement+6:]) != 0 {
		return nil, picture.Unsupported("DPX compression")
	}
	timecode, hasTimecode := h.readRates(b)
	h.readRange(b)

	e, ok := elements[kind]
	if !ok {
		return nil, picture.Unsupported("DPX element")
	}
	stride, err := h.stride(width*e.components, depth)
	if err != nil {
		return nil, err
	}
	h.readColors(b, e.isRGB)
	h.isContinuous = depth == 10 && (strings.HasPrefix(h.text(positionDevice, 31), "Scanity") ||
		strings.HasPrefix(h.text(positionCreator, 99), "Lasergraphics Inc."))
	stride, err = h.align(stride, width*height*e.components, height)
	if err != nil {
		return nil, err
	}
	index := 0
	if h.isBig {
		index = 1
	}
	formats, ok := e.formats[depth]
	if !ok || formats[index] == avutil.PixelNone {
		return nil, picture.Unsupported("DPX pixel format")
	}
	b.Stream.PixelFormat = formats[index]
	h.readAspect(b)

	f, err := b.NewFrame()
	if err != nil {
		return nil, err
	}
	if hasTimecode {
		f.SideData = append(f.SideData, avcodec.FrameTimecodes{Count: 1, Codes: [3]avutil.BinaryTimecode{timecode}})
		f.Metadata.Set("timecode", timecode.Text(b.Stream.FrameRate))
	}
	f.Metadata.Set("Creator", h.text(positionCreator, 99))
	f.Metadata.Set("Input Device", h.text(positionDevice, 31))
	h.unpack(f, e, depth, stride)
	return f, nil
}

// readRates reads the number of frames in one second and the time of the picture.
//
// Parameters:
//   - b: the decoder.
func (h *header) readRates(b *picture.Base) (timecode avutil.BinaryTimecode, ok bool) {
	last := h.field(positionFilmRate)
	setRate := func(v uint32) {
		if v == 0 || v == unknown {
			return
		}
		if rate := avutil.FromFloat(float64(math.Float32frombits(v)), 4096); rate.Num > 0 && rate.Den > 0 {
			b.Stream.FrameRate = rate
		}
	}
	setRate(last)
	if b.Stream.FrameRate.Num == 0 || b.Stream.FrameRate.Den == 0 {
		if h.start >= positionVideoRate+4 {
			last = h.field(positionVideoRate)
		}
		setRate(last)
	}
	// FFmpeg uses the time only if the last rate has a value.
	if h.start < positionTimecode+4 || last == unknown {
		return 0, false
	}
	return avutil.BinaryTimecode(bits.ReverseBytes32(h.field(positionTimecode))), true
}

// readRange finds the range of the values from those for black and white.
//
// Parameters:
//   - b: the decoder.
func (h *header) readRange(b *picture.Base) {
	low, high := h.field(positionBlack), h.field(positionWhite)
	if low == unknown || high == unknown {
		return
	}
	black, white := math.Float32frombits(low), math.Float32frombits(high)
	depth := b.Stream.BitsPerRawSample
	switch {
	case depth >= 1 && black == 0 && white == float32(uint32(1)<<depth-1):
		b.Stream.Color.Range = avutil.RangeFull
	case depth >= 8 && black == float32(int32(1)<<(depth-4)) && white == float32(int32(235)<<(depth-8)):
		b.Stream.Color.Range = avutil.RangeLimited
	}
}

// readColors reads the properties of the colors.
//
// Parameters:
//   - b: the decoder.
//   - isRGB: the pixels have the colors red, green and blue.
func (h *header) readColors(b *picture.Base, isRGB bool) {
	c := &b.Stream.Color
	transfer, colors := h.data[positionElement+1], h.data[positionElement+2]
	if v := transfers[transfer]; v != 0 {
		c.Transfer = v
	}
	if v := primaries[colors]; v != 0 {
		c.Primaries = v
	}
	if isRGB {
		c.Space = avutil.SpaceRGB
	} else if v := spaces[colors]; v != 0 {
		c.Space = v
	}
}

// readAspect reads the shape of the pixels.
//
// Parameters:
//   - b: the decoder.
func (h *header) readAspect(b *picture.Base) {
	b.Stream.SampleAspect = avutil.Rational{Num: 0, Den: 1}
	num, den := int32(h.Uint32(h.data[positionAspect:])), int32(h.Uint32(h.data[positionAspect+4:]))
	if num > 0 && den > 0 {
		aspect, _ := avutil.Reduce(int64(num), int64(den), 0x10000)
		if avutil.CheckAspect(b.Stream.Width, b.Stream.Height, aspect) == nil {
			b.Stream.SampleAspect = aspect
		}
	}
}

// stride returns the number of bytes of a row without padding.
//
// Parameters:
//   - values: the number of values in a row.
//   - bits: the number of bits of a value.
func (h *header) stride(values, bits int) (int, error) {
	switch {
	case bits == 8:
		return values, nil
	case bits == 10 && h.packing != 0:
		return (values + 2) / 3 * 4, nil
	case bits == 12 && h.packing != 0, bits == 16:
		return values * 2, nil
	case bits == 12:
		return (values*3 + 7) / 8 * 4, nil
	}
	return 0, picture.Invalid("number of bits")
}

// align returns the number of bytes from one row to the next. Usually each row starts at a new word, but some programs make files
// without this alignment.
//
// Parameters:
//   - stride: the number of bytes of a row.
//   - values: the number of values in the picture.
//   - height: the number of rows.
func (h *header) align(stride, values, height int) (int, error) {
	left := len(h.data) - int(h.start)
	aligned := (stride + 3) &^ 3
	switch {
	case aligned*height <= left, h.isContinuous && (values+2)/3*4 <= left:
		return aligned, nil
	case stride*height > left || h.isContinuous:
		return 0, picture.Invalid("size of the DPX image")
	}
	return stride, nil
}
