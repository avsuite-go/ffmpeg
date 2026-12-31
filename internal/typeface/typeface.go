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

// Package typeface connects the library that draws the glyphs of a font with the library that puts them in the correct place.
package typeface

import (
	"math"

	"github.com/avsuite-go/imagelibs/freetype"
	"github.com/avsuite-go/imagelibs/harfbuzz"
)

// Face is an open font. Do not use a Face in two goroutines at the same time.
type Face struct {
	*freetype.Font
	Metrics freetype.SizeMetrics // The properties of the font at the current size.

	shapes *harfbuzz.Face
	shaper *harfbuzz.Font
	buffer *harfbuzz.Buffer
}

// Open opens a font.
//
// Parameters:
//   - file: the contents of the font file. The font uses the memory, so do not change it.
//   - index: the number of the font in a collection. The first font is 0.
func Open(file []byte, index int) (*Face, error) {
	font, err := freetype.Open(file, index)
	if err != nil {
		return nil, err
	}
	info := font.Info()
	return &Face{
		Font: font, shapes: harfbuzz.NewFace(font.Table, info.Glyphs, int(info.UnitsPerEM)), buffer: harfbuzz.NewBuffer(),
	}, nil
}

// SetPixels selects the size of the em square.
//
// Parameters:
//   - size: the size in pixels. The function limits it to the range from 1 to 65535.
func (f *Face) SetPixels(size uint32) error {
	metrics, err := f.SetSize(0, int64(min(max(size, 1), math.MaxUint16))<<6, 0, 0)
	if err != nil {
		return err
	}
	f.Metrics = metrics
	units := f.Info().UnitsPerEM
	scale := func(v int64) int32 { return int32((v*units + 1<<15) >> 16) }
	f.shaper = harfbuzz.NewFont(f.shapes, &dimensions{font: f.Font, advances: map[harfbuzz.GID]harfbuzz.Position{}}, harfbuzz.Size{
		XScale: scale(metrics.XScale), YScale: scale(metrics.YScale), XPPEM: uint16(metrics.XPPEM), YPPEM: uint16(metrics.YPPEM),
	})
	return nil
}

// Shape finds the glyphs for a line of text, and their positions in 1/64 pixel. The next call overwrites the result.
//
// Parameters:
//   - properties: the language and the direction. If there is no script, the function finds it in the text.
//   - fill: adds the characters to the empty buffer.
func (f *Face) Shape(properties harfbuzz.SegmentProperties, fill func(b *harfbuzz.Buffer)) ([]harfbuzz.GlyphInfo, []harfbuzz.GlyphPosition) {
	f.buffer.Clear()
	fill(f.buffer)
	f.buffer.Props = properties
	f.buffer.GuessSegmentProperties()
	f.buffer.Shape(f.shaper, nil)
	return f.buffer.Info, f.buffer.Pos
}

// dimensions gives the shaper the dimensions of the glyphs without hints. It is the part hb-ft of HarfBuzz.
type dimensions struct {
	font     *freetype.Font
	advances map[harfbuzz.GID]harfbuzz.Position
}

// load loads a glyph, or returns nil.
func (d *dimensions) load(glyph harfbuzz.GID) *freetype.Glyph {
	g, err := d.font.Load(int(glyph), freetype.LoadOptions{NoHinting: true})
	if err != nil {
		return nil
	}
	return g
}

// NominalGlyph implements [harfbuzz.Metrics].
func (d *dimensions) NominalGlyph(char rune) (harfbuzz.GID, bool) {
	glyph := d.font.GlyphIndex(uint32(char))
	return harfbuzz.GID(glyph), glyph != 0
}

// VariationGlyph implements [harfbuzz.Metrics].
func (d *dimensions) VariationGlyph(char, selector rune) (harfbuzz.GID, bool) {
	glyph := d.font.VariantIndex(uint32(char), uint32(selector))
	return harfbuzz.GID(glyph), glyph != 0
}

// HorizontalAdvance implements [harfbuzz.Metrics].
func (d *dimensions) HorizontalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	advance, ok := d.advances[glyph]
	if !ok {
		v, _ := d.font.Advance(int(glyph)) // A glyph that is not there has no width.
		// HarfBuzz calculates with this precision. The input has 16 bits after the binary point.
		advance = harfbuzz.Position(int32(float32(max(v, -v))+1<<9) >> 10)
		d.advances[glyph] = advance
	}
	return advance
}

// VerticalAdvance implements [harfbuzz.Metrics].
func (d *dimensions) VerticalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	if g := d.load(glyph); g != nil {
		return harfbuzz.Position(-g.Metrics.VertAdvance)
	}
	return 0
}

// VerticalOrigin implements [harfbuzz.Metrics].
func (d *dimensions) VerticalOrigin(glyph harfbuzz.GID) (x, y harfbuzz.Position) {
	if g := d.load(glyph); g != nil {
		m := &g.Metrics
		return harfbuzz.Position(m.BearingX - m.VertBearingX), harfbuzz.Position(m.BearingY + m.VertBearingY)
	}
	return 0, 0
}

// Extents implements [harfbuzz.Metrics].
func (d *dimensions) Extents(glyph harfbuzz.GID) (harfbuzz.GlyphExtents, bool) {
	g := d.load(glyph)
	if g == nil {
		return harfbuzz.GlyphExtents{}, false
	}
	m := &g.Metrics
	return harfbuzz.GlyphExtents{
		XBearing: harfbuzz.Position(m.BearingX), YBearing: harfbuzz.Position(m.BearingY),
		Width: harfbuzz.Position(m.Width), Height: harfbuzz.Position(-m.Height),
	}, true
}

// ContourPoint implements [harfbuzz.Metrics].
func (d *dimensions) ContourPoint(glyph harfbuzz.GID, index uint16) (x, y harfbuzz.Position, ok bool) {
	g := d.load(glyph)
	if g == nil || g.Bitmap != nil || int(index) >= len(g.Outline.Points) {
		return 0, 0, false
	}
	p := g.Outline.Points[index]
	return harfbuzz.Position(p.X), harfbuzz.Position(p.Y), true
}

// Kerning implements [harfbuzz.Metrics].
func (d *dimensions) Kerning(first, second harfbuzz.GID) harfbuzz.Position {
	return harfbuzz.Position(d.font.Kerning(int(first), int(second)).X)
}
