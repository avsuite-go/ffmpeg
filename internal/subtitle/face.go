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

package subtitle

import (
	"github.com/avsuite-go/ffmpeg/internal/typeface"
	"github.com/avsuite-go/imagelibs/ass"
	"github.com/avsuite-go/imagelibs/freetype"
	"github.com/avsuite-go/imagelibs/harfbuzz"
	"github.com/avsuite-go/imagelibs/harfbuzz/language"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
)

// platformMicrosoft is the platform of Windows in the tables of a font.
const platformMicrosoft = 3

// selectCharmap selects the best character map, as Windows does.
func selectCharmap(font *freetype.Font) {
	const bmp, full = 1, 10 // The encodings for Unicode.
	var best *freetype.Charmap
	for _, m := range font.Info().Charmaps {
		if m.Platform != platformMicrosoft {
			continue
		}
		if m.ID == full {
			font.SetCharmap(m)
			return
		}
		if best == nil || m.ID == bmp && best.ID != bmp {
			best = m
		}
	}
	if best == nil && font.Charmap() == nil && len(font.Info().Charmaps) > 0 {
		best = font.Info().Charmaps[0]
	}
	if best != nil {
		font.SetCharmap(best)
	}
}

// charsets has the encodings of the character maps for East Asia.
var charsets = map[freetype.Encoding]encoding.Encoding{
	freetype.EncodingSJIS: japanese.ShiftJIS, freetype.EncodingPRC: simplifiedchinese.GBK,
	freetype.EncodingBig5: traditionalchinese.Big5, freetype.EncodingWansung: korean.EUCKR,
}

// convertChar returns the code of a character in the active character map of a font. The code is 0 if there is no such character.
//
// Parameters:
//   - font: the font.
//   - char: the character.
func convertChar(font *freetype.Font, char rune) uint32 {
	m := font.Charmap()
	if m == nil || m.Platform != platformMicrosoft {
		return uint32(char)
	}
	switch m.Encoding {
	case freetype.EncodingSymbol:
		if os2 := font.Info().OS2; os2 != nil {
			if code, ok := ass.LegacyArabic(char, uint8(os2.Selection>>8)); ok {
				return uint32(code)
			}
		}
		return 0xF000 | uint32(char)
	case freetype.EncodingSJIS, freetype.EncodingPRC, freetype.EncodingBig5, freetype.EncodingWansung, freetype.EncodingJohab:
		charset := charsets[m.Encoding]
		if charset == nil {
			return 0
		}
		text, err := charset.NewEncoder().String(string(char))
		if err != nil {
			return 0
		}
		code := uint32(0)
		for _, b := range []byte(text) {
			code = code<<8 | uint32(b)
		}
		return code
	}
	return uint32(char)
}

// glyphIndex returns the glyph for a character, or 0.
func glyphIndex(font *freetype.Font, char rune) int {
	if code := convertChar(font, char); code != 0 {
		return font.GlyphIndex(code)
	}
	return 0
}

// face is an open font. It implements [ass.Face].
type face struct {
	*typeface.Face
	info     ass.FaceInfo
	vertical bool
}

