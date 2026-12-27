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

package dxv_test

import (
	_ "embed"
	"encoding/binary"
	"testing"

	_ "github.com/avsuite-go/ffmpeg/avcodec/dxv"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/picturetest"
)

// archive has small files with the formats and the methods of the decoders.
const archive = "testdata/pictures.zip"

//go:embed testdata/pictures.txt
var list string

// TestPictures compares the decoders with the C version.
func TestPictures(t *testing.T) { picturetest.Check(t, archive, list) }

// FuzzPictures decodes damaged pictures.
func FuzzPictures(f *testing.F) { picturetest.Fuzz(f, archive) }

// BenchmarkPictures measures the speed of the decoders.
func BenchmarkPictures(b *testing.B) { picturetest.Benchmark(b, archive, "dxv/dxv3-hqwa.nut") }

// TestOldHeader compares random textures with the old header with those of the C version.
func TestOldHeader(t *testing.T) {
	const alpha, old, raw = 0x42, 2, 0x80 // Types of textures.
	codectest.CompareRandom(t, "dxv", "dxv", 200, 1, func(m *codectest.Maker) {
		m.Height += 4
		kind := m.One(alpha, old, 0x20)
		size := (m.Width + 15) / 16 * ((m.Height + 3) / 4) * 32
		if kind == alpha {
			size *= 2
		}
		m.Data = make([]byte, 4)
		if m.IntN(4) == 0 {
			kind |= raw
			m.Noise(size)
		}
		for done := 0; kind&raw == 0 && done < size; {
			if count := 1 + m.IntN(32); done == 0 || m.IntN(3) == 0 {
				m.Data = append(m.Data, byte(count-1))
				m.Noise(count)
				done += count
				continue
			}
			length, distance := m.IntN(20), m.IntN(min(done, 1<<13))
			m.Data = append(m.Data, byte(min(length+1, 7)<<5|distance>>8))
			if length >= 6 {
				m.Data = append(m.Data, byte(length-6))
			}
			m.Data = append(m.Data, byte(distance))
			done += length + 3
		}
		binary.LittleEndian.PutUint32(m.Data, uint32(len(m.Data)-4|kind<<24))
	})
}
