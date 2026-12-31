// GIF encoder
// Copyright (c) 2000 Fabrice Bellard
// Copyright (c) 2002 Francois Revol
// Copyright (c) 2006 Baptiste Coudurier
// Copyright (c) 2018 Bjorn Roche
// Copyright (c) 2018 Paul B Mahol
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

// Ported to Go from libavcodec/gif.c in FFmpeg 9.1.

package gif

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/lzw"
)

func init() {
	picture.RegisterEncoder(
		avcodec.Descriptor{
			Name: "gif", LongName: "GIF (Graphics Interchange Format)", Options: []string{"gifflags", "gifimage", "global_palette"},
		},
		avcodec.VideoSupport{PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatRGB8, avutil.PixelFormatBGR8, avutil.PixelFormatRGB4BYTE, avutil.PixelFormatBGR4BYTE,
			avutil.PixelFormatGRAY8, avutil.PixelFormatPAL8,
		}},
		newEncoder)
}

// encoderFlags selects the methods that make the images smaller.
type encoderFlags int

const (
	cropsImages        encoderFlags = 1 << iota // An image has only the area that changes.
	usesPreviousPixels                          // A pixel that does not change is transparent.
)

// usualTransparent is the number in the file if there is no transparent color.
const usualTransparent = 0x1F

// opaqueWhite fills the end of a palette. The number of colors in a file must be a power of 2.
const opaqueWhite = 0xFFFFFFFF

// encoder compresses the pictures of an animation.
type encoder struct {
	width, height int
	aspect        avutil.Rational
	flags         encoderFlags
	independent   bool // Each packet is a complete file.
	usesGlobal    bool // Images can use the palette in the header of the file.

	palette     [256]uint32 // The palette in the header of the file. It is that of the first picture.
	hasPalette  bool        // The palette is known.
	transparent int         // The transparent color in the palette, or noColor.

	// previous is the picture that the next image changes. It is nil if there is none, if it becomes transparent, or if its
	// numbers are for different colors.
	previous *avutil.Frame
	started  bool // The program has the header of the file.

	compressor lzw.Encoder
	compressed []byte
	row        []byte
}

// newEncoder makes the encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func newEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	if frames.Width > math.MaxUint16 || frames.Height > math.MaxUint16 {
		return picture.Encoding{}, errors.New("a GIF file cannot have more than 65535 columns or rows")
	}
	e := &encoder{
		width: frames.Width, height: frames.Height, aspect: frames.SampleAspect,
		flags: avutil.Flags(o, "gifflags", cropsImages|usesPreviousPixels, map[string]encoderFlags{
			"offsetting": cropsImages, "transdiff": usesPreviousPixels,
		}),
		independent: o.Bool("gifimage", false), usesGlobal: o.Bool("global_palette", true),
		transparent: noColor, row: make([]byte, frames.Width),
	}
	e.palette, e.hasPalette = avutil.SystematicPalette(frames.PixelFormat)
	return picture.Encoding{Parameters: *frames, New: func() picture.Coder { return e }, Threads: 1}, nil
}

// Close implements [avcodec.Closer].
func (e *encoder) Close() { e.setPrevious(nil) }

// setPrevious replaces the picture that the next image changes.
//
// Parameters:
//   - f: the picture, or nil. The encoder releases it later.
func (e *encoder) setPrevious(f *avutil.Frame) {
	if e.previous != nil {
		e.previous.Release()
	}
	e.previous = f
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	i := image{rectangle: rectangle{0, 0, e.width, e.height}, disposal: keepAlso, transparent: noColor}
	if f.PixelFormat == avutil.PixelFormatPAL8 {
		palette := picture.Palette(f)[:256]
		switch {
		case !e.hasPalette:
			copy(e.palette[:], palette)
			e.transparent, e.hasPalette = findTransparent(palette), true
			if !e.usesGlobal {
				i.palette = palette
			}
		case !slices.Equal(e.palette[:], palette):
			i.palette = palette
		}
	}
	if e.independent || !e.started {
		out.Data = e.appendHeader(out.Data, i.palette)
	}
	out.Dependent, e.started = e.started && !e.independent, true

	if !e.independent && e.isTranslucent(f) {
		// The next picture can have transparent pixels at other positions. Thus it cannot change this picture.
		i.disposal, i.transparent = toBackground, e.transparent
		if e.flags&cropsImages != 0 {
			i.cropTransparent(f)
		}
	} else if e.previous != nil && i.palette == nil {
		if e.flags&cropsImages != 0 {
			i.crop(func(area rectangle) bool { return sameArea(f, e.previous, area) })
		}
		if e.flags&usesPreviousPixels != 0 {
			if i.transparent = e.transparent; i.transparent == noColor {
				i.transparent = findFreeColor(f, i.rectangle)
			}
			i.usesPrevious = i.transparent != noColor
		}
	}
	if i.transparent == noColor && i.palette != nil {
		i.transparent = findTransparent(i.palette)
	}
	isUsual := i.palette == nil || slices.Equal(e.palette[:], i.palette)
	if i.palette == nil && !e.usesGlobal {
		i.palette = e.palette[:]
	}
	out.Data = e.appendImage(out.Data, f, &i)

	if e.independent || i.disposal == toBackground || !isUsual {
		e.setPrevious(nil)
	} else {
		e.setPrevious(f.Share())
	}
	return nil
}

