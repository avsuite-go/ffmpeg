// The Snow decoder
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
// Copyright (C) 2006 Robert Edele <yartrebo@earthlink.net>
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

// Ported to Go from libavcodec/snowdec.c and libavcodec/snow.c and libavcodec/snow.h in FFmpeg 9.1.

// Package snow has the decoder and the encoder for Snow, an experimental video codec that uses wavelets.
package snow

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "snow", LongName: "Snow", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			d := &decoder{Base: picture.NewBase(stream), threads: picture.ReadThreads(options), maxReferences: 1, levels: 1}
			return d, nil
		})
}

const (
	maxLevels    = 8
	orientations = 4 // A level has the low or the high frequencies in each direction. Only the first level has the lowest band.
)

// reference is a decoded picture.
type reference struct {
	frame *avutil.Frame
	isKey bool
}

// plane is a plane of the current picture.
type plane struct {
	bands     [maxLevels][orientations]band
	width     int
	height    int
	residual  []int16
	composer  composer
	predictor predictor
}

// decoder decodes a stream. Most parameters stay the same if a picture does not change them.
type decoder struct {
	picture.Base
	threads picture.Threads
	r       *rangecoder.Decoder

	header rangecoder.States
	motion motionStates

	isKey         bool
	alwaysResets  bool // Each picture starts with the initial states.
	planeCount    int
	chromaShift   int
	levels        int
	wavelet       uint32
	scale, offset int32 // For the coefficients.
	vectorScale   uint32
	depth         int // It is 1 if the blocks can have small blocks.
	columns, rows int // The number of small blocks, or of large blocks if there are no small blocks.
	blocks        []block
	planes        [3]plane

	maxReferences  int
	referenceCount int // The number of references that the current picture can use.
	current        *reference
	kept           [maxReferences]*reference
}

// number reads a number of the header.
//
// Parameters:
//   - signed: true if the number has a sign.
func (d *decoder) number(signed bool) int32 { return d.r.Number(&d.header, signed) }

// flag reads a flag of the header.
func (d *decoder) flag() bool { return d.r.Bit(&d.header[0]) }

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	d.r = rangecoder.NewDecoder(packet.Data)
	if err := d.readHeader(); err != nil {
		return nil, err
	}
	if d.current != nil && d.current.frame.PixelFormat != d.Stream.PixelFormat {
		return nil, picture.Unsupported("change of the pixel format")
	}
	d.setPlanes()
	f, err := d.newPicture()
	if err != nil {
		return nil, err
	}
	if err := d.readBlocks(); err != nil {
		return nil, err
	}
	for i := range d.planes[:d.planeCount] {
		d.planes[i].eachBand(d.levels, func(b *band, _, _ int) { b.read(d.r) })
	}
	d.threads.Each(d.planeCount, func(i int) { d.drawPlane(f, i) })
	d.drop(&d.kept[d.maxReferences-1])
	return f.Share(), nil
}

// drop removes a reference.
//
// Parameters:
//   - r: the reference.
func (d *decoder) drop(r **reference) {
	if *r != nil {
		(*r).frame.Release()
		*r = nil
	}
}

// Close releases the pictures.
func (d *decoder) Close() {
	d.drop(&d.current)
	for i := range d.kept {
		d.drop(&d.kept[i])
	}
}

