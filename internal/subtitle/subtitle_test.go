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
	"os"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/systemfont"
	"github.com/avsuite-go/imagelibs/ass"
)

const letters = "../../avfilter/text/testdata"

// newSource returns a font without a file.
//
// Parameters:
//   - family: the name.
//   - weight: the weight.
//   - italic: the letters are not upright.
func newSource(family string, weight int, italic bool) *source {
	return &source{
		families: []string{family}, fullNames: []string{family + " Full"}, postScriptName: family + "-PS", weight: weight, bold: weight >= 700,
		italic: italic,
	}
}

// TestFind selects fonts by their names and styles.
func TestFind(t *testing.T) {
	light, usual, bold, italic := newSource("Font", 300, false), newSource("Font", 400, false), newSource("Font", 700, false),
		newSource("Font", 400, true)
	other := newSource("Other", 400, false)
	other.postScript = true
	e := NewEngine(nil)
	e.fonts = []*source{light, usual, bold, italic, other}
	for _, v := range []struct {
		request ass.FontRequest
		want    *source
	}{
		{ass.FontRequest{Family: "Font", Weight: 400}, usual},
		{ass.FontRequest{Family: "fONT", Weight: 200}, light},
		{ass.FontRequest{Family: "Font", Weight: 700}, bold},
		{ass.FontRequest{Family: "Font", Weight: 400, Slant: 100}, italic},
		{ass.FontRequest{Family: "Font Full", Weight: 900}, light},
		{ass.FontRequest{Family: "Font-PS", Weight: 400}, nil},
		{ass.FontRequest{Family: "Other-PS", Weight: 400}, other},
		{ass.FontRequest{Family: "Other Full", Weight: 400}, nil},
		{ass.FontRequest{Family: "Arial", Weight: 400}, nil},
	} {
		if got := e.find(v.request, 0); got != v.want {
			t.Errorf("%+v selects %+v, want %+v", v.request, got, v.want)
		}
	}
}

// TestSystemFonts uses a font of the computer if there is no font with the correct name.
func TestSystemFonts(t *testing.T) {
	e := NewEngine(func() []systemfont.Font { return systemfont.Scan(letters) })
	request := ass.FontRequest{Family: "Missing", Weight: 400}
	face := e.Select(request, 'A')
	if face == nil || face.Index('A', false) == 0 {
		t.Fatal("there is no font for the letter A")
	}
	if e.Select(request, 0) != face {
		t.Error("an equal request gives a different face")
	}
	if e.Select(request, '\U0001F600') != nil {
		t.Error("a font without the character is the result")
	}
}

// TestAddDirectory ignores files that are not fonts.
func TestAddDirectory(t *testing.T) {
	e := NewEngine(nil)
	e.AddDirectory("missing")
	e.AddDirectory(letters)
	if len(e.fonts) != 1 || !e.fonts[0].hasFamily("letters") {
		t.Errorf("the engine has the fonts %+v", e.fonts)
	}
}

// FuzzFont finds font files that stop the program.
func FuzzFont(f *testing.F) {
	data, err := os.ReadFile(letters + "/letters.ttf")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data, "a\u05D0")
	f.Fuzz(func(_ *testing.T, data []byte, text string) {
		e := NewEngine(nil)
		e.AddFile(data)
		if len(e.fonts) == 0 {
			return
		}
		for _, name := range e.fonts[0].families {
			face := e.Select(ass.FontRequest{Family: name, Weight: 700, Vertical: len(text)&1 != 0}, 0)
			if face == nil {
				continue
			}
			runes := []rune(text)
			for _, g := range face.Shape(&ass.Run{Text: runes, End: len(runes), Script: ass.ScriptCommon}) {
				face.Glyph(g.Index, true, true)
			}
		}
	})
}
