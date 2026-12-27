// VP9: assembly code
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

//go:build !purego && (amd64 || arm64)

package vp9

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/cpu"
)

// repeatedTaps has a vector of 32 bytes for each pair of factors of a filter. The vector contains only this pair.
type repeatedTaps [4][4]uint64

// repeatTaps makes the vectors of a filter. No factor can be 128.
//
// Parameters:
//   - f: the filter.
func repeatTaps(f *taps) (r repeatedTaps) {
	for i := range r {
		v := uint64(uint16(f[2*i]&0xFF|f[2*i+1]<<8)) * (math.MaxUint64 / math.MaxUint16)
		r[i] = [4]uint64{v, v, v, v}
	}
	return r
}

// filterRowsAsm filters the samples of rows in assembly.
//
// Parameters:
//   - dst, src: the first sample of the output and the first sample that the filter uses.
//   - dstStride, srcStride: the distances between two rows.
//   - width, height: the size of the output. The width is 32 or less.
//   - f: the filter.
//   - mix: the output is the mean of the result and the old samples.
//
//go:noescape
func filterRowsAsm(dst, src *uint8, dstStride, srcStride, width, height int, f *repeatedTaps, mix bool)

// filterColumnsAsm is filterRowsAsm for a filter that uses the samples of columns.
//
// Parameters: refer to filterRowsAsm.
//
//go:noescape
func filterColumnsAsm(dst, src *uint8, dstStride, srcStride, width, height int, f *repeatedTaps, mix bool)

// addAssembly adds the assembly code to the table of functions.
func addAssembly() {
	k := byteKernels.Best
	k.filter, k.filterEdge = filterBlockAsm, filterEdgeAsm
	byteKernels.Add("asm", k, cpu.HasAssembly())
}

// filterBlockAsm is [filterBlock] in assembly.
//
// Parameters: refer to filterFunc.
func filterBlockAsm(dst, src area[uint8], step, width, height int, f *taps, mix bool, most int32) {
	total := (width + vectorSize - 1) &^ (vectorSize - 1)
	if !canRead(src, 7*step+total, height) {
		filterBlock(dst, src, step, width, height, f, mix, most)
		return
	}
	pairs := repeatTaps(f)
	part := min(width, vectorSize)
	for x := 0; x < width; x += vectorSize {
		// A call through a variable is slow, because Go then allocates memory for the pairs.
		if step == 1 {
			filterRowsAsm(&dst.pix[x], &src.pix[x], dst.stride, src.stride, part, height, &pairs, mix)
		} else {
			filterColumnsAsm(&dst.pix[x], &src.pix[x], dst.stride, src.stride, part, height, &pairs, mix)
		}
	}
}