// newFace prepares a font for the renderer. It returns nil if the font has no size.
//
// Parameters:
//   - font: the open font.
//   - vertical: the text goes down.
func newFace(font *typeface.Face, vertical bool) *face {
	selectCharmap(font.Font)
	setLineMetrics(font.Font)
	metrics, err := font.SetLineSize(ass.EmSize * 64)
	if err != nil {
		return nil
	}
	info := font.Font.Info()
	font.Prepare(metrics, &dimensions{Dimensions: typeface.Dimensions{Font: font.Font}, vertical: vertical, turned: map[harfbuzz.GID]bool{}},
		func(v int64) int32 { return int32((v * info.UnitsPerEM) >> 16) })

	f := &face{Face: font, vertical: vertical}
	scale := func(v int64) int32 { return int32((v*metrics.YScale + 1<<15) >> 16) }
	i := &f.info
	i.Weight = uint32(fontWeight(info))
	i.Bold, i.Italic = fontStyle(info)
	i.Ascent, i.Descent = multiply(info.Ascender, metrics.YScale), multiply(-info.Descender, metrics.YScale)
	if os2 := info.OS2; os2 != nil {
		i.TypographicDescent = scale(os2.Descender)
		if os2.StrikeoutPosition >= 0 && os2.StrikeoutSize > 0 {
			i.StrikeOut = ass.Decoration{Position: scale(os2.StrikeoutPosition), Thickness: scale(os2.StrikeoutSize)}
		}
	}
	// The position in the font is that of the center, but the font library gives the position of the lower edge.
	position, thickness := info.UnderlinePosition+info.UnderlineThickness/2, info.UnderlineThickness
	if info.SFNT && position <= 0 && thickness > 0 {
		i.Underline = ass.Decoration{Position: scale(position), Thickness: scale(thickness)}
	}
	return f
}

// multiply returns the product of a distance and a scale. It rounds a half away from zero.
func multiply(v, scale int64) int32 {
	if v < 0 {
		return -multiply(-v, scale)
	}
	return int32((v*scale + 1<<15) >> 16)
}

// setLineMetrics selects the height of a line, as Windows does.
func setLineMetrics(font *freetype.Font) {
	info := font.Info()
	os2 := info.OS2
	if os2 != nil {
		if ascender, descender := int64(int16(os2.WindowsAscender)), int64(int16(os2.WindowsDescender)); ascender+descender != 0 {
			font.SetLineMetrics(ascender, -descender, ascender+descender)
		}
	}
	if info.Ascender != info.Descender && info.Height != 0 {
		return
	}
	ascender, descender := info.Box.YMax, info.Box.YMin
	if os2 != nil && os2.Ascender != os2.Descender {
		ascender, descender = os2.Ascender, os2.Descender
	}
	font.SetLineMetrics(ascender, descender, ascender-descender)
}

// Info implements [ass.Face].
func (f *face) Info() *ass.FaceInfo { return &f.info }

// Index implements [ass.Face].
func (f *face) Index(char rune, all bool) int {
	index := glyphIndex(f.Font, char)
	if index == 0 && all {
		for _, m := range f.Font.Info().Charmaps {
			f.SetCharmap(m) // The original program also continues with this map.
			if index = glyphIndex(f.Font, char); index != 0 {
				break
			}
		}
	}
	return index
}

// Glyph implements [ass.Face].
func (f *face) Glyph(index int, bold, slant bool) (ass.Glyph, bool) {
	g, err := f.Load(index, freetype.LoadOptions{NoBitmap: true, NoHinting: true})
	if err != nil || g.Bitmap != nil {
		return ass.Glyph{}, false
	}
	info := f.Font.Info()
	result := ass.Glyph{
		Advance: int32(g.Advance.X), Height: int32(g.Metrics.VertAdvance),
		LinearAdvance: int32((g.Metrics.LinearVertAdvance + 1<<9) >> 10), // The input has 16 bits after the binary point.
	}
	if slant {
		shear := int64(0x05700) // The value of Windows.
		if info.PostScript {
			shear = 0x02D24
		}
		g.Transform(freetype.Matrix{XX: freetype.One, XY: shear, YY: freetype.One}, freetype.Vector{})
	}
	if bold {
		if g.Embolden(int64(multiply(info.UnitsPerEM, f.Metrics.YScale)/64)) != nil {
			return ass.Glyph{}, false
		}
	}
	result.Clockwise = g.Outline.Orientation() == 0
	result.Contours = contours(&g.Outline)
	return result, true
}

