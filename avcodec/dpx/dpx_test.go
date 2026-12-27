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

package dpx

import (
	_ "embed"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"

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
func BenchmarkPictures(b *testing.B) { picturetest.Benchmark(b, archive, "dpx/gbrp10be.dpx") }

// newRandomClip returns a clip with random pixels. The clip has all types of pixels, sizes of values and types of packing, and
// also such that the decoder does not support.
//
// Parameters:
//   - seed: selects the clip.
func newRandomClip(seed uint64) *codectest.Clip {
	r := rand.New(rand.NewPCG(seed, 0))
	width, height := 1+r.IntN(50), 1+r.IntN(20)
	data := make([]byte, 2048+r.IntN(4)*4, 1<<16)
	var order binary.AppendByteOrder = binary.BigEndian
	signature := "SDPX"
	if r.IntN(3) == 0 {
		order, signature = binary.LittleEndian, "XPDS"
	}
	put := func(position int, v uint32) { copy(data[position:], order.AppendUint32(nil, v)) }
	short := func(position int, v uint16) { copy(data[position:], order.AppendUint16(nil, v)) }
	float := func(position int, v ...float32) { put(position, math.Float32bits(v[r.IntN(len(v))])) }
	copy(data, signature)
	put(positionStart, uint32(len(data)))
	put(positionSize, uint32(width))
	put(positionSize+4, uint32(height))
	depths := [...]byte{8, 10, 12, 16}
	depth := depths[r.IntN(len(depths))]
	kinds := [...]byte{1, 2, 3, 4, 6, 50, 51, 52, 100, 102, 103}
	copy(data[positionElement:], []byte{kinds[r.IntN(len(kinds))], byte(r.IntN(13)), byte(r.IntN(13)), depth})
	short(positionElement+4, uint16(r.IntN(3)))
	short(positionElement+6, 0)
	if r.IntN(4) == 0 {
		copy(data[positionDevice:], "Scanity")
	} else {
		copy(data[positionCreator:], "a program")
	}
	put(positionAspect, uint32(r.IntN(3)))
	put(positionAspect+4, uint32(r.IntN(3)))
	float(positionFilmRate, 0, 24, 23.976, math.Float32frombits(unknown))
	float(positionVideoRate, 0, 25, 59.94, math.Float32frombits(unknown))
	put(positionTimecode, uint32(r.IntN(2)<<28|r.IntN(10)<<24|r.IntN(6)<<20|r.IntN(10)<<16|r.IntN(0x5959)))
	float(positionBlack, 0, float32(int(16)<<(depth-8)))
	float(positionWhite, float32(int(1)<<depth-1), float32(int(235)<<(depth-8)))
	for range (width*4*int(depth)/8+4)*height + r.IntN(width) {
		data = append(data, byte(r.Uint32()))
	}
	clip := codectest.NewClip("dpx", "DPX ", width, height)
	clip.Packets = [][]byte{data}
	return clip
}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	good := 0
	for seed := range uint64(400) {
		clip := newRandomClip(seed)
		if strings.HasSuffix(clip.Summary(t), " 0 00000000") {
			continue // The C version does not start without a picture.
		}
		good++
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			clip.Compare(t, "-c:v", "dpx")
		})
	}
	if good < 100 {
		t.Errorf("only %d correct pictures", good)
	}
}
