// IFF bitmap decoder
// Copyright (c) 2010 Peter Ross <pross@xvid.org>
// Copyright (c) 2010 Sebastian Vater <cdgs.basty@googlemail.com>
// Copyright (c) 2016 Paul B Mahol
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

// Ported to Go from libavcodec/iff.c in FFmpeg 9.1.

// Package iff decodes the bitmaps and the animations of the Amiga computer: ACBM, ANIM, DEEP, ILBM, PBM, RGB8 and RGBN.
package iff

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the types of the files.
const (
	tagACBM = "ACBM"
	tagANIM = "ANIM"
	tagDEEP = "DEEP"
	tagILBM = "ILBM"
	tagPBM  = "PBM "
	tagRGB8 = "RGB8"
	tagRGBN = "RGBN"
)

// These are the methods of the transparency.
const (
	maskNone  = iota // All pixels are opaque.
	maskPlane        // One more bit plane has the opaque pixels.
	maskColor        // One color is transparent.
)

// These are the types of compression for a complete picture. An animation has more types.
const (
	compressionNone     = 0
	compressionRuns     = 1
	compressionVertical = 2
	compressionRGB      = 4
	compressionDelta    = 5
)

// decoder decodes the pictures of one file.
type decoder struct {
	picture.Base
	compression  int // The low byte is for complete pictures. The high byte is for changes in an animation.
	depth        int // The number of bit planes.
	holdBits     int // The number of bits of a color in the mode "hold and modify", or 0.
	isHalf       bool
	transparency int
	masking      int
	deltas       [16]int16 // The differences for [compressionDelta].
	planeSize    int       // The number of bytes in one row of a bit plane.
	isStarted    bool

	plane       []byte // One row of a bit plane, or a complete bit plane for [compressionVertical].
	codes       []byte // One row of codes for the mode "hold and modify".
	ham         hamTable
	maskPalette []uint32
	indexes     []byte // One row of indexes for maskPalette.
	animation   animation
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "iff_ilbm", Name: "iff", LongName: "IFF ACBM/ANIM/DEEP/ILBM/PBM/RGB8/RGBN"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			d := &decoder{Base: picture.NewBase(stream), depth: stream.BitsPerCodedSample}
			if err := d.selectFormat(); err != nil {
				return nil, err
			}
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			d.planeSize = (stream.Width + 15) / 16 * 2
			d.plane = make([]byte, d.planeSize*stream.Height)
			d.codes = make([]byte, d.planeSize*8)
			if d.Tag() == tagANIM {
				d.animation.size = (stream.Width + 1) &^ 1 * stream.Height * d.depth
			}
			if err := d.readHeader(); err != nil {
				return nil, err
			}
			if d.Tag() == tagANIM {
				if d.animation.size == 0 {
					return nil, picture.Invalid("number of bit planes")
				}
				d.animation.start(d.planeSize, d.depth, stream.Height)
			}
			return d, nil
		})
}

// colors returns the colors in the header of the stream, with 3 bytes for each.
func (d *decoder) colors() []byte {
	data := d.Stream.Extradata
	if len(data) < 2 {
		return nil
	}
	return data[min(int(binary.BigEndian.Uint16(data)), len(data)):]
}

// selectFormat finds the pixel format from the number of bits in a pixel and from the type of the file.
func (d *decoder) selectFormat() error {
	bits, tag := d.Stream.BitsPerCodedSample, d.Tag()
	format := &d.Stream.PixelFormat
	switch {
	case bits < 8 || bits == 8 && len(d.colors()) != 0:
		*format = avutil.PixelFormatPAL8
	case bits == 8:
		*format = avutil.PixelFormatGRAY8
	case bits > 32:
		return picture.Invalid("number of bits in a pixel")
	case tag == tagRGB8:
		*format = avutil.PixelFormatBGRA
	case tag == tagRGBN:
		*format = avutil.PixelFormatRGB444LE
	case tag == tagDEEP:
		// The file reader selects the format.
		switch *format {
		case avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatBGRA, avutil.PixelFormatARGB, avutil.PixelFormatABGR:
		default:
			return picture.Unsupported("pixel format")
		}
	case bits == 24:
		*format = avutil.PixelFormatRGB0
	case bits == 32:
		*format = avutil.PixelFormatRGBA
	default:
		return picture.Unsupported("number of bits in a pixel")
	}
	return nil
}

