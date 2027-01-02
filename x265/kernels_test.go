// Tests for the versions of the functions of the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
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

package x265

import (
	"fmt"
	"iter"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"
)

// These are the dimensions of the pictures in the tests of this file.
const (
	testStride = 96
	testRows   = maxCUSize + 9
	testOrigin = 2*testStride + 4

	interpolationOrigin = 4*testStride + 4 // The filters need some rows before the block.
)

// kernelInput has the data for a call of a kernel.
type kernelInput[P sample] struct {
	a, b     []P
	residual []int16
	depth    int
	memory   interpolationMemory
}

// newKernelInput makes random data.
//
// Parameters:
//   - random: The source of the numbers.
//   - depth: The number of bits of a pixel.
//   - extreme: True for only the smallest and the largest pixels.
func newKernelInput[P sample](random *rand.Rand, depth int, extreme bool) *kernelInput[P] {
	const count = testStride * testRows
	in := &kernelInput[P]{a: make([]P, count), b: make([]P, count), residual: make([]int16, count), depth: depth}
	limit := 1<<depth - 1
	for i := range count {
		x, y := random.IntN(limit+1), random.IntN(limit+1)
		if extreme {
			x, y = x>>(depth-1)*limit, y>>(depth-1)*limit
		}
		in.a[i], in.b[i], in.residual[i] = P(x), P(y), int16(x-y)
		if !extreme && i&3 != 0 {
			in.b[i] = in.a[i] // The test for the edges needs equal pixels.
		}
	}
	return in
}

// factorOf returns the largest factor of a filter, or 0.
//
// Parameters:
//   - f: The filter, or nil.
func factorOf(f *interpolationFilter) int8 {
	if f == nil {
		return 0
	}
	return slices.Max(f[:])
}

// kernelOutput has all results of a call.
type kernelOutput[P sample] struct {
	number int
	pixels []P
	words  []int16
	counts [2][saoClasses]int32
}

// kernelCase is a call of one kernel.
type kernelCase[P sample] struct {
	name string
	call func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P])
}

