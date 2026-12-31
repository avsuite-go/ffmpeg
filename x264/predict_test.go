// Tests of the predictions of the x264 encoder
// Copyright (C) 2003-2025 x264 project
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

package x264

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// directionByDefinition is [predictDirection] with the formulas of the standard. It calculates each sample alone.
//
// Parameters:
//   - dst, size, mode: refer to predictDirection.
//   - line: the neighbors, from the bottom of the left column to the end of the row above the block.
//   - corner: the index of the corner in the line.
func directionByDefinition[P sample](dst, line []P, corner, size, mode int) {
	switch mode {
	case predictDDL:
		top := line[corner+1:][:2*size]
		for y := range size {
			for x := range size {
				i := x + y
				dst[y*outputStride+x] = mean3(top[i], top[i+1], top[min(i+2, 2*size-1)])
			}
		}
	case predictDDR:
		for y := range size {
			for x := range size {
				i := corner + x - y
				dst[y*outputStride+x] = mean3(line[i-1], line[i], line[i+1])
			}
		}
	case predictVR:
		for y := range size {
			for x := range size {
				i := corner + x - y>>1
				switch d := 2*x - y; {
				case d < 0:
					i = corner + 1 + d
					dst[y*outputStride+x] = mean3(line[i-1], line[i], line[i+1])
				case d&1 == 0:
					dst[y*outputStride+x] = mean2(line[i], line[i+1])
				default:
					dst[y*outputStride+x] = mean3(line[i-1], line[i], line[i+1])
				}
			}
		}
	case predictHD:
		for y := range size {
			for x := range size {
				i := corner - y + x>>1
				switch d := 2*y - x; {
				case d < 0:
					i = corner - 1 - d
					dst[y*outputStride+x] = mean3(line[i-1], line[i], line[i+1])
				case d&1 == 0:
					dst[y*outputStride+x] = mean2(line[i-1], line[i])
				default:
					dst[y*outputStride+x] = mean3(line[i-1], line[i], line[i+1])
				}
			}
		}
	case predictVL:
		for y := range size {
			for x := range size {
				i := corner + 1 + x + y>>1
				if y&1 == 0 {
					dst[y*outputStride+x] = mean2(line[i], line[i+1])
				} else {
					dst[y*outputStride+x] = mean3(line[i], line[i+1], line[i+2])
				}
			}
		}
	case predictHU:
		for y := range size {
			for x := range size {
				// The last sample of the column has no sample below it.
				i := corner - 1 - y - x>>1
				last := corner - size
				if x&1 == 0 {
					dst[y*outputStride+x] = mean2(line[max(i, last)], line[max(i-1, last)])
				} else {
					dst[y*outputStride+x] = mean3(line[max(i, last)], line[max(i-1, last)], line[max(i-2, last)])
				}
			}
		}
	}
}

// edgesByDefinition is [filterEdges] with the formulas of the standard. It calculates each sample alone.
//
// Parameters: refer to filterEdges.
func edgesByDefinition[P sample](p []P, edges *edges8[P], neighbors, filters uint) {
	top := p[predictTop:]
	left := func(y int) P { return p[predictLeft+y*outputStride] }
	if filters&hasLeft != 0 {
		edges[15] = mean3(top[0], p[0], left(0))
		edges[14] = mean3(pick(neighbors&hasTopLeft != 0, p[0], left(0)), left(0), left(1))
		for y := 1; y < 7; y++ {
			edges[14-y] = mean3(left(y-1), left(y), left(y+1))
		}
		edges[7] = mean3(left(6), left(7), left(7))
		edges[6] = edges[7]
	}
	if filters&hasTop != 0 {
		edges[16] = mean3(pick(neighbors&hasTopLeft != 0, p[0], top[0]), top[0], top[1])
		for x := 1; x < 7; x++ {
			edges[16+x] = mean3(top[x-1], top[x], top[x+1])
		}
		hasMore := neighbors&hasTopRight != 0
		edges[23] = mean3(top[6], top[7], pick(hasMore, top[8], top[7]))
		if filters&hasTopRight == 0 {
			return
		}
		if !hasMore {
			for x := 24; x <= 32; x++ {
				edges[x] = top[7]
			}
			return
		}
		for x := 8; x < 15; x++ {
			edges[16+x] = mean3(top[x-1], top[x], top[x+1])
		}
		edges[31] = mean3(top[14], top[15], top[15])
		edges[32] = edges[31]
	}
}

// testPredictions compares the predictions with the formulas.
//
// Parameters:
//   - t: the test.
//   - most: the largest value of a sample.
func testPredictions[P sample](t *testing.T, most int) {
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 2000 {
		around := make([]P, 20*outputStride)
		for j := range around {
			if around[j] = P(random.IntN(most + 1)); i&1 == 0 {
				around[j] = P(random.IntN(2) * most)
			}
		}
		got, want := slices.Clone(around), slices.Clone(around)
		predictions := newPredictions4[P]()
		for mode := predictDDL; mode <= predictHU; mode++ {
			var line [13]P
			for y := range 4 {
				line[3-y] = around[predictLeft+y*outputStride]
			}
			copy(line[4:], around[:9])
			directionByDefinition(want[predictBlock:], line[:], 4, 4, mode)
			if predictions[mode](got); !slices.Equal(got, want) {
				t.Fatalf("the prediction of 4x4 samples with mode %d is different", mode)
			}
		}
		for neighbors := range uint(hasAll + 1) {
			var edges, wantEdges edges8[P]
			filterEdges(around, &edges, neighbors, hasAll)
			if edgesByDefinition(around, &wantEdges, neighbors, hasAll); edges != wantEdges {
				t.Fatalf("neighbors %d: the filtered samples are %d, want %d", neighbors, edges, wantEdges)
			}
			for mode := predictDDL; mode <= predictHU; mode++ {
				directionByDefinition(want, wantEdges[:32], 15, 8, mode)
				if predict8x8(got, &edges, mode); !slices.Equal(got, want) {
					t.Fatalf("the prediction of 8x8 samples with mode %d is different", mode)
				}
			}
		}
	}
}

