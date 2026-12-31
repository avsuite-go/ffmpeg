// Positions of the glyphs in a text with several lines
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
	"github.com/avsuite-go/imagelibs/harfbuzz"
	"github.com/avsuite-go/imagelibs/harfbuzz/language"
)

// The unit of all distances in this file is 1/64 pixel, if the comment does not give a different unit.

// letter is a glyph in a line.
type letter struct {
	*glyph
	xOffset, yOffset, xAdvance, yAdvance int
	cluster                              uint32 // The position of the character in the line, in bytes.
}

// line is a line of text.
type line struct {
	letters []letter
	width   int
	first   uint32 // The index of the first character in the text.
}

// tabFinder finds the tab characters of a text one after the other.
type tabFinder struct {
	tabs []uint32 // The indexes of the tab characters in the text.
	next int
}

// find tells if a letter is the next tab character. As in FFmpeg, the position of the letter is a number of bytes, but the
// position of the tab is a number of characters. Thus a tab after other letters than those of ASCII can become a space.
//
// Parameters:
//   - n: the line.
//   - v: the letter.
func (f *tabFinder) find(n *line, v *letter) bool {
	if f.next == len(f.tabs) || v.cluster != f.tabs[f.next]-n.first {
		return false
	}
	f.next++
	return true
}

// layout has the lines of a text and their dimensions.
type layout struct {
	lines                    []line
	tabs                     []uint32 // The indexes of the tab characters in the text.
	tabWidth                 int
	height                   int // The distance between two lines, from the font.
	width                    int // The width of the longest line.
	top                      int // The top of the highest letter in the first line.
	bottom                   int // The bottom of the lowest letter in the last line.
	xLow, yLow, xHigh, yHigh int // The box around all glyphs, if all have the same origin.
}

// limit is larger than the size of usual glyphs. It is the start value for the smallest coordinates.
const limit = 32000

// ceilPixels converts a distance to full pixels. The function rounds away from zero only for positive distances, but it also
// adds one pixel to other distances, as FFmpeg does.
func ceilPixels(v int) int {
	pixels := v / 64
	if v%64 != 0 {
		pixels++
	}
	return pixels
}

// spaceWidth returns the width of a space character. As in FFmpeg, it does not change if the size changes later.
func (c *glyphCache) spaceWidth() int {
	if c.space == 0 {
		_, positions := c.face.Shape(english, func(b *harfbuzz.Buffer) { b.AddRune(' ', 0) })
		c.space = int(positions[0].XAdvance)
	}
	return c.space
}

// english makes the shaper independent of the settings of the computer.
var english = harfbuzz.SegmentProperties{Direction: harfbuzz.LeftToRight, Language: language.NewLanguage("en")}

// newLayout finds the glyphs of a text and measures them.
//
// Parameters:
//   - text: the text in the visual order.
//   - glyphs: the font.
//   - tabSize: the width of a tab in space characters.
func newLayout(text string, glyphs *glyphCache, tabSize int) (*layout, error) {
	l := &layout{
		height: int(glyphs.face.Metrics.Height), top: -limit, xLow: limit, yLow: limit, xHigh: -limit, yHigh: -limit,
	}
	face := glyphs.face
	bytes := []byte(text)
	finder := &tabFinder{}
	start, first := 0, uint32(0)
	rest := text
	for i := uint32(0); ; i++ {
		end := len(text) - len(rest)
		if rest != "" && rest[0] == '\t' {
			finder.tabs = append(finder.tabs, i)
			bytes[end] = ' '
		}
		var r rune
		if r, rest = nextCharacter(rest); !isNewline(r) && r != 0 {
			continue
		}
		if len(finder.tabs) > 0 {
			l.tabWidth = glyphs.spaceWidth() * tabSize
		}
		infos, positions := face.Shape(english, func(b *harfbuzz.Buffer) {
			for offset, r := range string(bytes[start:end]) {
				b.AddRune(r, offset)
			}
		})
		if err := l.addLine(first, infos, positions, glyphs, finder); err != nil {
			return nil, err
		}
		if r == 0 {
			l.tabs = finder.tabs
			return l, nil
		}
		start, first = len(text)-len(rest), i+1
	}
}

// addLine adds a line.
//
// Parameters:
//   - first: the index of its first character in the text.
//   - infos, positions: the result of the shaper.
//   - glyphs: the font.
//   - finder: finds the tab characters.
func (l *layout) addLine(
	first uint32, infos []harfbuzz.GlyphInfo, positions []harfbuzz.GlyphPosition, glyphs *glyphCache, finder *tabFinder,
) error {
	added := line{letters: make([]letter, len(infos)), first: first}
	l.bottom = limit
	for i, p := range positions {
		g, err := glyphs.get(infos[i].Glyph)
		if err != nil {
			return err
		}
		v := letter{
			glyph: g, xOffset: int(p.XOffset), yOffset: int(p.YOffset), xAdvance: int(p.XAdvance), yAdvance: int(p.YAdvance),
			cluster: uint32(infos[i].Cluster),
		}
		tab := finder.find(&added, &v)
		added.letters[i] = v
		if i == len(positions)-1 {
			added.width += v.xAdvance // Also a tab has the width of a space character here.
		} else {
			added.width = l.advance(added.width, &v, tab)
		}
		if len(l.lines) == 0 {
			l.top = max(l.top, int(g.box.YMax))
		}
		l.bottom = min(l.bottom, int(g.box.YMin))
		l.xLow, l.xHigh = min(l.xLow, int(g.box.XMin)), max(l.xHigh, int(g.box.XMax))
		l.yLow, l.yHigh = min(l.yLow, int(g.box.YMin)), max(l.yHigh, int(g.box.YMax))
	}
	l.lines = append(l.lines, added)
	l.width = max(l.width, added.width)
	return nil
}

// advance returns the horizontal position after a letter.
//
// Parameters:
//   - x: the position of the letter.
//   - v: the letter.
//   - tab: tells if the letter is a tab character.
func (l *layout) advance(x int, v *letter, tab bool) int {
	if tab && l.tabWidth != 0 {
		return (x/l.tabWidth + 1) * l.tabWidth
	}
	return x + v.xAdvance
}

// mark is a glyph at its position in the text. The unit is the pixel.
type mark struct {
	*glyph
	x, y    int
	picture int // The index of the picture.
	indent  int // The distance between the left edge of the text and the start of the line.
}

// place calculates the position of each letter.
//
// Parameters:
//   - x, y: the position of the first letter.
//   - spacing: the additional distance between two lines.
//   - indent: gets the width of a line in pixels, and returns the distance to its start in pixels.
func (l *layout) place(x, y, spacing int, indent func(width int) int) []mark {
	count := 0
	for _, n := range l.lines {
		count += len(n.letters)
	}
	marks := make([]mark, 0, count)
	finder := &tabFinder{tabs: l.tabs}
	for j := range l.lines {
		n := &l.lines[j]
		column, space := 0, indent(ceilPixels(n.width))
		for i := range n.letters {
			v := &n.letters[i]
			left, base := x+column+v.xOffset, y+v.yOffset
			// The y axis of the picture goes down, and the y axis of the glyph goes up.
			right, down := left>>4&(positions-1), -(base>>4)&(positions-1)
			m := mark{glyph: v.glyph, x: left >> 6, y: base >> 6, picture: right + down*positions, indent: space}
			if down > 0 {
				m.y++
			}
			marks = append(marks, m)
			column = l.advance(column, v, finder.find(n, v))
			y += v.yAdvance
		}
		y += l.height + spacing
	}
	return marks
}
