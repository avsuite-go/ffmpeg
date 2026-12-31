// PNG image format
// Copyright (c) 2003 Fabrice Bellard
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

// Ported to Go from libavcodec/pngenc.c in FFmpeg 9.1.
// Ported to Go from libavcodec/pngenc.c in FFmpeg 9.1.

package png

import (
	"bytes"
	"errors"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// animationEncoder compresses the pictures of an animation. Each image contains only the area that changes.
//
// There are several methods to make a picture from the pictures before it. The encoder examines all methods and uses the one
// with the smallest image. The method also depends on the chunk fcTL of the previous image. Thus an image must wait for the
// next picture.
type animationEncoder struct {
	*settings
	first     *imageWriter
	attempts  []*attempt
	sequence  int      // The number of the next chunk fcTL or fdAT.
	palette   []uint32 // The colors of all pictures, or nil if the format has no palette.
	extradata []byte   // The chunks before the first image. It is nil after the program has them.

	last   *avutil.Frame // The last picture, or nil if there is none.
	image  storedImage   // The image that makes the last picture.
	before *avutil.Frame // The picture that the last image changed. It is nil for the first image.
}

// storedImage is an image that waits for the next picture.
type storedImage struct {
	animation
	sequence int
	data     []byte // The chunks with the image data.
}

// attempt is one method to make a picture. Different goroutines examine the methods at the same time.
type attempt struct {
	disposal disposal
	blend    bool
	writer   *imageWriter
	image    *avutil.Frame // The memory for the image. The size changes with each picture.
	area     area
	possible bool
}

// newAnimationEncoder makes the encoder for APNG.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func newAnimationEncoder(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
	s, err := readSettings(frames, o)
	if err != nil {
		return nil, err
	}
	s.stream.ID = "apng"
	return &animationEncoder{settings: s, first: newImageWriter(s)}, nil
}

// Parameters implements [avcodec.Encoder].
func (e *animationEncoder) Parameters() *avcodec.Parameters { return &e.stream }

// Close implements [avcodec.Closer].
func (e *animationEncoder) Close() {
	e.setLast(nil, nil)
	for _, a := range e.attempts {
		a.image.Release()
	}
	e.attempts = nil
}

// setLast replaces the pictures.
//
// Parameters:
//   - last, before: the pictures, or nil. The encoder releases them later.
func (e *animationEncoder) setLast(last, before *avutil.Frame) {
	for _, old := range []*avutil.Frame{e.last, e.before} {
		if old != nil {
			old.Release()
		}
	}
	e.last, e.before = last, before
}

// Encode implements [avcodec.Encoder].
func (e *animationEncoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if f == nil {
		if e.last == nil {
			return nil
		}
		e.image.disposal = disposeNothing
		err := e.emitLast(emit)
		e.setLast(nil, nil)
		return err
	}
	if f.Width != e.width || f.Height != e.height || f.PixelFormat != e.stream.PixelFormat {
		return picture.Unsupported("change of the format of the pictures")
	}
	if e.last == nil {
		return e.encodeFirst(f)
	}
	if e.palette != nil && !slices.Equal(e.palette, picture.Palette(f)[:256]) {
		return errors.New("the pictures have different palettes, and APNG permits only one palette")
	}
	image, before, err := e.findImage(f)
	if err != nil {
		return err
	}
	if err := e.emitLast(emit); err != nil {
		before.Release()
		return err
	}
	e.image = image
	e.setLast(f.Share(), before)
	return nil
}

// encodeFirst compresses the first picture, and makes the chunks before it.
//
// Parameters:
//   - f: the frame.
func (e *animationEncoder) encodeFirst(f *avutil.Frame) error {
	if e.color == paletted {
		e.palette = slices.Clone(picture.Palette(f)[:256])
	}
	var headers chunkWriter
	headers.addHeaders(e.settings, f)
	e.extradata = headers.data
	e.first.addImage(f)
	e.image = storedImage{animation: animation{area: area{0, 0, f.Width, f.Height}}, data: e.first.data}
	e.first, e.sequence = nil, 1
	e.setLast(f.Share(), nil)
	return nil
}

