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
	scale := func(v int64) int32 { return int32((v*f.Info().UnitsPerEM + 1<<15) >> 16) }
	f.Prepare(metrics, &advances{
		Dimensions: Dimensions{Font: f.Font, Options: freetype.LoadOptions{NoHinting: true}}, known: map[harfbuzz.GID]harfbuzz.Position{},
	}, scale)
	return nil
}

// Prepare tells the shaper the size of the font.
//
// Parameters:
//   - metrics: the properties of the font at the size.
//   - glyphs: gives the shaper the dimensions of the glyphs.
//   - scale: converts the scale of the font to the length of the em square in 1/64 pixel.
func (f *Face) Prepare(metrics freetype.SizeMetrics, glyphs harfbuzz.Metrics, scale func(v int64) int32) {
	f.Metrics = metrics
	f.shaper = harfbuzz.NewFont(f.shapes, glyphs, harfbuzz.Size{
		XScale: scale(metrics.XScale), YScale: scale(metrics.YScale), XPPEM: uint16(metrics.XPPEM), YPPEM: uint16(metrics.YPPEM),
	})
}

// Shape finds the glyphs for a line of text, and their positions in 1/64 pixel. The next call overwrites the result.
//
// Parameters:
//   - properties: the language and the direction. If there is no script, the function finds it in the text.
//   - fill: adds the characters to the empty buffer.
//   - features: the changes to the usual features of the font.
func (f *Face) Shape(properties harfbuzz.SegmentProperties, fill func(b *harfbuzz.Buffer), features ...harfbuzz.Feature,
) ([]harfbuzz.GlyphInfo, []harfbuzz.GlyphPosition) {
	f.buffer.Clear()
	fill(f.buffer)
	f.buffer.Props = properties
	f.buffer.GuessSegmentProperties()
	f.buffer.Shape(f.shaper, features)
	return f.buffer.Info, f.buffer.Pos
}

// Dimensions gives the shaper the dimensions of the glyphs of a font. It implements [harfbuzz.Metrics]. A different type can
// contain it and replace some of its methods.
type Dimensions struct {
	Font    *freetype.Font
	Options freetype.LoadOptions // The options for all glyphs.

	metrics map[harfbuzz.GID]*freetype.Metrics
}

// Measure returns the dimensions of a glyph, or nil if the font cannot load it.
func (d *Dimensions) Measure(glyph harfbuzz.GID) *freetype.Metrics {
	m, ok := d.metrics[glyph]
	if !ok {
		if g, err := d.Font.Load(int(glyph), d.Options); err == nil {
			m = &freetype.Metrics{}
			*m = g.Metrics
		}
		if d.metrics == nil {
			d.metrics = map[harfbuzz.GID]*freetype.Metrics{}
		}
		d.metrics[glyph] = m
	}
	return m
}

// NominalGlyph implements [harfbuzz.Metrics].
func (d *Dimensions) NominalGlyph(char rune) (harfbuzz.GID, bool) {
	glyph := d.Font.GlyphIndex(uint32(char))
	return harfbuzz.GID(glyph), glyph != 0
}

// VariationGlyph implements [harfbuzz.Metrics].
func (d *Dimensions) VariationGlyph(char, selector rune) (harfbuzz.GID, bool) {
	glyph := d.Font.VariantIndex(uint32(char), uint32(selector))
	return harfbuzz.GID(glyph), glyph != 0
}

// HorizontalAdvance implements [harfbuzz.Metrics].
func (d *Dimensions) HorizontalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	if m := d.Measure(glyph); m != nil {
		return harfbuzz.Position(m.Advance)
	}
	return 0
}

// VerticalAdvance implements [harfbuzz.Metrics].
func (d *Dimensions) VerticalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	if m := d.Measure(glyph); m != nil {
		return harfbuzz.Position(-m.VertAdvance)
	}
	return 0
}

// VerticalOrigin implements [harfbuzz.Metrics].
func (d *Dimensions) VerticalOrigin(glyph harfbuzz.GID) (x, y harfbuzz.Position) {
	if m := d.Measure(glyph); m != nil {
		return harfbuzz.Position(m.BearingX - m.VertBearingX), harfbuzz.Position(m.BearingY + m.VertBearingY)
	}
	return 0, 0
}

// Extents implements [harfbuzz.Metrics].
func (d *Dimensions) Extents(glyph harfbuzz.GID) (harfbuzz.GlyphExtents, bool) {
	m := d.Measure(glyph)
	if m == nil {
		return harfbuzz.GlyphExtents{}, false
	}
	return harfbuzz.GlyphExtents{
		XBearing: harfbuzz.Position(m.BearingX), YBearing: harfbuzz.Position(m.BearingY),
		Width: harfbuzz.Position(m.Width), Height: harfbuzz.Position(-m.Height),
	}, true
}

// ContourPoint implements [harfbuzz.Metrics].
func (d *Dimensions) ContourPoint(glyph harfbuzz.GID, index uint16) (x, y harfbuzz.Position, ok bool) {
	g, err := d.Font.Load(int(glyph), d.Options)
	if err != nil || g.Bitmap != nil || int(index) >= len(g.Outline.Points) {
		return 0, 0, false
	}
	p := g.Outline.Points[index]
	return harfbuzz.Position(p.X), harfbuzz.Position(p.Y), true
}

// Kerning implements [harfbuzz.Metrics].
func (d *Dimensions) Kerning(first, second harfbuzz.GID) harfbuzz.Position {
	return harfbuzz.Position(d.Font.Kerning(int(first), int(second)).X)
}

// advances is a [Dimensions] with exact advances. Together, they are the part hb-ft of HarfBuzz.
type advances struct {
	Dimensions
	known map[harfbuzz.GID]harfbuzz.Position
}

// HorizontalAdvance implements [harfbuzz.Metrics].
func (d *advances) HorizontalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	advance, ok := d.known[glyph]
	if !ok {
		v, _ := d.Font.Advance(int(glyph)) // A glyph that is not there has no width.
		// HarfBuzz calculates with this precision. The input has 16 bits after the binary point.
		advance = harfbuzz.Position(int32(float32(max(v, -v))+1<<9) >> 10)
		d.known[glyph] = advance
	}
	return advance
}