// readHeader reads the header that the file reader made.
func (d *decoder) readHeader() error {
	const fullSize = 41
	r := bitio.NewBytes(d.Stream.Extradata)
	size := int(r.Big16())
	if size < 2 || size > len(d.Stream.Extradata) {
		return picture.Invalid("size of the header")
	}
	if size < fullSize {
		return nil
	}
	d.compression, d.depth, d.holdBits = int(r.Byte()), int(r.Byte()), int(r.Byte())
	d.isHalf, d.transparency, d.masking = r.Byte() != 0, int(r.Big16()), int(r.Byte())
	for i := range d.deltas {
		d.deltas[i] = int16(r.Big16())
	}
	if d.holdBits != 0 {
		expected := 4
		if d.depth > 6 {
			expected = 6
		}
		if d.depth > 8 || d.holdBits != expected {
			return picture.Invalid("number of bits in a color")
		}
	}
	switch d.masking {
	case maskPlane:
		if d.depth >= 8 && d.holdBits == 0 {
			if d.depth > 16 {
				return picture.Invalid("number of bit planes")
			}
			d.Stream.PixelFormat = avutil.PixelFormatBGRA
			d.maskPalette = make([]uint32, 2<<d.depth)
			d.indexes = make([]byte, 4*d.Stream.Width)
		}
		d.depth++
	case maskNone, maskColor:
	default:
		return picture.Unsupported("type of transparency")
	}
	if d.depth == 0 || d.depth > 32 {
		return picture.Invalid("number of bit planes")
	}
	if size := d.animation.size; size != 0 && d.planeSize*d.depth*d.Stream.Height > size {
		return picture.Invalid("number of bit planes")
	}
	if d.holdBits != 0 {
		d.ham.start(d.hamColors(), d.holdBits)
		d.ham.addMask(d.depth, d.masking == maskPlane)
	}
	return nil
}

// hamColors returns the colors of the header for the mode "hold and modify". Without colors in the header, it returns shades of gray.
func (d *decoder) hamColors() []uint32 {
	colors, data := make([]uint32, 1<<d.holdBits), d.colors()
	isGray := len(data) < 3
	for i := range colors {
		if isGray {
			colors[i] = uint32(i*255>>d.holdBits)*0x010101 | picture.Opaque
		} else if len(data) >= 3 {
			colors[i] = uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16 | picture.Opaque
			data = data[3:]
		}
	}
	return colors
}