// TestPredictions examines the predictions for the two sizes of a sample.
func TestPredictions(t *testing.T) {
	testPredictions[uint8](t, 255)
	testPredictions[uint16](t, 1023)
}

// newModeBlocks returns the source and the neighbors of a block for the tests of [kernels.satdModes4].
//
// Parameters:
//   - next: returns the next sample.
func newModeBlocks(next func() uint8) (source, around []uint8) {
	source, around = make([]uint8, 4*sourceStride), make([]uint8, 5*outputStride)
	for _, list := range [][]uint8{source, around} {
		for i := range list {
			list[i] = next()
		}
	}
	return source, around
}

// modeCosts compares the predictions of a 4x4 block with the source one after the other. It returns the result of each mode.
//
// Parameters:
//   - source, around: refer to [kernels.satdModes4]. The function changes the block in around.
//   - predictions: the predictions.
//   - compare: the comparison.
func modeCosts(source, around []uint8, predictions *[12]predictFunc[uint8], compare compareFunc[uint8]) (costs [9]int) {
	for mode := range costs {
		predictions[mode](around)
		costs[mode] = compare(source, sourceStride, around[predictBlock:], outputStride)
	}
	return costs
}

// TestModeCosts compares the fast comparison of all modes with a comparison for each mode.
func TestModeCosts(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	fills := []func() uint8{
		func() uint8 { return uint8(random.Uint32()) }, func() uint8 { return uint8(random.Uint32()&1) * 255 },
	}
	predictions := newPredictions4[uint8]()
	for version, k := range byteKernels.All() {
		if k.satdModes4 == nil {
			continue
		}
		for i := range 5000 {
			source, around := newModeBlocks(fills[i&1])
			var got [9]int
			k.satdModes4(source, around, &got)
			if want := modeCosts(source, around, &predictions, k.satd[size4x4]); got != want {
				t.Fatalf("%s: the results are %d, want %d", version, got, want)
			}
		}
	}
}

// BenchmarkModeCosts measures the comparison of all modes of a 4x4 block, in one function and one after the other.
func BenchmarkModeCosts(b *testing.B) {
	value := uint8(0)
	source, around := newModeBlocks(func() uint8 { value = value*5 + 3; return value })
	predictions := newPredictions4[uint8]()
	for version, k := range byteKernels.All() {
		b.Run("one by one/"+version, func(b *testing.B) {
			for b.Loop() {
				modeCosts(source, around, &predictions, k.satd[size4x4])
			}
		})
		if k.satdModes4 != nil {
			b.Run("together/"+version, func(b *testing.B) {
				var costs [9]int
				for b.Loop() {
					k.satdModes4(source, around, &costs)
				}
			})
		}
	}
}

// TestPlane compares the vector code for a slope with the plain code.
func TestPlane(t *testing.T) {
	if !hasVectors {
		t.Skip("this program has no vector code for the slope")
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 5000 {
		bytes := make([]uint8, 17*outputStride)
		for i := range bytes {
			bytes[i] = uint8(random.IntN(2) * 255)
		}
		for _, size := range [][2]int{{16, 16}, {8, 8}, {8, 16}} {
			width, height := size[0], size[1]
			start, stepX, stepY := random.IntN(8000), random.IntN(1400)-700, random.IntN(1400)-700
			got := slices.Clone(bytes)
			for y := range height {
				for x := range width {
					bytes[y*outputStride+x] = clipSample[uint8]((start + x*stepX + y*stepY) >> 5)
				}
			}
			if planeVector(got, width, height, start, stepX, stepY); !slices.Equal(got, bytes) {
				t.Fatalf("the slope %dx%d is different", width, height)
			}
		}
	}
}

// BenchmarkPredictions measures the predictions of small blocks.
func BenchmarkPredictions(b *testing.B) {
	around := make([]uint8, 20*outputStride)
	for i := range around {
		around[i] = uint8(i * 7)
	}
	predictions := newPredictions4[uint8]()
	for mode, name := range map[int]string{predictV: "V", predictDC: "DC", predictDDL: "DDL", predictVR: "VR", predictHU: "HU"} {
		b.Run("4x4 "+name, func(b *testing.B) {
			for b.Loop() {
				predictions[mode](around)
			}
		})
		b.Run("8x8 "+name, func(b *testing.B) {
			var edges edges8[uint8]
			for b.Loop() {
				predict8x8(around, &edges, mode)
			}
		})
	}
	b.Run("edges", func(b *testing.B) {
		var edges edges8[uint8]
		for b.Loop() {
			filterEdges(around, &edges, hasAll, hasAll)
		}
	})
}