// isTranslucent tells if a picture has a transparent pixel.
//
// Parameters:
//   - f: the picture.
func (e *encoder) isTranslucent(f *avutil.Frame) bool {
	if e.transparent == noColor {
		return false
	}
	for y := range e.height {
		if bytes.IndexByte(picture.Row(f, 0, y)[:e.width], byte(e.transparent)) >= 0 {
			return true
		}
	}
	return false
}

// appendHeader adds the header of the file to a packet.
//
// Parameters:
//   - data: the packet.
//   - palette: the palette for the header, or nil for the usual one.
func (e *encoder) appendHeader(data []byte, palette []uint32) []byte {
	if palette == nil {
		palette = e.palette[:]
	}
	aspect := 0
	if e.aspect.Num > 0 && e.aspect.Den > 0 {
		if aspect = e.aspect.Num*64/e.aspect.Den - 15; aspect < 0 || aspect > math.MaxUint8 {
			aspect = 0
		}
	}
	const depth = 0x70 // The colors have 8 bits.
	const fullPalette = 0x87
	flags := byte(depth)
	if e.usesGlobal {
		flags |= fullPalette
	}
	background := findTransparent(palette)
	if background == noColor {
		background = usualTransparent
	}
	data = append(data, "GIF89a"...)
	data = binary.LittleEndian.AppendUint16(data, uint16(e.width))
	data = binary.LittleEndian.AppendUint16(data, uint16(e.height))
	data = append(data, flags, byte(background), byte(aspect))
	if e.usesGlobal {
		data = appendColors(data, palette)
	}
	return data
}

// appendColors adds the colors of a palette to a packet.
//
// Parameters:
//   - data: the packet.
//   - palette: the colors.
func appendColors(data []byte, palette []uint32) []byte {
	for _, c := range palette {
		data = append(data, byte(c>>16), byte(c>>8), byte(c))
	}
	return data
}

// appendImage adds an image to a packet.
//
// Parameters:
//   - data: the packet.
//   - f: the picture.
//   - i: the properties of the image.
func (e *encoder) appendImage(data []byte, f *avutil.Frame, i *image) []byte {
	const delay = 5 // The muxer writes the correct time.
	number, hasTransparent := usualTransparent, 0
	var colors []uint32
	var numbers [256]byte
	if i.palette != nil {
		colors, numbers = shrink(i.palette, i.transparent)
	}
	if i.transparent != noColor {
		number, hasTransparent = i.transparent, 1
		if i.palette != nil {
			number = int(numbers[i.transparent])
		}
	}
	data = append(data, blockExtension, controlExtension, 4, byte(int(i.disposal)<<2|hasTransparent), delay, 0, byte(number), 0)
	data = append(data, blockImage)
	for _, v := range []int{i.left, i.top, i.width, i.height} {
		data = binary.LittleEndian.AppendUint16(data, uint16(v))
	}
	if i.palette != nil {
		const hasColors = 0x80
		size := max(bits.Len(uint(len(colors)-1)), 1)
		data = append(data, byte(hasColors|size-1))
		for len(colors) < 1<<size {
			colors = append(colors, opaqueWhite)
		}
		data = appendColors(data, colors)
	} else {
		data = append(data, 0)
	}

	const codeBits, largestBlock = 8, 255
	data = append(data, codeBits)
	e.compressor.Reset(false, e.compressed)
	for y := range i.height {
		row := picture.Row(f, 0, i.top+y)[i.left:][:i.width]
		if i.usesPrevious {
			row = hideSame(e.row[:i.width], row, picture.Row(e.previous, 0, i.top+y)[i.left:], byte(i.transparent))
		}
		if i.palette != nil {
			for x, v := range row {
				e.row[x] = numbers[v]
			}
			row = e.row[:i.width]
		}
		e.compressor.Write(row)
	}
	e.compressed = e.compressor.Finish()
	for block := range slices.Chunk(e.compressed, largestBlock) {
		data = append(append(data, byte(len(block))), block...)
	}
	return append(data, 0)
}