// kernelCases returns calls for all kernels.
//
// Parameters:
//   - sizes: The widths and the heights of the blocks.
func kernelCases[P sample](sizes [][2]int) (cases []kernelCase[P]) {
	add := func(name string, width, height int, call func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P])) {
		cases = append(cases, kernelCase[P]{fmt.Sprintf("%s %dx%d", name, width, height), call})
	}
	for _, size := range sizes {
		w, h := size[0], size[1]
		compare := func(name string, kernel func(k *kernels[P]) compareFunc[P]) {
			add(name, w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				out.number = kernel(k)(in.a[testOrigin:], testStride, in.b, testStride, w, h)
			})
		}
		compare("sad", func(k *kernels[P]) compareFunc[P] { return k.sad })
		compare("satd", func(k *kernels[P]) compareFunc[P] { return k.satd })
		if step := max(min(w, 16), 4); w%step == 0 && h%step == 0 {
			compare("sa8d", func(k *kernels[P]) compareFunc[P] { return k.sa8d })
		}
		add("sse", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
			out.number = int(k.sse(in.a[testOrigin:], testStride, in.b, testStride, w, h))
		})
		if w == h && w != 12 && w != 24 {
			add("psychoCost", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				out.number = k.psychoCost(in.a[testOrigin:], testStride, in.b, testStride, w)
			})
		}
		add("mean", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
			k.mean(out.pixels, w, in.a[testOrigin:], testStride, in.b, testStride, w, h)
		})
		for _, with := range []weight{{scale: 50, log2Denominator: 6, offset: 20}, {scale: 127, log2Denominator: 6, offset: -60}, {scale: 2, offset: -9}} {
			add(fmt.Sprintf("weigh(%d)", with.scale), w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				k.weigh(out.pixels, in.a, w, w-w/32, h, with.factors(in.depth), in.depth) // The last columns can be a part of a vector.
			})
		}
		add("subtract", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
			k.subtract(out.words, w, in.a[testOrigin:], testStride, in.b, testStride, w, h)
		})
		add("addResidual", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
			k.addResidual(out.pixels, w, in.a[testOrigin:], testStride, in.residual, testStride, w, h, 1<<in.depth-1)
		})
		add("sadMany", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
			places, costs := [4]int{testOrigin, 3, testStride + 1, 0}, [4]int{}
			k.sadMany(in.a, in.b, testStride, &places, 3, w, h, &costs)
			for i, v := range costs {
				out.pixels[2*i], out.pixels[2*i+1] = P(v&0xFF), P(v>>8&0xFF)
				out.number += v << (4 * i)
			}
		})
		for _, filters := range [][2]*interpolationFilter{
			{&lumaFilters[1], nil}, {&lumaFilters[2], nil}, {nil, &lumaFilters[2]}, {nil, &lumaFilters[3]}, {&lumaFilters[3], &lumaFilters[1]},
			{&chromaFilters[1], nil}, {nil, &chromaFilters[4]}, {&chromaFilters[3], &chromaFilters[7]}, {nil, nil},
		} {
			across, down := filters[0], filters[1]
			name := fmt.Sprintf("%d %d ", factorOf(across), factorOf(down))
			add("interpolate "+name, w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				k.interpolate(out.pixels, w, in.a, interpolationOrigin, testStride, across, down, w, h, in.depth, &in.memory)
			})
			add("precise "+name, w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				k.precise(1, in.a, interpolationOrigin, testStride, across, down, w, h, in.depth, &in.memory)
				copyBlock(out.words, w, in.memory.predictions[1][:], preciseStride, w, h)
			})
		}
		if w == h && bits.OnesCount(uint(w)) == 1 && w <= maxTUSize {
			add("turn", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				k.turn(out.pixels, w, in.a, testStride, w)
			})
			add("planar", w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) { k.planar(out.pixels, w, in.a, w) })
			for _, angle := range []int{-32, -21, -2, 5, 26} {
				add(fmt.Sprint("slant ", angle), w, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
					k.slant(out.pixels, w, in.a, w, w, angle)
				})
			}
		}
		for kind := range saoBand {
			add(fmt.Sprint("countEdges ", kind), w-1, h, func(k *kernels[P], in *kernelInput[P], out *kernelOutput[P]) {
				k.countEdges(in.a, testStride, in.b, testOrigin, testStride, edgeSteps(kind, testStride), w-1, h, &out.counts[0], &out.counts[1])
			})
		}
	}
	return cases
}

// testKernels compares all versions of the kernels with the plain version.
//
// Parameters:
//   - t: The test.
//   - all: The versions.
//   - depths: The numbers of bits of a pixel.
func testKernels[P sample](t *testing.T, all iter.Seq2[string, kernels[P]], depths ...int) {
	random := rand.New(rand.NewPCG(1, 2))
	plain := plainKernels[P]()
	cases := kernelCases[P]([][2]int{
		{4, 4}, {4, 8}, {4, 16}, {8, 4}, {8, 8}, {8, 16}, {12, 16}, {16, 4}, {16, 12}, {16, 16}, {16, 32}, {24, 32}, {32, 8}, {32, 32}, {48, 64}, {64, 64},
	})
	for _, depth := range depths {
		for i := range 6 {
			in := newKernelInput[P](random, depth, i == 0)
			for name, k := range all {
				for _, c := range cases {
					var out [2]kernelOutput[P]
					for j, version := range []*kernels[P]{&plain, &k} {
						out[j].pixels, out[j].words = make([]P, maxCUSize*maxCUSize+1), make([]int16, maxCUSize*maxCUSize+1)
						c.call(version, in, &out[j])
					}
					want, got := &out[0], &out[1]
					if got.number != want.number || got.counts != want.counts || !slices.Equal(got.pixels, want.pixels) || !slices.Equal(got.words, want.words) {
						t.Errorf("%s, %d bits, %s: the results are different: %d, %d", name, depth, c.name, got.number, want.number)
					}
				}
			}
		}
	}
}