// emitLast gives the packet with the last picture to the program.
//
// Parameters:
//   - emit: gets the packet.
func (e *animationEncoder) emitLast(emit func(*avcodec.Packet) error) error {
	i := &e.image
	var control chunkWriter
	operation := byte(0)
	if i.blend {
		operation = 1
	}
	// The muxer writes the time to show the image.
	control.add("fcTL", big32(i.sequence, i.area.width, i.area.height, i.area.x, i.area.y), []byte{0, 0, 0, 0, byte(i.disposal), operation})

	var p avcodec.Packet
	defer p.Release()
	p.Allocate(len(control.data) + len(i.data))
	copy(p.Data[copy(p.Data, control.data):], i.data)
	p.SetTimes(e.last)
	p.Key = false // As in FFmpeg.
	if e.extradata != nil {
		p.SideData.Set(avcodec.SideNewExtradata, e.extradata)
		e.extradata = nil
	}
	return emit(&p)
}

// findImage finds the smallest image that makes a picture. It also selects the disposal of the last image.
//
// Parameters:
//   - f: the picture.
//
// The second result is the picture that the image changes.
func (e *animationEncoder) findImage(f *avutil.Frame) (storedImage, *avutil.Frame, error) {
	if e.attempts == nil {
		if err := e.newAttempts(); err != nil {
			return storedImage{}, nil, err
		}
	}
	old, err := e.dispose()
	if err != nil {
		return storedImage{}, nil, err
	}
	picture.Threads(len(e.attempts)).Each(len(e.attempts), func(i int) {
		a := e.attempts[i]
		if a.possible = old[a.disposal] != nil && a.makeImage(f, old[a.disposal]); a.possible {
			a.writer.data, a.writer.sequence = a.writer.data[:0], e.sequence+1
			a.writer.addImage(a.image)
		}
	})
	var best *attempt
	for _, a := range e.attempts {
		if a.possible && (best == nil || len(a.writer.data) < len(best.writer.data)) {
			best = a
		}
	}
	// The attempt with the disposal disposeNothing and without a blend is always possible.
	image := storedImage{animation{area: best.area, blend: best.blend}, e.sequence, bytes.Clone(best.writer.data)}
	e.sequence, e.image.disposal = best.writer.sequence, best.disposal
	for d, picture := range old {
		if picture != nil && disposal(d) != best.disposal {
			picture.Release()
		}
	}
	return image, old[best.disposal], nil
}

// newAttempts makes the list of the methods. If two methods give the same size, the first one has priority.
func (e *animationEncoder) newAttempts() error {
	hasAlpha := e.stream.PixelFormat.Descriptor().Flags&avutil.PixelAlpha != 0
	for _, d := range []disposal{disposeNothing, disposeBackground, disposePrevious} {
		for _, blend := range []bool{false, true} {
			if !hasAlpha && (blend || d == disposeBackground) {
				continue
			}
			image := &avutil.Frame{PixelFormat: e.stream.PixelFormat, Width: e.width, Height: e.height}
			if err := image.AllocateImage(); err != nil {
				return err
			}
			e.attempts = append(e.attempts, &attempt{disposal: d, blend: blend, writer: newImageWriter(e.settings), image: image})
		}
	}
	return nil
}

// dispose returns the picture that the next image changes, for each disposal of the last image. A picture that is not possible
// is nil. The caller releases the pictures.
func (e *animationEncoder) dispose() (old [3]*avutil.Frame, err error) {
	if e.stream.PixelFormat.Descriptor().Flags&avutil.PixelAlpha != 0 {
		cleared, err := e.last.Copy()
		if err != nil {
			return old, err
		}
		size, a := e.bits()/8, e.image.area
		for y := range a.height {
			clear(picture.Row(cleared, 0, a.y+y)[a.x*size:][:a.width*size])
		}
		old[disposeBackground] = cleared
	}
	old[disposeNothing] = e.last.Share()
	if e.before != nil {
		old[disposePrevious] = e.before.Share()
	}
	return old, nil
}

