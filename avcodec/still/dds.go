// DDS pictures (DirectDraw)
// Copyright (C) 2015 Vittorio Giovara <vittorio.giovara@gmail.com>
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

// Ported to Go from libavcodec/dds.c in FFmpeg 9.1.

package still

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "dds", LongName: "DirectDraw Surface image decoder", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			return &ddsReader{Base: picture.NewBase(stream), threads: picture.ReadThreads(options), normals: 3}, nil
		})
}

// ddsChange is a change of the pixels after the decompression. It gets a group of four bytes.
type ddsChange func(d *ddsReader, p []byte)

// ddsReader decodes DDS files.
type ddsReader struct {
	picture.Base
	threads picture.Threads
	texture *texture.Format // The type of compression, or nil.
	normals int             // The position of the first component in a pixel with a normal vector.
	change  ddsChange       // The change for this picture. As in FFmpeg, it continues to be active for the next picture.

	hasPalette   bool
	bitsPerPixel uint32
}

// ddsTexture returns the function that prepares the decoder for a compressed picture.
//
// Parameters:
//   - format: the type of compression.
func ddsTexture(format *texture.Format) func(d *ddsReader) {
	return func(d *ddsReader) { d.setTexture(format) }
}

// ddsPixels returns the function that prepares the decoder for a picture without compression.
//
// Parameters:
//   - format: the pixel format.
func ddsPixels(format avutil.PixelFormat) func(d *ddsReader) {
	return func(d *ddsReader) { d.Stream.PixelFormat = format }
}

// setTexture sets the type of compression.
//
// Parameters:
//   - format: the type.
func (d *ddsReader) setTexture(format *texture.Format) {
	d.texture, d.normals = format, 3
	if format.BlockSize == 8 {
		d.normals = 0
	}
}

// ddsCodes gives the format for each code of four characters.
var ddsCodes = map[string]func(d *ddsReader){
	"DXT1": ddsTexture(texture.DXT1A),
	"DXT2": ddsTexture(texture.DXT2),
	"DXT3": ddsTexture(texture.DXT3),
	"DXT4": ddsTexture(texture.DXT4),
	"DXT5": ddsTexture(texture.DXT5),
	"RXGB": func(d *ddsReader) {
		d.setTexture(texture.DXT5)
		d.change = ddsSwap(0, 3)
	},
	"ATI1": ddsTexture(texture.RGTC1U),
	"BC4U": ddsTexture(texture.RGTC1U),
	"BC4S": ddsTexture(texture.RGTC1S),
	"ATI2": ddsTexture(texture.DXN3DC),
	"BC5U": ddsTexture(texture.RGTC2U),
	"BC5S": ddsTexture(texture.RGTC2S),
	"UYVY": ddsPixels(avutil.PixelFormatUYVY422),
	"YUY2": ddsPixels(avutil.PixelFormatYUYV422),
	"P8  ": func(d *ddsReader) {
		d.hasPalette = true
		d.Stream.PixelFormat = avutil.PixelFormatPAL8
	},
	"G1  ": ddsPixels(avutil.PixelFormatMONOBLACK),
}

// ddsNumbers gives the format for each range of numbers in the additional header of DirectX 10. The numbers with RGB colors are in
// ddsColorNumbers.
var ddsNumbers = []struct {
	first, last uint32
	set         func(d *ddsReader)
}{
	{9, 14, ddsPixels(avutil.PixelFormatBGRA64LE)},
	{27, 32, ddsPixels(avutil.PixelFormatBGRA)},
	{70, 72, ddsTexture(texture.DXT1A)},
	{73, 75, ddsTexture(texture.DXT3)},
	{76, 78, ddsTexture(texture.DXT5)},
	{79, 80, ddsTexture(texture.RGTC1U)},
	{81, 81, ddsTexture(texture.RGTC1S)},
	{82, 83, ddsTexture(texture.RGTC2U)},
	{84, 84, ddsTexture(texture.RGTC2S)},
	{85, 85, ddsPixels(avutil.PixelFormatRGB565LE)},
	{87, 88, ddsPixels(avutil.PixelFormatRGBA)},
	{90, 93, ddsPixels(avutil.PixelFormatRGBA)},
}

// ddsColorNumbers are the numbers that tell that the picture has usual RGB colors.
var ddsColorNumbers = [...]uint32{29, 72, 75, 78, 91, 93}

// ddsMasks are the bits of the components in a pixel.
type ddsMasks struct{ bits, r, g, b, a uint32 }

