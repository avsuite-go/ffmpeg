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

package systemfont

import (
	"bytes"
	"os"
	"testing"
)

// letters is a font with a small number of letters.
const letters = "../../avfilter/text/testdata"

// TestScan reads the properties of a font.
func TestScan(t *testing.T) {
	fonts := Scan(letters)
	if len(fonts) != 1 {
		t.Fatalf("the directory has %d fonts, want 1", len(fonts))
	}
	f := fonts[0]
	if f.Families[0] != "DejaVu Sans" || f.FullNames[0] != "DejaVu Sans" || f.PostScriptName != "DejaVuSans" || f.Weight != 400 ||
		f.Italic || f.PostScript || f.Index != 0 {
		t.Errorf("the font has the properties %+v", f)
	}
}

// TestFind selects fonts by their names.
func TestFind(t *testing.T) {
	fonts := []Font{
		{File: "a", Families: []string{"Arial"}, FullNames: []string{"Arial Bold"}, Weight: 700},
		{File: "b", Families: []string{"Arial"}, Weight: 400, Italic: true},
		{File: "c", Families: []string{"Arial"}, Weight: 300, PostScriptName: "Arial-Light"},
		{File: "d", Families: []string{"Courier New"}, Weight: 400},
	}
	for name, want := range map[string]string{
		"arial": "c", "Arial Bold": "a", "ARIAL-LIGHT": "c", "Monospace": "d", "Sans": "c", "unknown": "c", "couriernew": "d",
	} {
		if f, err := find(fonts, name); err != nil || f.File != want {
			t.Errorf("the font %q is %v and %v, want %s", name, f, err, want)
		}
	}
	if f, err := find([]Font{{File: "e", Families: []string{"DejaVu Sans"}}, {File: "f", Families: []string{"Liberation Sans"}}}, "Arial"); err != nil || f.File != "f" {
		t.Errorf("the font with the size of Arial is %v and %v", f, err)
	}
	if f, err := find(fonts[3:], "unknown"); err != nil || f.File != "d" {
		t.Errorf("the only font is %v and %v", f, err)
	}
	if _, err := find(nil, "Sans"); err == nil {
		t.Error("the function found a font in an empty list")
	}
}

// FuzzRead finds files that stop the program.
func FuzzRead(f *testing.F) {
	data, err := os.ReadFile(letters + "/letters.ttf")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add(append([]byte("ttcf\x00\x01\x00\x00\x00\x00\x00\x02\x00\x00\x00\x14\x00\x00\x00\x14"), data...))
	f.Fuzz(func(_ *testing.T, data []byte) { Read(bytes.NewReader(data), "") })
}
