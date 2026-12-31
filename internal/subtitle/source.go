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
	"cmp"
	"os"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/avsuite-go/ffmpeg/internal/systemfont"
	"github.com/avsuite-go/ffmpeg/internal/typeface"
	"github.com/avsuite-go/imagelibs/ass"
	"github.com/avsuite-go/imagelibs/freetype"
)

// source is a font that the engine can select.
type source struct {
	families       []string
	fullNames      []string
	postScriptName string
	weight         int
	bold, italic   bool
	postScript     bool // The outlines have the PostScript type.

	name  string // The file of a font of the computer. The contents are nil until the engine needs them.
	file  []byte
	index int            // The number of the font in the file.
	probe *freetype.Font // An open font for the examination of the characters. It can be nil.
}

// openSource examines a font. It returns nil if the font is not usable.
//
// Parameters:
//   - file: the contents of the font file.
//   - index: the number of the font in the file.
//
// Results: the font, and the number of fonts in the file.
func openSource(file []byte, index int) (*source, int) {
	const nameFamily, nameFull = 1, 4
	font, err := freetype.Open(file, index)
	if err != nil {
		return nil, 0
	}
	info := font.Info()
	if !info.Scalable {
		return nil, info.Faces
	}
	s := &source{postScriptName: info.PostScriptName, postScript: info.PostScript, file: file, index: index, probe: font}
	s.weight = fontWeight(info)
	s.bold, s.italic = fontStyle(info)
	for _, n := range info.Names {
		if n.Platform == platformMicrosoft && n.ID == nameFamily {
			s.families = append(s.families, decodeName(n.Text))
		}
		if n.Platform == platformMicrosoft && n.ID == nameFull {
			s.fullNames = append(s.fullNames, decodeName(n.Text))
		}
	}
	if len(s.families) == 0 {
		if info.Family == "" {
			return nil, info.Faces
		}
		s.families = []string{info.Family}
	}
	selectCharmap(font)
	return s, info.Faces
}

// decodeName converts a name from UTF-16 to UTF-8.
func decodeName(name []byte) string {
	units := make([]uint16, len(name)/2)
	for i := range units {
		units[i] = uint16(name[2*i])<<8 | uint16(name[2*i+1])
	}
	text, _, _ := strings.Cut(string(utf16.Decode(units)), "\x00")
	return text
}

// fontStyle tells if a font is bold and if it is italic.
func fontStyle(info *freetype.Info) (bold, italic bool) {
	if info.OS2 == nil {
		return info.Bold, info.Italic
	}
	return info.OS2.Selection&(1<<5) != 0, info.OS2.Selection&1 != 0
}

// fontWeight returns the weight of a font from 100 to 900. Some old fonts have a number from 1 to 9 for it.
func fontWeight(info *freetype.Info) int {
	weight := 0
	if info.OS2 != nil {
		weight = info.OS2.Weight
	}
	switch {
	case weight > 9:
		return weight
	case weight > 0:
		return [...]int{100, 200, 300, 350, 400, 600, 700, 800, 900}[weight-1]
	case info.Bold:
		return 700
	}
	return 400
}

// read reads the file of a font of the computer.
func (s *source) read() bool {
	if s.file == nil {
		s.file, _ = os.ReadFile(s.name)
	}
	return s.file != nil
}

// has tells if the font has a character.
func (s *source) has(char rune) bool {
	if char == 0 {
		return true
	}
	if s.probe == nil {
		if !s.read() {
			return false
		}
		font, err := freetype.Open(s.file, s.index)
		if err != nil {
			return false
		}
		selectCharmap(font)
		s.probe = font
	}
	return s.probe.GlyphIndex(uint32(char)) != 0
}

// open returns a face of the font, or nil.
//
// Parameters:
//   - vertical: the text goes down.
func (s *source) open(vertical bool) *face {
	if !s.read() {
		return nil
	}
	font, err := typeface.Open(s.file, s.index)
	if err != nil {
		return nil
	}
	return newFace(font, vertical)
}

// addSystem adds the fonts of the computer to the list.
func (e *Engine) addSystem() {
	if e.system == nil {
		return
	}
	for _, f := range e.system() {
		const bold = 700
		e.fonts = append(e.fonts, &source{
			families: f.Families, fullNames: f.FullNames, postScriptName: f.PostScriptName, weight: f.Weight, bold: f.Weight >= bold,
			italic: f.Italic, postScript: f.PostScript, name: f.File, index: f.Index,
		})
	}
	e.system = nil
	e.fallback = true
}

// find selects a font, or returns nil.
//
// Parameters:
//   - request: the properties of the font.
//   - char: the font must have this character, if it is not 0.
func (e *Engine) find(request ass.FontRequest, char rune) *source {
	e.addSystem()
	names := []string{request.Family}
	if e.fallback {
		names = append(names, systemfont.Substitutes(cmp.Or(request.Family, "Arial"))...)
		names = append(names, systemfont.Substitutes("sans")...)
	}
	for _, name := range names {
		if s := e.match(name, &request, char); s != nil {
			return s
		}
	}
	if e.fallback {
		if i := slices.IndexFunc(e.fonts, func(s *source) bool { return s.has(char) }); i >= 0 {
			return e.fonts[i]
		}
	}
	return nil
}

// match returns the best font with a name, or nil.
//
// Parameters:
//   - name: the name of a family or of a font.
//   - request: the other properties of the font.
//   - char: the font must have this character, if it is not 0.
func (e *Engine) match(name string, request *ass.FontRequest, char rune) (best *source) {
	lowest := 0
	for _, s := range e.fonts {
		penalty := 0
		switch {
		case s.hasFamily(name):
			penalty = s.penalty(request)
		case !s.hasName(name):
			continue
		}
		if (best == nil || penalty < lowest) && s.has(char) {
			best, lowest = s, penalty
		}
		if penalty == 0 {
			break
		}
	}
	return best
}

// equalNames tells if two names are equal. Only the case of the letters from A to Z has no effect.
func equalNames(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	lower := func(c byte) byte {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		return c
	}
	for i := range len(a) {
		if lower(a[i]) != lower(b[i]) {
			return false
		}
	}
	return true
}

// hasFamily tells if the font belongs to a family.
func (s *source) hasFamily(name string) bool {
	return slices.ContainsFunc(s.families, func(n string) bool { return equalNames(n, name) })
}

// hasName tells if the font has a name. If only one of the two types of names is equal, the type of the outlines decides which one
// is important.
func (s *source) hasName(name string) bool {
	full := slices.ContainsFunc(s.fullNames, func(n string) bool { return equalNames(n, name) })
	postScript := s.postScriptName != "" && equalNames(s.postScriptName, name)
	if s.postScript {
		return postScript
	}
	return full
}

// penalty tells how different the style of a font is from the request.
func (s *source) penalty(request *ass.FontRequest) int {
	penalty, wanted, weight := 0, int(int32(request.Weight)), s.weight
	switch italic := request.Slant != 0; {
	case italic && !s.italic:
		penalty = 1
	case !italic && s.italic:
		penalty = 4
	}
	if wanted > weight+150 && !s.bold {
		weight += 120 // The renderer can make the font bolder.
	}
	return penalty + 73*max(weight-wanted, wanted-weight)/256
}
