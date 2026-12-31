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

package text

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/avsuite-go/ffmpeg/internal/typeface"
)

// TestExpand examines templates and their errors.
func TestExpand(t *testing.T) {
	functions := map[string]function{"join": {1, 2, func(name string, a []string) (string, error) {
		return name + "(" + strings.Join(a, ",") + ")", nil
	}}}
	for _, v := range []struct{ template, want, message string }{
		{"", "", ""},
		{`a\%b\\c\`, `a%b\c\`, ""},
		{"<%{join:a b:c}>%{join:'x:}y'}", "<join(a b,c)>join(x:}y)", ""},
		{"100%", "", "stray % near ''"},
		{"%n", "", "stray % near 'n'"},
		{"a %{join:b", "", "unterminated %{} near '{join:b'"},
		{"%{join}", "", "%{join} requires at least 1 arguments"},
		{"%{join:1:2:3}", "", "%{join} requires at most 2 arguments"},
		{"%{join" + strings.Repeat(":1", 40) + "}", "", "%{join} requires at most 2 arguments"},
		{"%{other}", "", "%{other} is not known"},
	} {
		got, err := expand(v.template, functions)
		message := ""
		if err != nil {
			message = err.Error()
		}
		if got != v.want || message != v.message {
			t.Errorf("%q gives %q and the error %q, want %q and %q", v.template, got, message, v.want, v.message)
		}
	}
}

// TestFormats examines the texts for times and numbers.
func TestFormats(t *testing.T) {
	now := time.Date(2026, 3, 4, 5, 6, 7, 89012345, time.UTC)
	for pattern, want := range map[string]string{
		"%Y %H:%M:%S.%N": "2026 05:06:07.089", "%6N|%1N|%9N|%12N": "089012|0|089012|089", "%%N 50%": "%N 50%", "": "",
	} {
		if got := formatDate(pattern, now); got != want {
			t.Errorf("the date %q is %q, want %q", pattern, got, want)
		}
	}
	for _, v := range []struct {
		seconds                float64
		format, delta, pattern string
		want                   string
		hasError               bool
	}{
		{1.5, "flt", "0", "", "1.500000", false},
		{-3661.0004, "hms", "0", "", "-01:01:01.000", false},
		{90000, "hms24hh", "1", "", " 01:00:01.000", false},
		{math.NaN(), "hms", "0", "", " ??:??:??.???", false},
		{0, "gmtime", "01:00", "%M:%S", "01:00", false},
		{0, "hms24", "0", "", "", true},
		{0, "flt", "x", "", "", true},
	} {
		if got, err := formatTime(v.seconds, v.format, v.delta, v.pattern); got != v.want || (err != nil) != v.hasError {
			t.Errorf("the time %g with the format %s is %q and %v, want %q", v.seconds, v.format, got, err, v.want)
		}
	}
	for _, v := range []struct {
		value    float64
		format   string
		digits   int
		want     string
		hasError bool
	}{
		{-5.7, "d", 4, "-005", false}, {-1, "u", 0, "4294967295", false}, {-1, "x", 0, "ffffffff", false}, {171.9, "X", 4, "00AB", false},
		{1e10, "d", 0, "", true}, {math.NaN(), "d", 0, "", true}, {1, "f", 0, "", true}, {1, "", 0, "", true},
	} {
		if got, err := formatInteger(v.value, v.format, v.digits); got != v.want || (err != nil) != v.hasError {
			t.Errorf("%g with the format %q is %q and %v, want %q", v.value, v.format, got, err, v.want)
		}
	}
	if n, err := parseDigits(" 12a"); n != 12 || err != nil {
		t.Errorf("the number of digits is %d and %v, want 12", n, err)
	}
	if _, err := parseDigits("a"); err == nil {
		t.Error("a letter is a number of digits")
	}
	for text, want := range map[string]int{"": 0, " -12px": -12, "+7": 7, "-": 0, "99999999999": math.MaxInt32} {
		if got := leadingInt(text); got != want {
			t.Errorf("the number in %q is %d, want %d", text, got, want)
		}
	}
}

// TestVisualOrder examines a text with two directions.
func TestVisualOrder(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "abc": "abc", "אבג": "גבא", "a אב\nב": "a בא\nב", "لا": "\uFEFB", "\xC3": "", "\xED\xA0\x80": "\xED\xA0\x80",
	} {
		if got := visualOrder(text); got != want {
			t.Errorf("%q becomes %q, want %q", text, got, want)
		}
	}
}

// FuzzLayout finds texts that stop the program.
func FuzzLayout(f *testing.F) {
	data, err := os.ReadFile("testdata/letters.ttf")
	if err != nil {
		f.Fatal(err)
	}
	face, err := typeface.Open(data, 0)
	if err != nil {
		f.Fatal(err)
	}
	f.Add("one\ttwo\n\u0644\u0627 \xFF\xC0\x89\tx", 4)
	f.Add("", 0)
	f.Fuzz(func(t *testing.T, text string, tabSize int) {
		glyphs := &glyphCache{face: face, border: 2, glyphs: map[glyphKey]*glyph{}}
		if err := glyphs.setSize(20); err != nil {
			t.Fatal(err)
		}
		text, _, _ = strings.Cut(visualOrder(text), "\x00")
		l, err := newLayout(text, glyphs, tabSize&0xFFFF)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range l.place(100, -100, 64, func(int) int { return 0 }) {
			if err := m.render(shapeBorder, m.picture); err != nil {
				t.Fatal(err)
			}
		}
	})
}