// hideSame returns a row in which the pixels that do not change are transparent.
//
// Parameters:
//   - dst: the memory for the row.
//   - row: the pixels.
//   - old: the pixels of the previous picture.
//   - transparent: the transparent color.
func hideSame(dst, row, old []byte, transparent byte) []byte {
	dst, old = dst[:len(row)], old[:len(row)]
	for x, v := range row {
		if v == old[x] {
			v = transparent
		}
		dst[x] = v
	}
	return dst
}

// image contains the properties of an image.
type image struct {
	rectangle
	disposal     disposal
	transparent  int      // The transparent color, or noColor.
	palette      []uint32 // The palette of the image, or nil if it uses that of the file.
	usesPrevious bool     // The pixels that do not change are transparent.
}

// crop removes the rows and the columns at the edges that are not necessary. It keeps a minimum of one row and one column.
//
// Parameters:
//   - isEmpty: tells if an area is not necessary.
func (i *image) crop(isEmpty func(area rectangle) bool) {
	r := &i.rectangle
	for r.height > 1 && isEmpty(rectangle{r.left, r.top, r.width, 1}) {
		r.top++
		r.height--
	}
	for r.height > 1 && isEmpty(rectangle{r.left, r.top + r.height - 1, r.width, 1}) {
		r.height--
	}
	for r.width > 1 && isEmpty(rectangle{r.left, r.top, 1, r.height}) {
		r.left++
		r.width--
	}
	for r.width > 1 && isEmpty(rectangle{r.left + r.width - 1, r.top, 1, r.height}) {
		r.width--
	}
}

// cropTransparent removes the edges that have only transparent pixels.
//
// Parameters:
//   - f: the picture.
func (i *image) cropTransparent(f *avutil.Frame) {
	i.crop(func(area rectangle) bool {
		for y := range area.height {
			for _, v := range picture.Row(f, 0, area.top+y)[area.left:][:area.width] {
				if int(v) != i.transparent {
					return false
				}
			}
		}
		return true
	})
}

// sameArea tells if two pictures have the same pixels in an area.
//
// Parameters:
//   - a, b: the pictures.
//   - area: the area.
func sameArea(a, b *avutil.Frame, area rectangle) bool {
	for y := area.top; y < area.top+area.height; y++ {
		if !bytes.Equal(picture.Row(a, 0, y)[area.left:][:area.width], picture.Row(b, 0, y)[area.left:][:area.width]) {
			return false
		}
	}
	return true
}

// findTransparent returns the color with the smallest alpha value, or noColor if all colors are almost opaque.
//
// Parameters:
//   - palette: the colors.
func findTransparent(palette []uint32) int {
	const limit = 128
	found, smallest := noColor, uint32(limit)
	for i, c := range palette {
		if c>>24 < smallest {
			found, smallest = i, c>>24
		}
	}
	return found
}

// findFreeColor returns the first color that has no pixels, or noColor.
//
// Parameters:
//   - f: the picture.
//   - area: the area to examine.
func findFreeColor(f *avutil.Frame, area rectangle) int {
	var used [256]bool
	for y := range area.height {
		for _, v := range picture.Row(f, 0, area.top+y)[area.left:][:area.width] {
			used[v] = true
		}
	}
	return slices.Index(used[:], false)
}

// shrink removes the colors from a palette that are there more than one time.
//
// Parameters:
//   - palette: the colors.
//   - transparent: a color that must stay, or noColor.
//
// The second result gives the new number of each color.
func shrink(palette []uint32, transparent int) (colors []uint32, numbers [256]byte) {
	hidden := noColor // The new number of the transparent color.
	for i, c := range palette {
		at := noColor
		for k, other := range colors {
			if other == c && k != hidden && i != transparent {
				at = k
				break
			}
		}
		if at == noColor {
			at = len(colors)
			colors = append(colors, c)
		}
		if i == transparent {
			hidden = at
		}
		numbers[i] = byte(at)
	}
	return colors, numbers
}
