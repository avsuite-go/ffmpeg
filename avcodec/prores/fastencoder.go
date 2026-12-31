// Fast encoder for Apple ProRes
// Copyright (c) 2011 Anatoliy Wasserman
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

// Ported to Go from libavcodec/proresenc_anatoliy.c in FFmpeg 9.1.

package prores

import (
	"errors"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	for _, name := range []string{"prores", "prores_aw"} {
		picture.RegisterEncoder(avcodec.Descriptor{
			Name: name, LongName: "Apple ProRes", ID: "prores", Options: []string{"vendor", "profile", "flags", "threads"},
		}, support, openFast)
	}
}

// adaptation has the limits of the [fastEncoder] for one profile.
type adaptation struct {
	smallest, largest int // The range of the quantizers.
	rate              int // The usual number of bits in four macroblocks.
	luma, chroma      int // The indexes of the matrices.
}

// adaptations has the limits for each profile.
var adaptations = [...]adaptation{
	proxy:       {8, 13, 1000, proxyMatrix, proxyChromaMatrix},
	light:       {3, 9, 2100, lightMatrix, lightMatrix},
	standard:    {2, 6, 3500, standardMatrix, standardMatrix},
	highQuality: {1, 6, 5400, highQualityMatrix, highQualityMatrix},
	full:        {1, 5, 7000, highQualityMatrix, highQualityMatrix},
	fullExtreme: {1, 4, 10000, extremeMatrix, highQualityMatrix},
}

// fastEncoder uses the quantizer of the last slice again, and changes it only if the slice has an incorrect size.
type fastEncoder struct {
	writer
	adaptation
	slice     rawSlice
	quantizer int
}

// openFast makes the encoders "prores" and "prores_aw".
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openFast(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const unknown = -99
	s, err := newSettings(frames, o, "fmpg")
	if err != nil {
		return picture.Encoding{}, err
	}
	profile := o.NamedInt("profile", unknown, unknown, fullExtreme, map[string]int{"unknown": unknown})
	switch {
	case profile == unknown && s.hasFullChroma:
		profile = full
	case profile == unknown:
		profile = standard
	case profile < proxy:
		return picture.Encoding{}, errors.New("the option profile must be a number from 0 to 5")
	case s.hasFullChroma != (profile >= full):
		return picture.Encoding{}, errors.New("this profile is not possible with the pixel format")
	}
	if frames.Width%2 != 0 {
		return picture.Encoding{}, errors.New("the width must be an even number")
	}
	limits := adaptations[profile]
	s.setProfile(profile, limits.luma, limits.chroma)
	if s.hasAlpha() {
		s.alpha = alphaScale{bits: 16, left: 6, right: 16, padding: 6} // FFmpeg also moves the additional samples two times.
		s.stream.BitsPerCodedSample = 32
	}
	return picture.Encoding{
		Parameters: s.stream, Threads: picture.ReadThreads(o),
		New: func() picture.Coder { return &fastEncoder{writer: writer{settings: s}, adaptation: limits} },
	}, nil
}

// EncodePicture implements [picture.Coder].
func (e *fastEncoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	e.encode(e, f, out)
	return nil
}

// begin implements [method].
func (e *fastEncoder) begin(f *avutil.Frame) (isTopFirst bool, c colors) {
	// The colors are codes of ITU-T H.273. The code is zero if the format does not permit the color.
	code := func(v int, permitted ...int) uint8 {
		for _, p := range permitted {
			if v == p {
				return uint8(v)
			}
		}
		return 0
	}
	return f.TopFieldFirst || !f.Interlaced, colors{
		code(avutil.ColorCode(f.Color.Primaries), 1, 2, 5, 6, 9, 11, 12), code(avutil.ColorCode(f.Color.Transfer), 1, 2, 16, 18),
		code(avutil.ColorCode(f.Color.Space), 1, 2, 6, 9),
	}
}

// beginField implements [method].
func (e *fastEncoder) beginField() { e.quantizer = e.smallest }

// encodeRow implements [method].
func (e *fastEncoder) encodeRow(f *field, y int) {
	for x := 0; x < e.columns; x += e.slice.count {
		e.slice.x, e.slice.count = x, e.nextSlice(x)
		e.load(&e.slice, f, y)
		start := e.position()
		size := e.writeColor(&e.slice, e.quantizer)
		if isInside := (x+e.slice.count)*16 <= e.frame.Width && (y+1)*16 <= f.height; isInside {
			// The size can be 12% larger or smaller than the usual size.
			usual := e.slice.count * e.rate >> 2
			smallest, largest := (usual-usual>>3)>>3, (usual+usual>>3)>>3
			change := 0
			if size > largest {
				change = 1
			} else if size < smallest {
				change = -1
			}
			for change > 0 && size > largest && e.quantizer < e.largest || change < 0 && size < smallest && e.quantizer > e.smallest {
				e.quantizer += change
				e.bits.Truncate(start)
				size = e.writeColor(&e.slice, e.quantizer)
			}
		}
		e.endSlice(&e.slice)
	}
}
