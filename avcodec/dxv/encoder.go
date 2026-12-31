// Resolume DXV encoder
// Copyright (c) 2024 Emma Worley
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

// Ported to Go from libavcodec/dxvenc.c in FFmpeg 9.1.

package dxv

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "dxv", LongName: "Resolume DXV", Options: []string{"format", "threads"}},
		picture.Formats(avutil.PixelFormatRGBA),
		func(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
			const dxt1 = 0x44585431
			options.NamedInt("format", dxt1, dxt1, dxt1, map[string]int{"dxt1": dxt1})
			return picture.Encoding{
				Parameters: *frames, Threads: picture.ReadThreads(options), New: func() picture.Coder { return new(coder) },
			}, options.Err()
		})
}

// coder compresses pictures to textures with the format DXT1. Then it replaces the words that are equal to earlier words.
type coder struct {
	texture              []byte
	pairs, colors, index wordTable // The positions of the blocks, of their colors, and of their indexes.
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const alignment, headerSize, version = 16, 12, 4 // The program Resolume accepts only pictures with complete blocks of 16x16 pixels.
	c.texture = c.texture[:0]
	var block texture.Pixels
	for y := 0; y < (f.Height+alignment-1)&^(alignment-1); y += texture.Size {
		for x := 0; x < (f.Width+alignment-1)&^(alignment-1); x += texture.Size {
			block.Load(f, x, y, false)
			c.texture = block.AppendDXT1(c.texture)
		}
	}
	start := len(out.Data)
	out.Data = append(append(out.Data, "1TXD"...), version, 0, 0, 0, 0, 0, 0, 0)
	out.Data = c.compress(out.Data)
	binary.LittleEndian.PutUint32(out.Data[start+headerSize-4:], uint32(len(out.Data)-start-headerSize))
	return nil
}

// compress adds the compressed texture to a packet, and returns the packet.
//
// Parameters:
//   - data: the packet.
func (c *coder) compress(data []byte) []byte {
	const blockSize = 8
	count := len(c.texture) / blockSize
	for _, table := range [3]*wordTable{&c.pairs, &c.colors, &c.index} {
		table.reset(count)
	}
	w := wordWriter{data: data}
	for i := range count {
		pair := binary.LittleEndian.Uint64(c.texture[i*blockSize:])
		words := [2]uint32{uint32(pair), uint32(pair >> 32)}
		distances := [2]int{c.colors.exchange(uint64(words[0]), i), c.index.exchange(uint64(words[1]), i)}
		distance := c.pairs.exchange(pair, i)
		if i > 0 { // The first block has no codes.
			w.addDistance(distance)
		}
		if distance != 0 {
			continue
		}
		for j, word := range words {
			if i > 0 {
				w.addDistance(distances[j])
			}
			if distances[j] == 0 {
				w.data = binary.LittleEndian.AppendUint32(w.data, word)
			}
		}
	}
	return w.data
}

// wordWriter writes the codes and the words. Refer to [wordReader].
type wordWriter struct {
	data  []byte
	codes int // The position of the codes. 16 codes come together, before their distances and words.
	count int // The number of codes at this position.
}

// addDistance writes a distance in blocks. A distance of zero means that the word is in the packet.
//
// Parameters:
//   - distance: the distance.
func (w *wordWriter) addDistance(distance int) {
	const most, near, far = 16, 2, 0x102
	if w.count%most == 0 {
		w.codes, w.count = len(w.data), 0
		w.data = append(w.data, 0, 0, 0, 0)
	}
	code := distance
	if distance >= far {
		code = 3
		w.data = binary.LittleEndian.AppendUint16(w.data, uint16(distance-far))
	} else if distance >= near {
		code = 2
		w.data = append(w.data, byte(distance-near))
	}
	w.data[w.codes+w.count/4] |= byte(code << (w.count % 4 * 2))
	w.count++
}

// wordTable is a hash table that has the last position of each word.
type wordTable struct {
	entries []wordEntry
	shift   int
}

// wordEntry is the position of one word.
type wordEntry struct {
	word uint64
	end  int // The position after the word, or 0 if the entry is empty.
}

// reset removes all words.
//
// Parameters:
//   - count: the largest number of words.
func (t *wordTable) reset(count int) {
	size := bits.Len(uint(2 * count)) // At least half of the entries stay empty.
	t.entries = slices.Grow(t.entries[:0], 1<<size)[:1<<size]
	clear(t.entries)
	t.shift = 64 - size
}

// exchange sets the position of a word, and returns the distance to the position before that. The distance is zero if there is none, or
// if it is too large.
//
// Parameters:
//   - word: the word.
//   - position: the new position.
func (t *wordTable) exchange(word uint64, position int) (distance int) {
	const (
		factor   = 0x9E3779B97F4A7C15
		farthest = 0x10101
	)
	for i := int(word * factor >> t.shift); ; i = (i + 1) & (len(t.entries) - 1) {
		e := &t.entries[i]
		if e.end != 0 && e.word != word {
			continue
		}
		if e.end != 0 {
			distance = position + 1 - e.end
		}
		*e = wordEntry{word, position + 1}
		if distance > farthest {
			distance = 0
		}
		return distance
	}
}
