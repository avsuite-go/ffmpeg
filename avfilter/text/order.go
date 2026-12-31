// Lines of text in the order in which the eye sees the letters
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
	"unicode/utf8"

	"github.com/avsuite-go/imagelibs/harfbuzz/bidi"
)

// isNewline tells if a character ends a line.
func isNewline(r rune) bool { return r >= '\n' && r <= '\r' }

// visualOrder puts the characters of each line in the order from left to right, and connects the Arabic letters.
//
// Parameters:
//   - text: the text in UTF-8.
func visualOrder(text string) string {
	characters := decode(text)
	var paragraph bidi.Paragraph
	paragraph.Analyze(characters, bidi.LeftToRight, false)
	bidi.Shape(characters, paragraph.Levels)
	start := 0
	for i, r := range characters {
		if isNewline(r) || i == len(characters)-1 {
			line := paragraph.Line(start, i+1)
			line.ResetEnd()
			bidi.Reorder(line, characters[start:i+1], true)
			start = i + 1
		}
	}
	out := make([]byte, 0, len(text))
	for _, r := range characters {
		if r != bidi.Fill {
			out = encode(out, r)
		}
	}
	return string(out)
}

// decode reads UTF-8 without an examination of the bytes. Thus a wrong text gives the same characters as in FFmpeg.
//
// Parameters:
//   - text: the text. The function ignores an incomplete character at the end.
func decode(text string) []rune {
	characters := make([]rune, 0, len(text))
	for len(text) > 0 {
		first, size := rune(text[0]), 1
		switch {
		case first >= 0xF0:
			first, size = first&7, 4
		case first >= 0xE0:
			first, size = first&0xF, 3
		case first >= 0x80:
			first, size = first&0x1F, 2
		}
		if len(text) < size {
			break
		}
		for _, b := range []byte(text[1:size]) {
			first = first<<6 | rune(b&0x3F)
		}
		characters = append(characters, first)
		text = text[size:]
	}
	return characters
}

// encode adds a character to a text in UTF-8. It ignores a number that is too large. It accepts surrogates, which the Go
// library replaces.
//
// Parameters:
//   - out: the text.
//   - r: the character.
func encode(out []byte, r rune) []byte {
	switch {
	case r > utf8.MaxRune:
		return out
	case r >= 0xD800 && r < 0xE000:
		return append(out, 0xE0|byte(r>>12), 0x80|byte(r>>6&0x3F), 0x80|byte(r&0x3F))
	}
	return utf8.AppendRune(out, r)
}

// nextCharacter reads a character and examines its bytes, as the macro GET_UTF8 of FFmpeg does. A wrong sequence of bytes
// gives the character U+FFFD. The end of the text gives the character 0.
//
// Parameters:
//   - text: the text.
func nextCharacter(text string) (r rune, rest string) {
	next := func() uint32 {
		if text == "" {
			return 0
		}
		b := text[0]
		text = text[1:]
		return uint32(b)
	}
	v := next()
	top := v & 0x80 >> 1
	if v&0xC0 == 0x80 || v >= 0xFE {
		return utf8.RuneError, text
	}
	for v&top != 0 {
		b := next() - 0x80
		if b>>6 != 0 {
			return utf8.RuneError, text
		}
		v = v<<6 + b
		top <<= 5
	}
	return rune(v & (top<<1 - 1)), text
}