// readPalette writes the palette of the header.
//
// Parameters:
//   - palette: the palette.
func (d *decoder) readPalette(palette []uint32) error {
	bits, data := d.Stream.BitsPerCodedSample, d.colors()
	count := min(len(data)/3, 1<<bits)
	if count > 0 {
		for i := range count {
			palette[i] = uint32(data[3*i])<<16 | uint32(data[3*i+1])<<8 | uint32(data[3*i+2]) | picture.Opaque
		}
		if d.isHalf && count >= 32 {
			// The mode "extra half brite" adds 32 colors that have half of the brightness.
			for i := range 32 {
				palette[i+32] = palette[i]&0xFEFEFE>>1 | picture.Opaque
			}
			count = max(count, 64)
		}
	} else {
		count = 1 << bits
		for i := range count {
			palette[i] = uint32(i*255>>bits)*0x010101 | picture.Opaque
		}
	}
	const transparent = ^uint32(picture.Opaque)
	switch {
	case d.masking == maskPlane:
		if 1<<bits < count {
			return picture.Unsupported("transparency")
		}
		copy(palette[1<<bits:], palette[:count])
		for i := range count {
			palette[i] &= transparent
		}
	case d.masking == maskColor && d.transparency < 1<<bits:
		palette[d.transparency] &= transparent
	}
	return nil
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	isAnimation := d.Tag() == tagANIM
	if isAnimation {
		if err := d.readChunks(&r); err != nil {
			return nil, err
		}
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	isPalette := f.PixelFormat == avutil.PixelFormatPAL8
	if bits := d.Stream.BitsPerCodedSample; !d.isStarted && bits <= 8 {
		if d.maskPalette != nil {
			err = d.readPalette(d.maskPalette)
		} else if isPalette && (bits < 8 || d.masking != maskPlane) {
			err = d.readPalette(picture.Palette(f))
			if isAnimation && err == nil && d.compression <= 0xFF {
				copy(d.animation.palette[:], picture.Palette(f))
			}
		}
	} else if isAnimation && isPalette {
		copy(picture.Palette(f), d.animation.palette[:])
	}
	if err == nil {
		d.isStarted = true
		if d.compression <= 0xFF {
			err = d.readComplete(f, r.Rest())
		} else {
			err = d.readChange(f, r.Rest())
		}
	}
	if err != nil {
		f.Release()
		return nil, err
	}
	if f.Key, f.Picture = packet.Key, avutil.PictureP; packet.Key {
		f.Picture = avutil.PictureI
	}
	return f, nil
}

// readComplete reads a picture that does not use the last picture.
//
// Parameters:
//   - f: the new picture. All its pixels are 0.
//   - data: the data of the picture.
func (d *decoder) readComplete(f *avutil.Frame, data []byte) error {
	tag, r := d.Tag(), bitio.NewBytes(data)
	isIndexed := f.PixelFormat == avutil.PixelFormatPAL8 || f.PixelFormat == avutil.PixelFormatGRAY8
	is32 := f.PixelFormat.Descriptor().BitsPerPixel() == 32
	isRuns := d.compression == compressionRuns
	switch {
	case d.compression > compressionRuns:
		switch {
		case d.compression == compressionVertical && tag == tagILBM && f.PixelFormat == avutil.PixelFormatPAL8:
			d.readVertical(f, &r)
		case d.compression == compressionRGB && tag == tagRGB8 && f.PixelFormat == avutil.PixelFormatBGRA:
			readRGB8(f, &r)
		case d.compression == compressionRGB && tag == tagRGBN && f.PixelFormat == avutil.PixelFormatRGB444LE:
			readRGBN(f, &r)
		case d.compression == compressionDelta && tag == tagDEEP && is32:
			readDeepDeltas(f, data, &d.deltas)
		default:
			return picture.Unsupported("type of compression")
		}
	case tag == tagACBM && (isIndexed || d.holdBits != 0):
		d.readPlanes(f, data)
	case tag == tagDEEP && isRuns && is32:
		readDeepRuns(f, &r)
	case tag == tagDEEP && !isRuns:
		readDeep(f, &r)
	case tag == tagPBM && (isIndexed || d.holdBits != 0):
		d.readBytes(f, &r, isIndexed)
	case tag == tagILBM, tag == tagANIM:
		d.readRows(f, &r, isIndexed)
	default:
		return picture.Unsupported("type of picture")
	}
	if tag == tagANIM {
		d.animation.copyPicture()
	}
	return nil
}

// readRuns reads bytes with the ByteRun1 compression. It sets the bytes after the end of the data to 0.
//
// Parameters:
//   - dst: the bytes.
//   - r: the data.
func readRuns(dst []byte, r *bitio.Bytes) {
	for len(dst) > 0 && r.Left() > 0 {
		var count int
		if code := int(int8(r.Byte())); code >= 0 {
			count = min(code+1, len(dst), r.Left())
			copy(dst, r.Next(code+1))
		} else if code > -128 {
			count = min(1-code, len(dst))
			value := r.Byte()
			for i := range count {
				dst[i] = value
			}
		}
		dst = dst[count:]
	}
	clear(dst)
}

// readRows reads a picture that has one row of each bit plane, then the next row of each bit plane.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
//   - isIndexed: a pixel is one byte.
func (d *decoder) readRows(f *avutil.Frame, r *bitio.Bytes, isIndexed bool) {
	isMasked := d.maskPalette != nil && d.compression == compressionRuns && d.Stream.BitsPerCodedSample <= 8
	kept := d.animation.pictures[0] // This is empty if the file is not an animation.
	if d.compression == compressionNone {
		copy(kept, r.Rest())
	}
	for y := range f.Height {
		row := picture.Row(f, 0, y)
		pixels := row[:min(4*f.Width, len(row))]
		switch {
		case isIndexed:
			pixels = row[:f.Width]
		case isMasked:
			pixels = d.indexes
			clear(pixels)
		case d.holdBits != 0:
			pixels = d.codes
			clear(pixels)
		}
		isWide := !isIndexed && (isMasked || d.holdBits == 0)
		for i := range d.depth {
			var plane []byte
			if d.compression == compressionNone {
				plane = r.Next(d.planeSize)
			} else {
				plane = d.plane[:d.planeSize]
				readRuns(plane, r)
				if !isWide {
					kept = kept[copy(kept, plane):]
				}
			}
			if isWide {
				addWidePlane(pixels, plane, i)
			} else if i < 8 {
				picture.AddPlane(pixels, plane, i)
			}
		}
		switch {
		case isIndexed:
		case isMasked:
			for x := range f.Width {
				index := binary.LittleEndian.Uint32(pixels[4*x:])
				binary.LittleEndian.PutUint32(row[4*x:], d.maskPalette[index])
			}
		case d.holdBits != 0:
			d.ham.paint(row, d.codes[:f.Width])
		}
	}
}

// addWidePlane sets one bit of each pixel in a row. The other bits do not change.
//
// Parameters:
//   - dst: the pixels, with 32 bits for each.
//   - src: the bits. The high bit of the first byte is for the first pixel.
//   - plane: the number of the bit in the pixels.
func addWidePlane(dst, src []byte, plane int) {
	at, bit := plane>>3&3, byte(1)<<(plane&7)
	for x := 0; 4*x < len(dst) && x>>3 < len(src); x++ {
		if src[x>>3]<<(x&7)&0x80 != 0 {
			dst[4*x+at] |= bit
		}
	}
}

// readPlanes reads a picture that has one complete bit plane after the other one.
//
// Parameters:
//   - f: the picture.
//   - data: the data.
func (d *decoder) readPlanes(f *avutil.Frame, data []byte) {
	isIndexed := f.PixelFormat == avutil.PixelFormatPAL8 || f.PixelFormat == avutil.PixelFormatGRAY8
	r := bitio.NewBytes(data)
	for y := range f.Height {
		row := picture.Row(f, 0, y)
		pixels := d.codes
		if isIndexed {
			pixels = row[:f.Width]
		} else {
			clear(pixels)
		}
		for i := range min(d.depth, 8) {
			r.Seek((i*f.Height + y) * d.planeSize)
			picture.AddPlane(pixels, r.Next(d.planeSize), i)
		}
		if !isIndexed {
			d.ham.paint(row, d.codes[:f.Width])
		}
	}
}

// readBytes reads a picture that has one byte for each pixel.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
//   - isIndexed: the byte is the color of the pixel. If not, it is a code of the mode "hold and modify".
func (d *decoder) readBytes(f *avutil.Frame, r *bitio.Bytes, isIndexed bool) {
	for y := range f.Height {
		row := picture.Row(f, 0, y)
		pixels := d.codes[:f.Width]
		if isIndexed {
			pixels = row[:f.Width]
		}
		if d.compression == compressionRuns {
			readRuns(pixels, r)
		} else if r.Left() == 0 {
			return
		} else {
			copy(pixels, r.Next(f.Width))
			r.Skip(f.Width & 1)
		}
		if !isIndexed {
			d.ham.paint(row, pixels)
		}
	}
}

// readVertical reads a picture with the ByteRun2 compression. A command writes words from the top to the bottom of a bit plane.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func (d *decoder) readVertical(f *avutil.Frame, r *bitio.Bytes) {
	for i := range d.depth {
		// If the header of a plane is not correct, the plane has the bits of the last plane.
		if commands, ok := readVerticalHeader(r); ok {
			d.readVerticalPlane(f.Height, commands, r)
		}
		if i < 8 {
			for y := range f.Height {
				picture.AddPlane(picture.Row(f, 0, y)[:f.Width], d.plane[y*d.planeSize:][:d.planeSize], i)
			}
		}
	}
}

