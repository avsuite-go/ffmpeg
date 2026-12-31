// Glyphs of a font in one color
// Copyright (c) 2023 Francesco Carusi
// Copyright (c) 2011 Stefano Sabatini
// Copyright (c) 2010 S.N. Hemanth Meenakshisundaram
// Copyright (c) 2003 Gustavo Sverzut Barbieri <gsbarbieri@yahoo.com.br>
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

// Ported to Go from libavfilter/vf_drawtext.c in FFmpeg 9.1.

package text

import (
	"errors"

	"github.com/avsuite-go/ffmpeg/internal/typeface"
	"github.com/avsuite-go/imagelibs/freetype"
	"github.com/avsuite-go/imagelibs/harfbuzz"
)

// These are the numbers of the load flags of FreeType that have a function in this package.
const (
	flagUnscaled = 1 << iota
	flagNoHinting
	flagRender
	flagNoBitmap
	_
	flagForceAutoHint
	_
	_
	_
	_
	flagNoRecurse
	_
	flagMonochrome
	_
	_
	flagNoAutoHint
	flagTargetLight
	flagTargetMono

	flagTargets = 15 << 16
)

// loadFlagNames are the names of the load flags. The flags without a function in this package change nothing.
var loadFlagNames = map[string]int{
	"default": 0, "no_scale": flagUnscaled, "no_hinting": flagNoHinting, "render": flagRender, "no_bitmap": flagNoBitmap,
	"vertical_layout": 1 << 4, "force_autohint": flagForceAutoHint, "crop_bitmap": 1 << 6, "pedantic": 1 << 7,
	"ignore_global_advance_width": 1 << 9, "no_recurse": flagNoRecurse, "ignore_transform": 1 << 11, "monochrome": flagMonochrome,
	"linear_design": 1 << 13, "no_autohint": flagNoAutoHint,
}

// loadOptions converts load flags.
//
// Parameters:
//   - flags: the flags.
func loadOptions(flags int) freetype.LoadOptions {
	has := func(flag int) bool { return flags&flag != 0 }
	o := freetype.LoadOptions{
		Unscaled: has(flagUnscaled | flagNoRecurse), NoHinting: has(flagNoHinting), NoAutoHint: has(flagNoAutoHint),
		ForceAutoHint: has(flagForceAutoHint), NoBitmap: has(flagNoBitmap),
	}
	switch flags & flagTargets {
	case flagTargetLight:
		o.Target = freetype.TargetLight
	case flagTargetMono:
		o.Target = freetype.TargetMono
	}
	return o
}

// positions is the number of positions of a glyph in a pixel along one axis.
const positions = 4

// These are the two shapes of a glyph.
const (
	shapeInside = iota
	shapeBorder // the letter with its border
	shapes
)

// glyph is a glyph at one size.
type glyph struct {
	shapes [shapes]*freetype.Glyph
	// pictures has the pictures of each shape. The index is the horizontal position + positions * the vertical position.
	pictures [shapes][positions * positions]*freetype.Bitmap
	box      freetype.Box
}

// glyphKey selects a glyph.
type glyphKey struct {
	index harfbuzz.GID
	size  uint32
}

// glyphCache loads the glyphs of a font and keeps them.
type glyphCache struct {
	face   *typeface.Face
	flags  int
	border int // The width of the border in pixels, or zero.
	size   uint32
	space  int // The width of a space character, or zero before the first tab character.
	glyphs map[glyphKey]*glyph
}

// setSize selects the size of the em square.
//
// Parameters:
//   - size: the size in pixels.
func (c *glyphCache) setSize(size uint32) error {
	if size == c.size {
		return nil
	}
	c.size = size
	return c.face.SetPixels(size)
}

// get returns a glyph at the current size.
//
// Parameters:
//   - index: the number of the glyph in the font.
func (c *glyphCache) get(index harfbuzz.GID) (*glyph, error) {
	key := glyphKey{index, c.size}
	if g := c.glyphs[key]; g != nil {
		return g, nil
	}
	shape, err := c.face.Load(int(index), loadOptions(c.flags))
	if err != nil {
		return nil, err
	}
	const picture = flagRender | flagUnscaled | flagNoRecurse
	if c.flags&picture == flagRender {
		if shape.Bitmap, err = shape.Render(true); err != nil {
			return nil, err
		}
	}
	g := &glyph{shapes: [shapes]*freetype.Glyph{shapeInside: shape}, box: shape.Outline.ControlBox()}
	if b := shape.Bitmap; b != nil {
		g.box = freetype.Box{
			XMin: int64(b.Left) << 6, XMax: int64(b.Left+b.Width) << 6,
			YMin: int64(b.Top-b.Height) << 6, YMax: int64(b.Top) << 6,
		}
	}
	if c.border != 0 {
		border := shape.Clone()
		if err := border.StrokeBorder(int64(c.border)<<6, false); err != nil {
			return nil, err
		}
		g.shapes[shapeBorder] = border
	}
	c.glyphs[key] = g
	return g, nil
}

// render draws a glyph if the picture is not ready.
//
// Parameters:
//   - shape: the shape. It must not be nil.
//   - position: the index of the picture.
func (g *glyph) render(shape, position int) error {
	picture := &g.pictures[shape][position]
	if *picture != nil {
		return nil
	}
	moved := g.shapes[shape].Clone()
	const step = 64 / positions
	moved.Outline.Translate(freetype.Vector{X: int64(position % positions * step), Y: int64(position / positions * step)})
	b, err := moved.Render(false)
	if err != nil {
		return err
	}
	if b.Levels == 2 {
		return errors.New("monochromatic fonts (1 bit per pixel) are not supported")
	}
	if b.Levels < 256 { // The font contains a picture with few gray levels.
		full := *b
		full.Pix = make([]byte, len(b.Pix))
		for i, v := range b.Pix {
			full.Pix[i] = uint8(int(v) * 255 / (b.Levels - 1))
		}
		b = &full
	}
	*picture = b
	return nil
}