// contours converts an outline to the points for the renderer.
func contours(o *freetype.Outline) [][]ass.Point {
	points := make([]ass.Point, len(o.Points))
	for i, p := range o.Points {
		kind := ass.QuadraticControl
		switch o.Tags[i] & 3 {
		case 1:
			kind = ass.OnCurve
		case 2:
			kind = ass.CubicControl
		}
		points[i] = ass.Point{X: p.X, Y: p.Y, Kind: kind}
	}
	result := make([][]ass.Point, len(o.Contours))
	start := 0
	for i, end := range o.Contours {
		result[i] = points[start : int(end)+1]
		start = int(end) + 1
	}
	return result
}

// features returns the features of a font that depend on the text.
//
// Parameters:
//   - vertical: use the shapes for vertical text.
//   - kerning: use the kerning.
//   - ligatures: use the ligatures.
func features(vertical, kerning, ligatures bool) []harfbuzz.Feature {
	list := make([]harfbuzz.Feature, 0, 5)
	for _, f := range [...]struct {
		name string
		on   bool
	}{{"vert", vertical}, {"vkna", vertical}, {"kern", kerning}, {"liga", ligatures}, {"clig", ligatures}} {
		feature, _ := harfbuzz.ParseFeature(f.name) // The names are correct.
		if !f.on {
			feature.Value = 0
		}
		list = append(list, feature)
	}
	return list
}

// Shape implements [ass.Face].
func (f *face) Shape(run *ass.Run) []ass.PlacedGlyph {
	direction := harfbuzz.LeftToRight
	if run.RightToLeft {
		direction = harfbuzz.RightToLeft
	}
	infos, positions := f.Face.Shape(harfbuzz.SegmentProperties{
		Language: language.NewLanguage(run.Language), Script: language.Script(run.Script), Direction: direction,
	}, func(b *harfbuzz.Buffer) { b.AddRunes(run.Text, run.Start, run.End-run.Start) },
		features(f.vertical, run.Kerning, run.Ligatures)...)
	glyphs := make([]ass.PlacedGlyph, len(infos))
	for i, p := range positions {
		glyphs[i] = ass.PlacedGlyph{
			Index: int(infos[i].Glyph), Cluster: infos[i].Cluster,
			OffsetX: p.XOffset, OffsetY: p.YOffset, AdvanceX: p.XAdvance, AdvanceY: p.YAdvance,
		}
	}
	return glyphs
}

// dimensions gives the shaper the dimensions of the glyphs with hints.
type dimensions struct {
	typeface.Dimensions
	vertical bool
	turned   map[harfbuzz.GID]bool // The glyph is upright in vertical text. The first use of the glyph decides.
}

// use remembers the first character that uses a glyph.
//
// Parameters:
//   - glyph: the glyph.
//   - char: the character, or 0 if it is not known.
func (d *dimensions) use(glyph harfbuzz.GID, char rune) {
	const firstUpright = 0x2F1
	if !d.vertical {
		return
	}
	if _, ok := d.turned[glyph]; !ok {
		d.turned[glyph] = char >= firstUpright
	}
}

// NominalGlyph implements [harfbuzz.Metrics].
func (d *dimensions) NominalGlyph(char rune) (harfbuzz.GID, bool) {
	glyph := harfbuzz.GID(glyphIndex(d.Font, char))
	if glyph == 0 {
		return 0, false
	}
	d.use(glyph, char)
	return glyph, true
}

// VariationGlyph implements [harfbuzz.Metrics].
func (d *dimensions) VariationGlyph(char, selector rune) (harfbuzz.GID, bool) {
	code := convertChar(d.Font, char)
	if code == 0 {
		return 0, false
	}
	glyph := harfbuzz.GID(d.Font.VariantIndex(code, uint32(selector)))
	if glyph == 0 {
		return 0, false
	}
	d.use(glyph, char)
	return glyph, true
}

// HorizontalAdvance implements [harfbuzz.Metrics].
func (d *dimensions) HorizontalAdvance(glyph harfbuzz.GID) harfbuzz.Position {
	d.use(glyph, 0)
	if m := d.Measure(glyph); m != nil && d.turned[glyph] {
		return harfbuzz.Position(m.VertAdvance)
	}
	return d.Dimensions.HorizontalAdvance(glyph)
}