// TestKernels compares the versions of the functions for pixels.
func TestKernels(t *testing.T) {
	t.Run("bytes", func(t *testing.T) { testKernels(t, byteKernels.All(), 8) })
	t.Run("words", func(t *testing.T) { testKernels(t, wordKernels.All(), 8, 10, 12) })
}

// TestBlocks compares the copies and the fills of blocks, which can use assembly, with plain code.
func TestBlocks(t *testing.T) {
	const stride = 150
	for _, width := range []int{2, 4, 6, 8, 12, 16, 24, 32, 48, 64, 128} {
		testBlock[uint8](t, width, stride)
		testBlock[uint16](t, width, stride)
		testBlock[int16](t, width, stride)
	}
}

// testBlock compares the operations for one width and one type with plain code.
//
// Parameters:
//   - t: The test.
//   - width, stride: The number of columns, and the distance between the rows.
func testBlock[T integer](t *testing.T, width, stride int) {
	const height = 5
	src := make([]T, stride*height)
	for i := range src {
		src[i] = T(i*37 + 5)
	}
	copied, filled, want := make([]T, stride*height), make([]T, stride*height), make([]T, stride*height)
	value := ^T(37)
	copyBlock(copied[1:], stride, src[3:], stride, width, height)
	fillBlock(filled[1:], stride, width, height, value)
	for y := range height {
		copy(want[y*stride+1:][:width], src[y*stride+3:])
	}
	if !slices.Equal(copied, want) {
		t.Errorf("%T, %d columns: the copy is different", value, width)
	}
	for i := range want {
		if want[i] = 0; (i+stride-1)%stride < width && i > 0 {
			want[i] = value
		}
	}
	if !slices.Equal(filled, want) {
		t.Errorf("%T, %d columns: the filled block is different", value, width)
	}
}

// TestCoefficientKernels compares the versions of the functions for coefficients.
func TestCoefficientKernels(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	plain := plainCoefficientKernels()
	var memory transformMemory
	for name, k := range levelKernels.All() {
		for i := range 400 {
			size, depth := 4<<(i&3), []int{8, 10, 12}[i%3]
			count := size * size
			limit := 1<<depth - 1
			src, factors := make([]int16, 40*size), make([]int32, count)
			for j := range src {
				src[j] = int16(random.IntN(2*limit+1) - limit)
				switch {
				case i%5 == 0:
					src[j] >>= 4 // The fast transforms have other code for small values.
				case i < 20:
					src[j] = int16(random.IntN(2)*2*limit - limit)
				}
			}
			for j := range factors {
				factors[j] = int32(random.IntN(30000))
			}
			bits, add, shift, scale := uint(14+random.IntN(9)), int32(random.IntN(1<<13)), uint(1+random.IntN(8)), int32(40+random.IntN(3000))
			type result struct {
				levels, sizes, coefficients, restored []int16
				sines                                 [16]int16
				deltas                                []int32
				counts                                [2]int
			}
			var results [2]result
			for j, version := range []*coefficientKernels{&plain, &k} {
				r := &results[j]
				r.levels, r.sizes, r.coefficients = make([]int16, count), make([]int16, count), make([]int16, count)
				r.restored, r.deltas = make([]int16, count), make([]int32, count)
				version.transform(r.coefficients, src, 40, size, depth, &memory)
				version.sine(r.sines[:], src, 40, depth)
				r.counts[0] = version.quantize(r.levels, r.deltas, r.coefficients, factors, bits, add)
				r.counts[1] = version.quantizeSizes(r.sizes, r.coefficients, factors, bits, add)
				version.dequantize(r.restored, r.levels, scale, shift)
			}
			want, got := &results[0], &results[1]
			for _, c := range []struct {
				what string
				same bool
			}{
				{"sine", got.sines == want.sines},
				{"transform", slices.Equal(got.coefficients, want.coefficients)},
				{"quantize", slices.Equal(got.levels, want.levels) && slices.Equal(got.deltas, want.deltas) && got.counts[0] == want.counts[0]},
				{"quantizeSizes", slices.Equal(got.sizes, want.sizes) && got.counts[1] == want.counts[1]},
				{"dequantize", slices.Equal(got.restored, want.restored)},
			} {
				if !c.same {
					t.Fatalf("%s: the result of %s with size %d and %d bits is different", name, c.what, size, depth)
				}
			}
		}
	}
}

