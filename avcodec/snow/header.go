// The headers of Snow
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snowdec.c and libavcodec/snow.c in FFmpeg 9.1.

package snow

import (
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// reset gives all states their initial values.
func (d *decoder) reset() {
	for i := range d.planes {
		d.planes[i].eachBand(maxLevels, func(b *band, _, _ int) { b.states.reset() })
	}
	d.header.Reset()
	d.motion.reset()
}

// readHeader reads the header of a picture. After an error, the decoder keeps the parameters before it, as in FFmpeg.
func (d *decoder) readHeader() error {
	state := uint8(rangecoder.Middle)
	if d.isKey = d.r.Bit(&state); d.isKey || d.alwaysResets {
		d.reset()
		d.wavelet, d.scale, d.offset, d.vectorScale, d.depth = 0, 0, 0, 0, 0
	}
	var err error
	if d.isKey {
		err = d.readKeyHeader()
	} else {
		err = d.readChanges()
	}
	if err != nil {
		return err
	}
	if d.wavelet += uint32(d.number(true)); d.wavelet >= uint32(len(wavelets)) {
		return picture.Unsupported("type of the wavelet")
	}
	if min(d.Stream.Width>>d.chromaShift, d.Stream.Height>>d.chromaShift)>>(d.levels-1) <= 1 {
		return picture.Invalid("number of levels")
	}
	if d.Stream.Width > 1<<16-4 {
		return picture.Unsupported("width")
	}
	d.scale += d.number(true)
	d.vectorScale += uint32(d.number(true))
	d.offset += d.number(true)
	depth := int32(d.depth) + d.number(true)
	if depth < 0 || depth > 1 || d.vectorScale > 256 {
		d.depth, d.vectorScale = 0, 0
		return picture.Invalid("size of the blocks")
	}
	d.depth = int(depth)
	if d.offset < -127 || d.offset > 127 {
		d.offset = 0
		return picture.Invalid("offset of the coefficients")
	}
	return nil
}

// readKeyHeader reads the parameters that only an independent picture has.
func (d *decoder) readKeyHeader() error {
	if d.number(false) != 0 {
		return picture.Unsupported("version")
	}
	d.alwaysResets = d.flag()
	d.number(false) // The type of the temporal transform.
	d.number(false) // The number of temporal levels.
	if err := d.readLevels(); err != nil {
		return err
	}
	switch d.number(false) {
	case 0:
		shiftX, shiftY := d.number(false), d.number(false)
		if shiftX != shiftY || uint32(shiftX) > 2 {
			d.chromaShift, d.Stream.PixelFormat = 1, avutil.PixelFormatYUV420P
			return picture.Unsupported("chroma format")
		}
		d.chromaShift, d.planeCount = int(shiftX), 3
		d.Stream.PixelFormat = picture.PlanarFormat(8, d.chromaShift, d.chromaShift, false)
	case 1:
		d.planeCount, d.Stream.PixelFormat = 1, avutil.PixelFormatGRAY8
	default:
		d.chromaShift, d.Stream.PixelFormat = 1, avutil.PixelFormatYUV420P
		return picture.Unsupported("color space")
	}
	d.flag() // The stream has different sizes.
	count := d.number(false)
	if uint32(count) >= maxReferences {
		return picture.Invalid("number of references")
	}
	d.maxReferences = int(count) + 1
	d.readScales()
	return nil
}

// readChanges reads the parameters that a picture with references can change.
func (d *decoder) readChanges() error {
	if d.flag() {
		for i := range d.planes[:min(d.planeCount, 2)] {
			if err := d.readTaps(&d.planes[i].predictor); err != nil {
				return err
			}
		}
		from, to := &d.planes[1].predictor, &d.planes[2].predictor
		to.taps, to.isDiagonal = from.taps, from.isDiagonal
	}
	if d.flag() {
		if err := d.readLevels(); err != nil {
			return err
		}
		d.readScales()
	}
	return nil
}

// readLevels reads the number of levels of the transform.
func (d *decoder) readLevels() error {
	levels := d.number(false)
	if levels <= 0 || levels > maxLevels {
		return picture.Invalid("number of levels")
	}
	d.levels = int(levels)
	return nil
}

// readTaps reads the filter for vectors between the pixels. Only the factors after the first one are in the stream.
//
// Parameters:
//   - p: the prediction of a plane.
func (d *decoder) readTaps(p *predictor) error {
	p.isDiagonal = d.flag()
	count := d.number(false) + 1
	if count <= 0 || count > reach {
		return picture.Invalid("number of factors")
	}
	rest := int32(32)
	for i := int(count); i > 0; i-- {
		factor := d.number(false)
		if uint32(factor) > 127 {
			return picture.Invalid("factor of the filter")
		}
		if i&1 != 0 {
			factor = -factor
		}
		p.taps[i] = int8(factor)
		rest -= factor
	}
	p.taps[0] = int8(rest)
	return nil
}

// readScales reads the scales of the bands. The two bands with one high frequency have the same scale, and the two chroma planes also.
func (d *decoder) readScales() {
	for i := range d.planes[:d.planeCount] {
		p := &d.planes[i]
		p.eachBand(d.levels, func(b *band, level, orientation int) {
			switch {
			case i == 2:
				b.scale = d.planes[1].bands[level][orientation].scale
			case orientation == 2:
				b.scale = p.bands[level][1].scale
			default:
				b.scale = int(d.number(true))
			}
		})
	}
}
