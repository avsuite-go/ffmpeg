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

// Package systemfont finds the fonts that are installed on the computer. It has the function that the library Fontconfig has for
// FFmpeg.
package systemfont

import (
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
)

// Font is an installed font.
type Font struct {
	File           string
	Index          int // The number of the font in a collection.
	Families       []string
	FullNames      []string
	PostScriptName string
	Weight         int // From 1 to 1000. A usual font has 400, and a bold font has 700.
	Italic         bool
	PostScript     bool // The outlines have the PostScript type.
}

// All returns the fonts of the computer in the order of their file names. Do not change the result. The first call examines the
// files.
var All = sync.OnceValue(func() []Font {
	var fonts []Font
	for _, root := range directories() {
		fonts = append(fonts, Scan(root)...)
	}
	return fonts
})

// directories returns the directories that can have fonts.
func directories() []string {
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "windows":
		return []string{
			filepath.Join(os.Getenv("SystemRoot"), "Fonts"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts"),
		}
	case "darwin":
		return []string{"/System/Library/Fonts", "/Library/Fonts", filepath.Join(home, "Library", "Fonts")}
	case "android":
		return []string{"/system/fonts"}
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return []string{"/usr/share/fonts", "/usr/local/share/fonts", filepath.Join(data, "fonts"), filepath.Join(home, ".fonts")}
}

// Scan returns the fonts in a directory and in the directories below it. The function ignores files that it cannot read.
//
// Parameters:
//   - root: the directory.
func Scan(root string) (fonts []Font) {
	_ = filepath.WalkDir(root, func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(name)) {
		case ".ttf", ".otf", ".ttc", ".otc":
			if file, err := os.Open(name); err == nil {
				fonts = append(fonts, Read(file, name)...)
				_ = file.Close()
			}
		}
		return nil
	})
	return fonts
}

// tableLimit is the largest size of a table that the package reads.
const tableLimit = 1 << 20

// Read returns the properties of the fonts in a file. The result is empty if the file does not have a font.
//
// Parameters:
//   - file: the font file.
//   - name: the name of the file, for the result.
func Read(file io.ReaderAt, name string) (fonts []Font) {
	const collection = "ttcf"
	offsets := []uint32{0}
	if header := readAt(file, 0, 12); string(header[:4]) == collection {
		count := min(binary.BigEndian.Uint32(header[8:]), 1<<10)
		list := readAt(file, 12, int(count)*4)
		offsets = offsets[:0]
		for ; len(list) >= 4; list = list[4:] {
			offsets = append(offsets, binary.BigEndian.Uint32(list))
		}
	}
	for i, offset := range offsets {
		if f, ok := readFont(file, int64(offset)); ok {
			f.File, f.Index = name, i
			fonts = append(fonts, f)
		}
	}
	return fonts
}

// readAt reads bytes. Bytes after the end of the file are zero.
//
// Parameters:
//   - file: the file.
//   - offset, size: the position and the number of the bytes.
func readAt(file io.ReaderAt, offset int64, size int) []byte {
	data := make([]byte, size)
	_, _ = file.ReadAt(data, offset) // A short file is a file without names.
	return data
}

// readFont reads the names and the style of a font.
//
// Parameters:
//   - file: the file.
//   - offset: the position of the table directory.
func readFont(file io.ReaderAt, offset int64) (f Font, ok bool) {
	header := readAt(file, offset, 12)
	f.Weight = 400
	f.PostScript = string(header[:4]) == "OTTO"
	const entrySize = 16
	entries := readAt(file, offset+12, int(binary.BigEndian.Uint16(header[4:]))*entrySize)
	for ; len(entries) > 0; entries = entries[entrySize:] {
		position, size := binary.BigEndian.Uint32(entries[8:]), binary.BigEndian.Uint32(entries[12:])
		table := func() []byte { return readAt(file, int64(position), int(min(size, tableLimit))) }
		switch string(entries[:4]) {
		case "name":
			f.readNames(table())
		case "OS/2":
			if t := table(); len(t) >= 64 {
				if weight := int(binary.BigEndian.Uint16(t[4:])); weight >= 1 && weight <= 1000 {
					f.Weight = weight
				}
				f.Italic = f.Italic || t[63]&1 != 0
			}
		case "head":
			if t := table(); len(t) >= 46 {
				f.Italic = f.Italic || t[45]&2 != 0
			}
		}
	}
	return f, len(f.Families) > 0
}

