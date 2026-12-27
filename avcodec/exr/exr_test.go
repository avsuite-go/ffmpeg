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

package exr

import (
	_ "embed"
	"fmt"
	"runtime"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/picturetest"
)

// archive has small files with the formats and the methods of the decoder.
const archive = "testdata/pictures.zip"

//go:embed testdata/pictures.txt
var list string

// TestPictures compares the decoder with the C version.
func TestPictures(t *testing.T) { picturetest.Check(t, archive, list) }

// FuzzPictures decodes damaged pictures.
func FuzzPictures(f *testing.F) { picturetest.Fuzz(f, archive) }

// randomSummaries has the results of the C version for the first files.
var randomSummaries = []string{
	"gbrpf16le 45x40 1 8ba5ad78",
	"gbrapf32le 3x71 1 660bf284",
	"gbrapf16le 12x70 1 1b9b4a23",
	"rgba64le 60x79 1 fbd63574",
	"rgba64le 82x43 1 5c8c8fea",
	"grayf16le 9x82 1 c3fab9a0",
	"gbrapf32le 24x87 1 4e3cfe62",
	"rgb48le 17x87 1 f9d4a425",
	"rgba64le 50x36 1 df80c7d0",
	"rgba64le 67x81 1 87ccdaa8",
}

// TestRandom compares pictures with random data in the blocks with those of the C version.
func TestRandom(t *testing.T) {
	for seed, want := range randomSummaries {
		if got := newRandomClip(uint64(seed), 100).Summary(t); got != want {
			t.Errorf("file %d: got %q, want %q", seed, got, want)
		}
	}
	for seed := range uint64(200) {
		if runtime.GOARCH != "amd64" && compression(seed%10) >= compressionDWAA {
			continue // The C version rounds the cosine transform differently on such a computer.
		}
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			newRandomClip(seed, 100).Compare(t, "-c:v", "exr", "-cpuflags", "0")
		})
	}
}

// BenchmarkMethods measures the speed for each type of compression.
func BenchmarkMethods(b *testing.B) {
	for method := range uint64(len(blockRows)) {
		clip := newRandomClip(method, 1000)
		b.Run(fmt.Sprint(method), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.SetBytes(int64(clip.Width * clip.Height))
				if clip.Decode(b, func(*avutil.Frame) error { return nil }) != 0 {
					b.Fatal("the decoder refused a picture")
				}
			}
		})
	}
}