// TestLevelMap compares the fast search for coefficients with the plain code.
func TestLevelMap(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for i := range 2000 {
		log2Size, kind := 2+i&3, scanDiagonal
		if log2Size < 4 {
			kind = i >> 2 % scanTypes
		}
		order := coefficientOrder{scan: scanOrders[kind][log2Size-2], kind: kind}
		levels := make([]int16, 1<<(2*log2Size))
		for range 1 + random.IntN(len(levels)) {
			levels[order.scan[random.IntN(1+random.IntN(len(levels)))]] = int16(random.IntN(1 << 16))
		}
		levels[random.IntN(len(levels))] = -256 // At least one is not zero, and its low byte is zero.
		count := 0
		for _, v := range levels {
			count += toInt(v != 0)
		}
		if got := countNonZero(levels); got != count {
			t.Fatalf("%d coefficients are not zero, want %d", got, count)
		}
		var got, want levelMap
		got.find(&order, levels, count)
		want.findPlain(order.scan, levels, count)
		if got != want {
			t.Fatalf("size %d, order %d: the map is %v, want %v", 1<<log2Size, kind, got, want)
		}
	}
}

// benchmarkKernels measures the versions of the functions for a type of pixels.
//
// Parameters:
//   - b: The benchmark.
//   - all: The versions.
//   - depth: The number of bits of a pixel.
func benchmarkKernels[P sample](b *testing.B, all iter.Seq2[string, kernels[P]], depth int) {
	in := newKernelInput[P](rand.New(rand.NewPCG(1, 2)), depth, false)
	out := kernelOutput[P]{pixels: make([]P, maxCUSize*maxCUSize), words: make([]int16, maxCUSize*maxCUSize)}
	for _, c := range kernelCases[P]([][2]int{{4, 4}, {8, 8}, {16, 16}, {64, 64}}) {
		for name, k := range all {
			b.Run(c.name+"/"+name, func(b *testing.B) {
				for b.Loop() {
					c.call(&k, in, &out)
				}
			})
		}
	}
}

// BenchmarkKernels measures the versions of the functions for pixels.
func BenchmarkKernels(b *testing.B) {
	b.Run("8 bits", func(b *testing.B) { benchmarkKernels(b, byteKernels.All(), 8) })
	b.Run("10 bits", func(b *testing.B) { benchmarkKernels(b, wordKernels.All(), 10) })
}

// BenchmarkCoefficientKernels measures the versions of the functions for coefficients.
func BenchmarkCoefficientKernels(b *testing.B) {
	var memory transformMemory
	src, out, factors, deltas := make([]int16, maxTUSize*maxTUSize), make([]int16, maxTUSize*maxTUSize), make([]int32, maxTUSize*maxTUSize), make([]int32, maxTUSize*maxTUSize)
	for i := range src {
		src[i], factors[i] = int16(i*7&0xFF-128), 16384
	}
	for name, k := range levelKernels.All() {
		for size := 4; size <= maxTUSize; size *= 2 {
			n := size * size
			for _, c := range []struct {
				what string
				call func()
			}{
				{"transform", func() { k.transform(out, src, size, size, 8, &memory) }},
				{"sine", func() { k.sine(out, src, size, 8) }},
				{"quantize", func() { k.quantize(out, deltas, src[:n], factors, 20, 1<<18) }},
				{"dequantize", func() { k.dequantize(out, src[:n], 72, 4) }},
			} {
				b.Run(fmt.Sprint(c.what, " ", size, "/", name), func(b *testing.B) {
					for b.Loop() {
						c.call()
					}
				})
			}
		}
	}
}