// makeImage makes the image that changes one picture to a different picture. The result is false if this is not possible.
//
// Parameters:
//   - f: the new picture.
//   - old: the picture that the image changes.
func (a *attempt) makeImage(f, old *avutil.Frame) bool {
	size := a.writer.bits() / 8
	a.area = findChange(f, old, size)
	left, width := a.area.x*size, a.area.width*size
	a.image.Width, a.image.Height = a.area.width, a.area.height
	var overlay func(dst, front, back []byte) bool
	if a.blend {
		overlay = newOverlay(f, size)
	}
	for y := range a.area.height {
		dst, front := picture.Row(a.image, 0, y)[:width], picture.Row(f, 0, a.area.y+y)[left:][:width]
		if overlay == nil {
			copy(dst, front)
		} else if !overlay(dst, front, picture.Row(old, 0, a.area.y+y)[left:][:width]) {
			return false
		}
	}
	return true
}

// findChange returns the smallest area that contains all pixels that are different in two pictures. The area has a minimum of
// one pixel, because an image cannot be empty.
//
// Parameters:
//   - f, old: the pictures.
//   - size: the number of bytes in a pixel.
func findChange(f, old *avutil.Frame, size int) area {
	top, bottom, left, right := f.Height, 0, f.Width*size, 0
	for y := range f.Height {
		a, b := picture.Row(f, 0, y)[:f.Width*size], picture.Row(old, 0, y)[:f.Width*size]
		if bytes.Equal(a, b) {
			continue
		}
		top, bottom = min(top, y), y+1
		x := 0
		for x < left && a[x] == b[x] {
			x++
		}
		left = x
		for x = len(a); x > right && a[x-1] == b[x-1]; {
			x--
		}
		right = x
	}
	if bottom == 0 {
		return area{0, 0, 1, 1}
	}
	left, right = left/size, (right+size-1)/size
	return area{left, top, right - left, bottom - top}
}

// newOverlay returns the function that makes the pixels to put over a row. The function puts transparent pixels at the
// positions that do not change. Its result is false if a pixel is not possible. This occurs if the new pixel is partially
// transparent and the old pixel is not transparent.
//
// Parameters:
//   - f: the new picture.
//   - size: the number of bytes in a pixel.
func newOverlay(f *avutil.Frame, size int) func(dst, front, back []byte) bool {
	switch size {
	case 1:
		return overlayIndexes(picture.Palette(f)[:256])
	case 2:
		return overlayPixels[uint16](0xFF00)
	case 4:
		if f.PixelFormat == avutil.PixelFormatYA16BE {
			return overlayPixels[uint32](0xFFFF0000)
		}
		return overlayPixels[uint32](0xFF000000)
	default:
		return overlayPixels[uint64](0xFFFF << 48)
	}
}

// overlayPixels returns the function of [newOverlay] for pixels that contain their alpha value.
//
// Parameters:
//   - alpha: the bits with the alpha value.
func overlayPixels[T uint16 | uint32 | uint64](alpha T) func(dst, front, back []byte) bool {
	return func(dst, front, back []byte) bool {
		out, new, old := avutil.View[T](dst), avutil.View[T](front), avutil.View[T](back)
		for i, v := range new {
			switch {
			case v == old[i]:
				out[i] = 0
			case v&alpha == alpha || old[i]&alpha == 0:
				out[i] = v
			default:
				return false
			}
		}
		return true
	}
}

// overlayIndexes returns the function of [newOverlay] for pixels with a palette.
//
// Parameters:
//   - palette: the colors.
func overlayIndexes(palette []uint32) func(dst, front, back []byte) bool {
	transparent := slices.IndexFunc(palette, func(c uint32) bool { return c>>24 == 0 })
	return func(dst, front, back []byte) bool {
		for i, v := range front {
			switch {
			case v == back[i]:
				if transparent < 0 {
					return false
				}
				dst[i] = byte(transparent)
			case palette[v]>>24 == 0xFF || palette[back[i]]>>24 == 0:
				dst[i] = v
			default:
				return false
			}
		}
		return true
	}
}