// readNames reads the names of a font from the table "name".
//
// Parameters:
//   - table: the table.
func (f *Font) readNames(table []byte) {
	if len(table) < 6 {
		return
	}
	count, texts := int(binary.BigEndian.Uint16(table[2:])), int(binary.BigEndian.Uint16(table[4:]))
	add := func(list *[]string, name string) {
		if !slices.Contains(*list, name) {
			*list = append(*list, name)
		}
	}
	const entrySize = 12
	for i := range count {
		at := 6 + i*entrySize
		if at+entrySize > len(table) {
			return
		}
		field := func(n int) int { return int(binary.BigEndian.Uint16(table[at+2*n:])) }
		start := texts + field(5)
		if start+field(4) > len(table) {
			continue
		}
		name := decodeName(field(0), table[start:][:field(4)])
		if name == "" {
			continue
		}
		switch field(3) {
		case 1, 16: // The family for old programs, and the family with more styles.
			add(&f.Families, name)
		case 4:
			add(&f.FullNames, name)
		case 6:
			f.PostScriptName = name
		}
	}
}

// decodeName converts a name to UTF-8. The result is empty if the encoding is not known.
//
// Parameters:
//   - platform: the platform of the name. It selects the encoding.
//   - data: the name.
func decodeName(platform int, data []byte) string {
	const unicode, macintosh, windows = 0, 1, 3
	switch platform {
	case unicode, windows:
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = binary.BigEndian.Uint16(data[2*i:])
		}
		return string(utf16.Decode(units))
	case macintosh:
		if !slices.ContainsFunc(data, func(b byte) bool { return b >= 0x80 }) {
			return string(data)
		}
	}
	return ""
}

// ErrNone tells that the computer has no fonts.
var ErrNone = errors.New("there is no installed font. Give the name of a font file")

// These are the usual fonts for the names that do not name one font.
var (
	sansFonts  = []string{"DejaVu Sans", "Noto Sans", "Liberation Sans", "Arial", "Helvetica", "Segoe UI", "Roboto", "FreeSans"}
	serifFonts = []string{"DejaVu Serif", "Noto Serif", "Liberation Serif", "Times New Roman", "Times", "FreeSerif"}
	monoFonts  = []string{"DejaVu Sans Mono", "Noto Sans Mono", "Liberation Mono", "Courier New", "Menlo", "Courier", "FreeMono"}
)

// general has the lists for the names that do not name one font. It also has fonts with letters of the same width, which replace
// the fonts of Windows and macOS on other systems.
var general = map[string][]string{
	"arial": {"Liberation Sans", "Arimo", "Helvetica"}, "helvetica": {"Liberation Sans", "Arimo", "Arial"},
	"timesnewroman": append([]string{"Liberation Serif", "Tinos", "Times"}, serifFonts...),
	"couriernew":    append([]string{"Liberation Mono", "Cousine", "Courier"}, monoFonts...),
	"sans":          sansFonts, "sansserif": sansFonts, "serif": serifFonts, "mono": monoFonts, "monospace": monoFonts,
}

// simplify removes the differences between names that Fontconfig ignores: the case and the spaces.
func simplify(name string) string {
	return strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(name))
}

// Substitutes returns the names of fonts that can replace a font. The best one is first. The result does not contain the name.
//
// Parameters:
//   - name: the name of a family, or a general name.
func Substitutes(name string) []string { return slices.Clone(general[simplify(name)]) }

// Find returns the best font for a name. If there is no such font, the function returns a usual font without serifs.
//
// Parameters:
//   - name: the name of a family or of a font, or a general name, such as "Sans" or "Monospace".
func Find(name string) (*Font, error) { return find(All(), name) }

// find is [Find] for a list of fonts.
func find(fonts []Font, name string) (*Font, error) {
	names := append([]string{name}, Substitutes(name)...)
	for _, name := range append(names, sansFonts...) {
		if f := best(fonts, simplify(name)); f != nil {
			return f, nil
		}
	}
	if len(fonts) == 0 {
		return nil, ErrNone
	}
	return &fonts[0], nil
}

// best returns the font that has a name and that is the most similar to a font with a usual weight and upright letters.
//
// Parameters:
//   - fonts: the fonts.
//   - name: the result of [simplify].
func best(fonts []Font, name string) (found *Font) {
	same := func(n string) bool { return simplify(n) == name }
	lowest := 0
	for i := range fonts {
		f := &fonts[i]
		penalty := max(f.Weight-400, 400-f.Weight)
		if f.Italic {
			penalty += 1000
		}
		switch {
		case same(f.PostScriptName) || slices.ContainsFunc(f.FullNames, same):
			return f
		case slices.ContainsFunc(f.Families, same) && (found == nil || penalty < lowest):
			found, lowest = f, penalty
		}
	}
	return found
}
