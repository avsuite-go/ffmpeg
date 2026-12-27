// the assembly code without the vector code
//
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && !goexperiment.simd && (amd64 || arm64)

package dav1d

import "github.com/avsuite-go/ffmpeg/internal/mocomp"

// Without GOEXPERIMENT=simd, the program has the assembly code but not the vector code.
func init() { addAssembly() }

// endVectors does nothing. The assembly code already ends the use of vectors.
func endVectors() {}

// prepareWhole is [prepare] for a block that moves by complete samples.
//
// Parameters: refer to prepare.
func prepareWhole[P sample](dst []int16, s *interpolation[P], rows *middle) { prepare(dst, s, rows) }

// The functions below are for blocks that are too near to the end of a list for the assembly code.

// filterBytes applies a filter to samples of 8 bits.
//
// Parameters: refer to [filterLines].
func filterBytes(dst []int16, stride int, src []uint8, from, step, width, height int, f *mocomp.Filter) {
	filterLines(dst, stride, src, from, step, width, height, f)
}

// filterWords applies a filter to values of 16 bits.
//
// Parameters: refer to [filterLines].
func filterWords(dst []int16, stride int, src []int16, from, step, width, height int, f *mocomp.Filter) {
	filterLines(dst, stride, src, from, step, width, height, f)
}

// filterLines applies a filter to a block.
//
// Parameters:
//   - dst: the output. It can be the same memory as the values.
//   - stride: the distance between two rows of the output.
//   - src: the values, from the first one that the filter uses.
//   - from: the distance between two rows of the values.
//   - step: the distance between two values for the filter.
//   - width, height: the size of the output.
//   - f: the filter.
func filterLines[S uint8 | int16](dst []int16, stride int, src []S, from, step, width, height int, f *mocomp.Filter) {
	for y := range height {
		in, out := src[y*from+f.First*step:], dst[y*stride:][:width]
		for x := range out {
			sum := f.Round
			for i, tap := range f.Taps[:2*f.Pairs] {
				sum += int32(in[x+i*step]) * int32(tap)
			}
			out[x] = int16(sum >> f.Shift)
		}
	}
}

// storeRows writes the results of a filter as samples.
//
// Parameters:
//   - dst, stride: the output, and the distance between two rows.
//   - src, from: the values, and the distance between two rows.
//   - width, height: the size of the block.
//   - most: the largest value of a sample.
func storeRows[P sample](dst []P, stride int, src []int16, from, width, height int, most int32) {
	for y := range height {
		in := src[y*from:][:width]
		for x, v := range in {
			dst[y*stride+x] = P(min(max(int32(v), 0), most))
		}
	}
}