// ddsMaskFormats gives the pixel format for the bits of the components.
var ddsMaskFormats = map[ddsMasks]avutil.PixelFormat{
	{bits: 4}:                                    avutil.PixelFormatPAL8,
	{8, 0xFF, 0, 0, 0}:                           avutil.PixelFormatGRAY8,
	{8, 0, 0, 0, 0xFF}:                           avutil.PixelFormatGRAY8,
	{16, 0xFF, 0, 0, 0xFF00}:                     avutil.PixelFormatYA8,
	{16, 0xFF00, 0, 0, 0xFF}:                     avutil.PixelFormatYA8,
	{16, 0xFFFF, 0, 0, 0}:                        avutil.PixelFormatGRAY16LE,
	{16, 0x7C00, 0x3E0, 0x1F, 0}:                 avutil.PixelFormatRGB555LE,
	{16, 0x7C00, 0x3E0, 0x1F, 0x8000}:            avutil.PixelFormatRGB555LE,
	{16, 0xF800, 0x7E0, 0x1F, 0}:                 avutil.PixelFormatRGB565LE,
	{24, 0xFF0000, 0xFF00, 0xFF, 0}:              avutil.PixelFormatBGR24,
	{32, 0xFF0000, 0xFF00, 0xFF, 0}:              avutil.PixelFormatBGR0,
	{32, 0xFF, 0xFF00, 0xFF0000, 0}:              avutil.PixelFormatRGB0,
	{32, 0xFF0000, 0xFF00, 0xFF, 0xFF000000}:     avutil.PixelFormatBGRA,
	{32, 0xFF, 0xFF00, 0xFF0000, picture.Opaque}: avutil.PixelFormatRGBA,
}

// ddsSwap returns a change that swaps bytes.
//
// Parameters:
//   - pairs: the positions of two bytes for each swap.
func ddsSwap(pairs ...int) ddsChange {
	return func(_ *ddsReader, p []byte) {
		for i := 0; i < len(pairs); i += 2 {
			x, y := pairs[i], pairs[i+1]
			p[x], p[y] = p[y], p[x]
		}
	}
}

// ddsSwaps gives the sequence of the components for the texts that some programs write in place of the number of bits.
var ddsSwaps = map[string]ddsChange{
	"A2XY": ddsSwap(0, 1),
	"xGBR": ddsSwap(2, 3, 0, 3),
	"xRBG": ddsSwap(1, 3, 0, 3),
	"RBxG": ddsSwap(1, 3, 2, 3),
	"RGxB": ddsSwap(2, 3),
	"RxBG": ddsSwap(1, 3),
	"xGxR": ddsSwap(1, 3, 0, 3, 0, 1),
	"A2D5": (*ddsReader).restoreNormal,
}

// restoreNormal calculates the third component of a normal vector.
//
// Parameters:
//   - p: the pixel.
func (d *ddsReader) restoreNormal(p []byte) {
	x := p[d.normals]
	p[0], p[2], p[3] = x, uint8(texture.Normal(int(x), int(p[1]))), 255
}

// multiplyAlpha multiplies the colors of a pixel with its alpha value.
//
// Parameters:
//   - p: the pixel.
func (d *ddsReader) multiplyAlpha(p []byte) {
	for i := range 3 {
		p[i] = uint8(int(p[i]) * int(p[3]) / 255)
	}
	p[3] = 255
}

// convertDifferences converts a pixel with a brightness and two color differences.
//
// Parameters:
//   - p: the pixel.
func (d *ddsReader) convertDifferences(p []byte) {
	alpha, green, orange, luma := p[0], int(p[1])-128, int(p[2])-128, int(p[3])
	p[0] = uint8(texture.Clip(luma + orange - green))
	p[1] = uint8(texture.Clip(luma + green))
	p[2] = uint8(texture.Clip(luma - orange - green))
	p[3] = alpha
}

