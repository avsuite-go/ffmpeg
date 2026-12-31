// Common parts of the decoders for old computer games
// Copyright (C) 2007 Nicholas Tung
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

// Ported to Go from libavcodec/bethsoftvideo.c in FFmpeg 9.1.

// Package gamevideo decodes the videos of old computer games. Most of them use a palette. It also encodes RoQ.
package gamevideo

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// screen is the common part of the decoders. It has the memory of the graphics card: the pixels, usually with one byte for each, and
// the palette. A packet changes this memory, thus the changes before an error stay.
type screen struct {
	picture.Base
	pixels  []byte
	palette [256]uint32
	stride  int // The distance between two rows in bytes.
}

// newScreen makes a black screen.
//
// Parameters:
//   - stream: the parameters of the stream. The size must be correct.
func newScreen(stream *avcodec.Parameters) screen {
	s := screen{Base: picture.NewBase(stream), pixels: make([]byte, stream.Width*stream.Height), stride: stream.Width}
	s.Stream.PixelFormat = avutil.PixelFormatPAL8
	return s
}

// newPaddedScreen makes a black screen with padding, for the codecs that can copy pixels from the padding. The padding is the same as
// in the C version: the size of a row is a multiple of 64 bytes, and there are complete blocks of 8 rows.
//
// Parameters:
//   - stream: the parameters of the stream.
//   - format: the pixel format.
//   - size: the number of bytes in a pixel.
func newPaddedScreen(stream *avcodec.Parameters, format avutil.PixelFormat, size int) screen {
	s := screen{Base: picture.NewBase(stream), stride: (stream.Width*size + 63) &^ 63}
	s.Stream.PixelFormat = format
	s.pixels = make([]byte, (stream.Height+7)&^7*s.stride)
	return s
}

// register adds a decoder.
//
// Parameters:
//   - id, name, longName: the codec, and the names of the decoder.
//   - width, height: the size of the pictures if the codec has only one size, or 0.
//   - open: makes the decoder. The size of the stream is correct.
func register(id avcodec.ID, name, longName string, width, height int, open func(stream *avcodec.Parameters) (picture.Reader, error)) {
	picture.Register(avcodec.Descriptor{ID: id, Name: name, LongName: longName},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			copied := *stream
			if width != 0 {
				copied.Width, copied.Height = width, height
			}
			if err := avutil.CheckImageSize(copied.Width, copied.Height); err != nil {
				return nil, err
			}
			return open(&copied)
		})
}

// row returns a row of pixels.
//
// Parameters:
//   - y: the number of the row.
func (s *screen) row(y int) []byte { return s.pixels[y*s.stride:][:s.stride] }

// show copies the screen to a new frame.
func (s *screen) show() (*avutil.Frame, error) {
	f, err := s.NewFrame()
	if err != nil {
		return nil, err
	}
	for y := range f.Height {
		copy(picture.Row(f, 0, y), s.row(y))
	}
	if f.PixelFormat == avutil.PixelFormatPAL8 {
		copy(picture.Palette(f), s.palette[:])
	}
	return f, nil
}

// showAs does the same as show, and it sets the type of the frame.
//
// Parameters:
//   - isKey: the frame does not depend on other frames.
func (s *screen) showAs(isKey bool) (*avutil.Frame, error) {
	f, err := s.show()
	if err != nil {
		return nil, err
	}
	if f.Key, f.Picture = isKey, avutil.PictureP; isKey {
		f.Picture = avutil.PictureI
	}
	return f, nil
}

// sixBits converts a color with 6 bits for each component to a color with 8 bits for each component. If a component has a larger
// value, its high bits go into the next component, as in the C version.
//
// Parameters:
//   - v: the color. Each component has one byte.
func sixBits(v uint32) uint32 {
	color := v<<2 | picture.Opaque
	return color | color>>6&0x030303
}

// repeat copies pixels from a position before the current one. If the two parts overlap, the pixels repeat.
//
// Parameters:
//   - pixels: the pixels.
//   - at: the current position.
//   - offset: the distance to the first pixel.
//   - count: the number of pixels.
func repeat(pixels []byte, at, offset, count int) {
	if offset >= count {
		copy(pixels[at:at+count], pixels[at-offset:])
		return
	}
	for i := at; i < at+count; i++ {
		pixels[i] = pixels[i-offset]
	}
}

// fill sets all pixels to one color.
//
// Parameters:
//   - dst: the pixels.
//   - color: the color.
func fill(dst []byte, color byte) {
	for i := range dst {
		dst[i] = color
	}
}

// readZeros copies bytes from a packet. The bytes after the end of the packet are zero.
//
// Parameters:
//   - r: the packet.
//   - dst: the destination.
func readZeros(r *bitio.Bytes, dst []byte) { clear(dst[r.Read(dst):]) }