// readVerticalHeader returns the commands of a bit plane. It returns false if the header is not correct.
//
// Parameters:
//   - r: the data. After the function, it is at the first word of the bit plane.
func readVerticalHeader(r *bitio.Bytes) ([]byte, bool) {
	if r.Big32() != 'V'<<24|'D'<<16|'A'<<8|'T' {
		return nil, false
	}
	r.Skip(4)
	count := int(r.Big16()) - 2
	if count < 0 || r.Left() < count {
		return nil, false
	}
	return r.Next(count), true
}

// readVerticalPlane reads one bit plane with the ByteRun2 compression.
//
// Parameters:
//   - height: the number of rows.
//   - commands: the commands.
//   - r: the words.
func (d *decoder) readVerticalPlane(height int, commands []byte, r *bitio.Bytes) {
	x, y := 0, 0
	for _, c := range commands {
		if x >= d.planeSize {
			return
		}
		command := int(int8(c))
		count := max(command, -command)
		if count < 2 && command >= 0 {
			count = int(r.Big16())
		}
		isRun := command > 0
		var word uint16
		if isRun {
			word = r.Big16()
		}
		for ; count > 0 && x < d.planeSize; count-- {
			if !isRun {
				// The two bytes are different reads, and thus the last byte of the data is correct.
				word = uint16(r.Byte())<<8 | uint16(r.Byte())
			}
			binary.BigEndian.PutUint16(d.plane[y*d.planeSize+x:], word)
			if y++; y >= height {
				x, y = x+2, 0
			}
		}
	}
}