// readFormat reads the part of the header with the pixel format.
//
// Parameters:
//   - r: the file at the position of the reserved fields.
func (d *ddsReader) readFormat(r *bitio.Bytes) error {
	const (
		flagCode    = 1 << 2
		flagPalette = 1 << 5
		flagNormals = 1 << 31
	)
	r.Skip(3 * 4)
	program := string(r.Next(4)) // Some programs write their own mark here.
	r.Skip(7 * 4)
	if r.Little32() != 32 {
		return picture.Invalid("size of the DDS pixel format")
	}
	flags, code := r.Little32(), string(r.Next(4))
	hasCode, hasNormals := flags&flagCode != 0, flags&flagNormals != 0
	var masks ddsMasks
	masks.bits, masks.r, masks.g, masks.b, masks.a = r.Little32(), r.Little32(), r.Little32(), r.Little32(), r.Little32()
	r.Skip(5 * 4)
	d.bitsPerPixel, d.texture = masks.bits, nil
	d.hasPalette = flags&flagPalette != 0 && !hasCode
	switch {
	case hasCode:
		d.Stream.PixelFormat = avutil.PixelFormatRGBA
		if code == "DX10" {
			if err := d.readNumber(r); err != nil {
				return err
			}
		} else if set := ddsCodes[code]; set != nil {
			set(d)
		} else {
			return picture.Invalid("DDS code")
		}
		switch {
		case code == "RXGB":
			hasNormals = false
		case code == "DXT5" && program == "YCG1":
			d.texture = texture.DXT5Y
		case code == "DXT5" && program == "YCG2":
			d.texture = texture.DXT5YS
		}
	case d.hasPalette:
		if masks.bits != 8 {
			return picture.Invalid("DDS palette")
		}
		d.Stream.PixelFormat = avutil.PixelFormatPAL8
	default:
		format, ok := ddsMaskFormats[masks]
		if !ok {
			return picture.Invalid("DDS pixel format")
		}
		d.Stream.PixelFormat = format
		if masks.r == 0xFF00 {
			d.change = ddsSwap(0, 1, 2, 3) // The alpha value is before the brightness.
		}
	}
	switch {
	case program == "AEXP":
		d.change = (*ddsReader).multiplyAlpha
	case hasNormals:
		d.change = (*ddsReader).restoreNormal
	case program == "YCG1" && d.texture == nil:
		d.change = (*ddsReader).convertDifferences
	}
	bitsText := string([]byte{byte(masks.bits), byte(masks.bits >> 8), byte(masks.bits >> 16), byte(masks.bits >> 24)})
	if change := ddsSwaps[bitsText]; change != nil {
		d.change = change
	}
	return nil
}

// readNumber reads the additional header of DirectX 10.
//
// Parameters:
//   - r: the file at the position of the header.
func (d *ddsReader) readNumber(r *bitio.Bytes) error {
	number := r.Little32()
	r.Skip(4 * 4)
	for _, n := range ddsColorNumbers {
		if n == number {
			d.Stream.Color.Space = avutil.SpaceRGB
		}
	}
	for _, n := range ddsNumbers {
		if number >= n.first && number <= n.last {
			n.set(d)
			return nil
		}
	}
	return picture.Invalid("DDS format number")
}

// ReadPicture implements [picture.Reader].
func (d *ddsReader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r := bitio.NewBytes(packet.Data)
	if r.Left() < 128 || string(r.Next(4)) != "DDS " || r.Little32() != 124 {
		return nil, picture.Invalid("DDS header")
	}
	r.Skip(4)
	height, width := int(int32(r.Little32())), int(int32(r.Little32()))
	if err := d.SetSize(width, height); err != nil {
		return nil, err
	}
	r.Skip(3 * 4)
	if err := d.readFormat(&r); err != nil {
		return nil, err
	}
	f, err := d.NewBlockFrame(width, height)
	if err != nil {
		return nil, err
	}
	if err := d.readPixels(f, &r); err != nil {
		f.Release()
		return nil, err
	}
	if d.change != nil {
		// The change also uses the padding of a row, because it can have a different number of bytes in a pixel.
		for y := range height {
			for row := picture.Row(f, 0, y); len(row) >= 4; row = row[4:] {
				d.change(d, row[:4])
			}
		}
	}
	return f, nil
}

// readPixels reads the pixels and the palette.
//
// Parameters:
//   - f: the picture.
//   - r: the file at the position of the data.
func (d *ddsReader) readPixels(f *avutil.Frame, r *bitio.Bytes) error {
	if d.texture != nil {
		columns, rows := (f.Width+texture.Size-1)/texture.Size, (f.Height+texture.Size-1)/texture.Size
		if r.Left() < columns*rows*d.texture.BlockSize {
			return picture.Invalid("size of the DDS image")
		}
		d.texture.Unpack(f.Data[0], f.Linesize[0], r.Rest(), columns, rows, d.threads)
		return nil
	}
	isSmall := !d.hasPalette && d.bitsPerPixel == 4 && f.PixelFormat == avutil.PixelFormatPAL8
	if d.hasPalette || isSmall {
		count := 256
		if isSmall {
			count = 16
		}
		colors := make([]byte, count*4)
		r.Read(colors)
		palette := picture.Palette(f)
		for i := range count {
			c := colors[i*4:]
			palette[i] = uint32(c[3])<<24 | uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2])
		}
	}
	if isSmall {
		if r.Left() < f.Width*f.Height/2 {
			return picture.Invalid("size of the DDS image")
		}
		for y := range f.Height {
			row := picture.Row(f, 0, y)
			for x := 0; x < f.Width; x += 2 {
				v := r.Byte()
				row[x], row[x+1] = v&15, v>>4
			}
		}
		return nil
	}
	sizes, err := avutil.ImageLinesizes(f.PixelFormat, f.Width)
	if err != nil {
		return err
	}
	if r.Left() < f.Height*sizes[0] {
		return picture.Invalid("size of the DDS image")
	}
	for y := range f.Height {
		r.Read(picture.Row(f, 0, y)[:sizes[0]])
	}
	return nil
}
