// OpenEXR pictures: the header
// Copyright (c) 2006 Industrial Light & Magic, a division of Lucas Digital Ltd. LLC
// Copyright (c) 2009 Jimmy Christensen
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

// Ported to Go from libavcodec/exr.c in FFmpeg 9.1.

package exr

import (
	"bytes"
	"math"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// compression is the method that compresses the blocks of a picture.
type compression uint8

const (
	compressionRaw compression = iota
	compressionRLE
	compressionZIP1
	compressionZIP16
	compressionPIZ
	compressionPXR24
	compressionB44
	compressionB44A
	compressionDWAA
	compressionDWAB
)

// blockRows is the number of rows in a block of each method, if the picture has no tiles.
var blockRows = [...]int{1, 1, 1, 16, 32, 16, 32, 32, 32, 256}

// sample is the type of the values in a channel.
type sample int

const (
	sampleUint  sample = iota // 32 bits.
	sampleHalf                // Floating point with 16 bits.
	sampleFloat               // Floating point with 32 bits.
	samples                   // The number of types.
)

// size returns the number of bytes of a value.
func (s sample) size() int {
	if s == sampleHalf {
		return 2
	}
	return 4
}

// These are the positions in [header.offsets].
const (
	channelRed = iota
	channelGreen
	channelBlue
	channelAlpha
)

// channelRoles gives the position in [header.offsets] for the name of a channel. A picture with X, Y and Z, or with Y, U and V,
// uses the same planes as a picture with colors.
var channelRoles = map[string]int{
	"R": channelRed, "X": channelRed, "U": channelRed,
	"G": channelGreen, "V": channelGreen, "Y": channelGreen,
	"B": channelBlue, "Z": channelBlue, "W": channelBlue,
	"A": channelAlpha,
}

// letters is a set of channel names with one letter.
type letters uint32

// setOf returns a set.
//
// Parameters:
//   - names: the letters from A to Z.
func setOf(names string) (l letters) {
	for _, c := range names {
		l |= 1 << (c - 'A')
	}
	return l
}

// has returns true if the set contains all letters of a different set.
//
// Parameters:
//   - other: the different set.
func (l letters) has(other letters) bool { return other&^l == 0 }

// header contains the properties of one picture.
type header struct {
	bitio.Bytes
	data []byte // The full packet.

	layer string // The first part of the names of the channels, or an empty text.
	part  int    // The number of the picture in the file.

	compression   compression
	isCompression bool     // The file has the attribute for the method.
	channels      []sample // The types of all channels.
	channelSize   int      // The number of bytes in one pixel of all channels.
	kind          sample   // The type of the visible channels.
	isKind        bool     // The file has a visible channel.
	offsets       [4]int   // The number of bytes in one pixel before each visible channel, or -1.
	isLuma        bool     // The picture has no colors.

	xMin, yMin, xMax, yMax int // The part of the picture that the file contains.
	hasWindow              bool
	width, height          int // The size of the visible picture.
	aspect                 float32
	frameRate              avutil.Rational
	metadata               avutil.Dict

	isTiled, isMultipart  bool
	tileWidth, tileHeight int
}

// text returns the text at a position, which ends before a zero byte. It can end after the position limit of the reader.
//
// Parameters:
//   - position: the position in the packet.
func (h *header) text(position int) string {
	rest := h.data[min(position, len(h.data)):]
	if end := bytes.IndexByte(rest, 0); end >= 0 {
		rest = rest[:end]
	}
	return string(rest)
}

// attribute finds out if the next attribute has a name and a type. If it does, the function moves to the value.
//
// Parameters:
//   - name, kind: the name and the type.
//   - least: the smallest number of bytes from the start of the attribute to the end of the header.
//
// The size is zero if the header ends too early.
func (h *header) attribute(name, kind string, least int) (size int, ok bool) {
	start := h.Position()
	if h.Left() < least || h.text(start) != name || h.text(start+len(name)+1) != kind {
		return 0, false
	}
	h.Skip(len(name) + len(kind) + 2)
	size = int(int32(h.Little32()))
	if size > h.Left() {
		size = 0
	}
	return size, size >= 0
}

// skipAttributes goes to the end of the header of one picture.
func (h *header) skipAttributes() {
	for h.Left() > 0 && h.PeekByte() != 0 {
		for range 2 { // The name and the type.
			for h.Byte() != 0 {
			}
		}
		h.Skip(int(h.Little32()))
	}
}

// skipHeaders goes to the end of the header of the last picture. If stop is true, it goes only to the selected picture.
//
// Parameters:
//   - part: the number of the picture at the position of the reader.
//   - stop: refer to the description.
func (h *header) skipHeaders(part int, stop bool) int {
	for (!stop || part < h.part) && h.Left() > 0 {
		if h.PeekByte() != 0 {
			h.skipAttributes()
		} else {
			h.Skip(1)
			if h.PeekByte() == 0 {
				break
			}
		}
		if stop {
			h.Skip(1)
			part++
		}
	}
	return part
}

// read reads the header of the selected picture and goes to the table with the positions of the blocks.
//
// Parameters:
//   - packet: the data of the picture.
func (h *header) read(packet []byte) error {
	const (
		magic = 20000630

		flagTiled     = 0x02
		flagDeep      = 0x08
		flagMultipart = 0x10
	)
	*h = header{Bytes: bitio.NewBytes(packet), data: packet, layer: h.layer, part: h.part, aspect: h.aspect,
		frameRate: h.frameRate, channels: h.channels[:0], offsets: [4]int{-1, -1, -1, -1}}
	if h.Left() < 10 || h.Little32() != magic {
		return picture.Invalid("OpenEXR header")
	}
	if h.Byte() != 2 {
		return picture.Unsupported("OpenEXR version")
	}
	flags := h.Little24()
	h.isTiled, h.isMultipart = flags&flagTiled != 0, flags&flagMultipart != 0
	if flags&flagDeep != 0 {
		return picture.Unsupported("OpenEXR deep data")
	}
	for part := 0; h.Left() > 0; {
		if h.isMultipart {
			part = h.skipHeaders(part, true)
		}
		if h.PeekByte() == 0 {
			if !h.isMultipart {
				break
			}
			h.Skip(1)
			if part == h.part {
				h.skipHeaders(part, false)
			}
			if h.PeekByte() == 0 {
				break
			}
			part++
		}
		if err := h.readAttribute(); err != nil {
			return err
		}
	}
	switch {
	case !h.isCompression:
		return picture.Invalid("OpenEXR compression")
	case h.isTiled && (h.tileWidth < 1 || h.tileHeight < 1):
		return picture.Invalid("OpenEXR tile size")
	case h.Left() <= 0:
		return picture.Invalid("OpenEXR picture")
	}
	h.Skip(1)
	return nil
}

// attributes are the attributes that have an effect on the picture. The function gets the size of the value.
var attributes = [...]struct {
	name, kind string
	least      int  // Refer to [header.attribute].
	optional   bool // The size can be zero.
	read       func(h *header, size int) error
}{
	{"channels", "chlist", 38, false, (*header).readChannels},
	{"dataWindow", "box2i", 31, false, (*header).readWindow},
	{"displayWindow", "box2i", 34, false, (*header).readSize},
	{"lineOrder", "lineOrder", 25, false, func(h *header, _ int) error {
		if h.Byte() > 2 {
			return picture.Invalid("OpenEXR line order")
		}
		return nil
	}},
	{"pixelAspectRatio", "float", 31, false, func(h *header, _ int) error {
		h.aspect = math.Float32frombits(h.Little32())
		return nil
	}},
	{"compression", "compression", 29, false, func(h *header, _ int) error {
		if v := h.Byte(); !h.isCompression { // The first attribute is the correct one.
			h.compression, h.isCompression = compression(v), true
		}
		return nil
	}},
	{"tiles", "tiledesc", 22, true, (*header).readTiles},
	{"writer", "string", 1, true, func(h *header, size int) error {
		h.setMetadata("writer", h.Next(min(size, 255)))
		return nil
	}},
	{"framesPerSecond", "rational", 33, false, func(h *header, _ int) error {
		h.frameRate.Num = int(int32(h.Little32()))
		h.frameRate.Den = int(int32(h.Little32()))
		return nil
	}},
	{"chunkCount", "int", 23, true, func(h *header, _ int) error {
		h.Skip(4)
		return nil
	}},
	{"type", "string", 16, true, func(h *header, size int) error {
		kind := string(untilZero(h.Next(min(size, 255))))
		for _, known := range [...]string{"scanlineimage", "tiledimage"} {
			if kind == known[:min(size, len(known))] {
				return nil
			}
		}
		return picture.Unsupported("OpenEXR picture type")
	}},
	{"preview", "preview", 16, true, func(h *header, _ int) error {
		count := uint64(h.Little32()) * uint64(h.Little32())
		if count >= uint64(h.Left()+3)/4 {
			return picture.Invalid("OpenEXR preview")
		}
		h.Skip(int(count * 4))
		return nil
	}},
}

// readAttribute reads one attribute. Text with an unknown name becomes metadata.
func (h *header) readAttribute() error {
	for i := range attributes {
		a := &attributes[i]
		if size, ok := h.attribute(a.name, a.kind, a.least); ok {
			if size == 0 && !a.optional {
				return picture.Invalid("OpenEXR attribute")
			}
			return a.read(h, size)
		}
	}
	if h.Left() <= 9 {
		return picture.Invalid("OpenEXR header")
	}
	name, kind := h.readName(), h.readName()
	const longest = 8191
	size := h.Little32()
	value := h.Next(int(min(size, longest)))
	h.Skip(int(size) - len(value))
	if kind == "string" {
		h.setMetadata(name, value)
	}
	return nil
}

// readName reads a text of 255 bytes or less, and the byte after it.
func (h *header) readName() string {
	start := h.Position()
	for h.PeekByte() != 0 && h.Position()-start < 255 {
		h.Skip(1)
	}
	name := string(h.Last(h.Position() - start))
	h.Skip(1)
	return name
}

// setMetadata adds a text to the metadata of the picture.
//
// Parameters:
//   - name: the name.
//   - value: the text, which can have a zero byte at its end.
func (h *header) setMetadata(name string, value []byte) {
	h.metadata.Set(name, string(untilZero(value)))
}

// untilZero returns the bytes before the first zero byte.
//
// Parameters:
//   - text: the bytes.
func untilZero(text []byte) []byte {
	before, _, _ := bytes.Cut(text, []byte{0})
	return before
}

// readChannels reads the list of channels.
//
// Parameters:
//   - size: the number of bytes.
func (h *header) readChannels(size int) error {
	const (
		entry          = 19 // The smallest number of bytes for a channel.
		mostDuplicates = 10
	)
	start, duplicates := h.Position(), 0
	list := bitio.NewBytes(h.Next(size))
	var found letters
	for list.Left() >= entry {
		name := h.text(start + list.Position())
		isMatch := strings.HasPrefix(name, h.layer)
		if h.layer != "" && isMatch {
			skipped := len(h.layer)
			if strings.HasPrefix(name[skipped:], ".") {
				skipped++
			}
			name = name[skipped:]
			list.Skip(skipped)
		}
		name = strings.ToUpper(name)
		role, isVisible := channelRoles[name]
		isVisible = isVisible && isMatch
		if isMatch && len(name) == 1 && name[0] >= 'A' && name[0] <= 'Z' {
			found |= setOf(name)
		}
		for list.Left() > 0 && list.Byte() != 0 {
		}
		if list.Left() < 4 {
			return picture.Invalid("OpenEXR channel")
		}
		kind := list.Little32()
		if kind >= uint32(samples) {
			return picture.Unsupported("OpenEXR pixel type")
		}
		list.Skip(4)
		if x, y := list.Little32(), list.Little32(); x != 1 || y != 1 {
			return picture.Unsupported("OpenEXR subsampling")
		}
		switch {
		case isVisible && h.offsets[role] < 0:
			if h.isKind && h.kind != sample(kind) {
				return picture.Invalid("OpenEXR channel type")
			}
			h.kind, h.isKind = sample(kind), true
			h.offsets[role] = h.channelSize
		case isVisible:
			if duplicates++; duplicates > mostDuplicates {
				return picture.Invalid("OpenEXR channel")
			}
		}
		h.channels = append(h.channels, sample(kind))
		h.channelSize += sample(kind).size()
	}
	switch {
	case found.has(setOf("RGB")), found.has(setOf("XYZ")), found.has(setOf("YUV")):
		h.isLuma = false
		if min(h.offsets[channelRed], h.offsets[channelGreen], h.offsets[channelBlue]) < 0 {
			return picture.Invalid("OpenEXR color channel")
		}
	case found.has(setOf("Y")) && found&setOf("RGBUVXZ") == 0:
		h.isLuma = true
	default:
		return picture.Unsupported("OpenEXR channel combination")
	}
	h.Seek(start + list.Position() + 1)
	return nil
}

// readBox reads the first and the last position of a rectangle.
func (h *header) readBox() (box [4]int32) {
	for i := range box {
		box[i] = int32(h.Little32())
	}
	return box
}

// readWindow reads the position of the part that the file contains.
func (h *header) readWindow(int) error {
	b := h.readBox()
	h.xMin, h.yMin, h.xMax, h.yMax = int(b[0]), int(b[1]), int(b[2]), int(b[3])
	if h.xMin > h.xMax || h.yMin > h.yMax || h.xMax == math.MaxInt32 || h.yMax == math.MaxInt32 ||
		h.xMax-h.xMin >= math.MaxInt32 || h.yMax-h.yMin >= math.MaxInt32 {
		return picture.Invalid("OpenEXR data window")
	}
	h.hasWindow = true
	return nil
}

// readSize reads the size of the visible picture.
func (h *header) readSize(int) error {
	b := h.readBox()
	h.width, h.height = int(b[2]-b[0]+1), int(b[3]-b[1]+1)
	return nil
}

// readTiles reads the size of the tiles.
func (h *header) readTiles(int) error {
	h.tileWidth, h.tileHeight = int(int32(h.Little32())), int(int32(h.Little32()))
	// The byte contains the type of the smaller copies, and the rounding of their sizes. The decoder does not show them.
	if level := h.Byte(); level&15 > 2 || level>>4 > 1 {
		return picture.Unsupported("OpenEXR tile levels")
	}
	return nil
}