// newPicture makes the current picture a reference, and returns a new picture.
func (d *decoder) newPicture() (*avutil.Frame, error) {
	d.drop(&d.kept[d.maxReferences-1])
	copy(d.kept[1:d.maxReferences], d.kept[:])
	d.kept[0], d.current = d.current, nil
	if d.referenceCount = 0; !d.isKey {
		for _, r := range d.kept[:d.maxReferences] {
			// The pictures before the last independent picture are not references.
			if r == nil || d.referenceCount > 0 && d.kept[d.referenceCount-1].isKey {
				break
			}
			d.referenceCount++
		}
		if d.referenceCount == 0 {
			return nil, picture.Invalid("picture without references")
		}
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	d.current = &reference{f, d.isKey}
	if f.Key, f.Picture = d.isKey, avutil.PictureP; d.isKey {
		f.Picture = avutil.PictureI
	}
	return f, nil
}

// eachBand calls a function for each band in the order of the stream.
//
// Parameters:
//   - levels: the number of levels.
//   - do: the function. It gets the band, its level and its orientation.
func (p *plane) eachBand(levels int, do func(b *band, level, orientation int)) {
	for level := range levels {
		for orientation := range orientations {
			if level == 0 || orientation > 0 {
				do(&p.bands[level][orientation], level, orientation)
			}
		}
	}
}

// setPlanes calculates the sizes of the planes and the positions of their bands.
func (d *decoder) setPlanes() {
	for i := range d.planes[:d.planeCount] {
		p := &d.planes[i]
		p.width, p.height = d.Stream.Width, d.Stream.Height
		if i > 0 {
			round := 1<<d.chromaShift - 1
			p.width, p.height = (p.width+round)>>d.chromaShift, (p.height+round)>>d.chromaShift
		}
		if n := p.width*p.height + lanes; len(p.residual) < n {
			p.residual = make([]int16, n)
		}
		width, height := p.width, p.height
		for level := d.levels - 1; level >= 0; level-- {
			stride := p.width << (d.levels - level)
			for orientation := range orientations {
				b := &p.bands[level][orientation]
				isRight, isBelow := orientation&1, orientation>>1
				b.width, b.height, b.stride = (width+1-isRight)>>1, (height+1-isBelow)>>1, stride
				b.start = isRight*((width+1)>>1) + isBelow*(stride/2)
				b.parent = nil
				if level > 0 {
					b.parent = &p.bands[level-1][orientation]
				}
			}
			width, height = (width+1)>>1, (height+1)>>1
		}
	}
}

// drawPlane calculates the pixels of a plane.
//
// Parameters:
//   - f: the picture.
//   - i: the index of the plane.
func (d *decoder) drawPlane(f *avutil.Frame, i int) {
	p := &d.planes[i]
	residual := p.residual[:p.width*p.height+lanes]
	clear(residual)
	p.eachBand(d.levels, func(b *band, level, orientation int) {
		b.write(residual, d.scale, d.offset, level == 0 && orientation == 0)
	})
	d.compose(p)
	dst := planeOf(f, i, p)
	if d.isKey {
		for y := range p.height {
			putRow.Best(dst.Pix[y*dst.Stride:][:p.width], residual[y*p.width:][:p.width])
		}
		return
	}
	d.setReferences(i)
	p.predictor.eachPart(d, i, func(a area) {
		joinBlocks.Best(dst.Pix[a.y*dst.Stride+a.x:], dst.Stride, residual[a.y*p.width+a.x:], p.width, &p.predictor.parts, a.stride, a.width, a.height)
	})
}

// compose changes the coefficients of a plane to the difference from the prediction.
//
// Parameters:
//   - p: the plane.
func (d *decoder) compose(p *plane) {
	residual := p.residual[:p.width*p.height]
	p.composer.compose(&wavelets[d.wavelet], residual, p.width, p.height, d.levels)
	if d.scale == losslessScale {
		for x := range residual {
			residual[x] <<= fractionBits
		}
	}
}

// setReferences prepares the prediction of a plane.
//
// Parameters:
//   - i: the index of the plane.
func (d *decoder) setReferences(i int) {
	p := &d.planes[i]
	for j, r := range d.kept[:d.referenceCount] {
		p.predictor.references[j] = planeOf(r.frame, i, p)
	}
	p.predictor.scale = 2 * int(d.vectorScale)
	if i > 0 {
		p.predictor.scale >>= d.chromaShift
	}
}

// planeOf returns a plane of a picture.
//
// Parameters:
//   - f: the picture.
//   - i: the index of the plane.
//   - p: the size of the plane.
func planeOf(f *avutil.Frame, i int, p *plane) blocks.Plane {
	return blocks.Plane{Pix: f.Data[i], Stride: f.Linesize[i], Width: p.width, Height: p.height}
}
