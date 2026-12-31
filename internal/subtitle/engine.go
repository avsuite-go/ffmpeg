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

// Package subtitle gives the renderer of subtitles its fonts, and arranges the letters of its text.
package subtitle

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/avsuite-go/ffmpeg/internal/systemfont"
	"github.com/avsuite-go/imagelibs/ass"
	"github.com/avsuite-go/imagelibs/harfbuzz/bidi"
	"github.com/avsuite-go/imagelibs/harfbuzz/language"
)

// Engine connects the renderer with the libraries for fonts and for text. It implements [ass.Engine]. Do not use an Engine in two
// goroutines at the same time.
type Engine struct {
	fonts    []*source
	system   func() []systemfont.Font // It is nil after the engine called it.
	faces    map[faceKey]*face
	fallback bool // The engine can use a font with a different name.
}

// faceKey identifies a face. The renderer changes the state of a face, thus each request has its own face.
type faceKey struct {
	request ass.FontRequest
	font    *source
}

// NewEngine returns an engine without fonts.
//
// Parameters:
//   - system: returns the fonts of the computer. The engine calls it at the first request. If it is nil, the engine uses only the
//     fonts that the program adds.
func NewEngine(system func() []systemfont.Font) *Engine {
	return &Engine{system: system, faces: map[faceKey]*face{}}
}

// AddFile adds the fonts of a font file. It ignores a file that it cannot read. The fonts have priority before the fonts of the
// computer.
//
// Parameters:
//   - file: the contents.
func (e *Engine) AddFile(file []byte) {
	for i, count := 0, 1; i < count; i++ {
		if s, faces := openSource(file, i); s != nil {
			count = faces
			e.fonts = append(e.fonts, s)
		}
	}
}

// AddDirectory adds the font files in a directory. It ignores the files that it cannot read, and the directories.
//
// Parameters:
//   - name: the directory.
func (e *Engine) AddDirectory(name string) {
	entries, _ := os.ReadDir(name)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if file, err := os.ReadFile(filepath.Join(name, entry.Name())); err == nil {
			e.AddFile(file)
		}
	}
}

// Select implements [ass.Engine].
func (e *Engine) Select(request ass.FontRequest, char rune) ass.Face {
	s := e.find(request, char)
	if s == nil {
		return nil
	}
	key := faceKey{request, s}
	f, ok := e.faces[key]
	if !ok {
		f = s.open(request.Vertical)
		e.faces[key] = f
	}
	if f == nil {
		return nil
	}
	return f
}

// Script implements [ass.Engine].
func (*Engine) Script(char rune) ass.Script { return ass.Script(language.LookupScript(char)) }

// directions are the directions of a paragraph in the package bidi.
var directions = [...]bidi.Direction{ass.Automatic: bidi.Automatic, ass.LeftToRight: bidi.LeftToRight, ass.RightToLeft: bidi.RightToLeft}

// Levels implements [ass.Engine].
func (*Engine) Levels(text []rune, direction ass.Direction, brackets bool) ([]uint8, ass.Direction) {
	var paragraph bidi.Paragraph
	paragraph.Analyze(text, directions[direction], brackets)
	levels := make([]uint8, len(text))
	for i, level := range paragraph.Levels {
		levels[i] = uint8(level)
	}
	if paragraph.Direction == bidi.RightToLeft {
		return levels, ass.RightToLeft
	}
	return levels, ass.LeftToRight
}

// Order implements [ass.Engine].
func (*Engine) Order(text []rune, levels []uint8, direction ass.Direction) []int {
	line := bidi.Line{Classes: make([]bidi.Class, len(text)), Levels: convertLevels(levels), Direction: directions[direction]}
	order := make([]int, len(text))
	for i, char := range text {
		line.Classes[i], order[i] = bidi.ClassOf(char), i
	}
	line.ResetEnd()
	bidi.Reorder(line, order, false)
	return order
}

// Present implements [ass.Engine].
func (*Engine) Present(text []rune, levels []uint8) { bidi.Shape(text, convertLevels(levels)) }

// convertLevels copies levels to the type of the package bidi.
func convertLevels(levels []uint8) []bidi.Level {
	result := make([]bidi.Level, len(levels))
	for i, level := range levels {
		result[i] = bidi.Level(level)
	}
	return result
}
