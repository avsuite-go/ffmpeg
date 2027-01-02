// The use of the assembly code in the x265 encoder: the pixels at positions between the pixels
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

//go:build !purego

package x265

import (
	"unsafe"

	"github.com/avsuite-go/kernels/ffmpeg/h26x"
)

// The parameters of the functions for a horizontal filter are:
//   - dst, strideD: The output and the distance between its rows in bytes.
//   - src, strideS: The pixels at the position of the output, and the distance between their rows.
//   - width, height: The size of the block. The width is 4, 8 or a multiple of 16.
//   - filter: The factors.
//   - words: 0 to write pixels, or 1 to write precise values with 16 bits.

// filterRowsAsm applies a horizontal filter with eight factors.
//
//go:noescape
func filterRowsAsm(dst unsafe.Pointer, strideD int, src *uint8, strideS, width, height int, filter *interpolationFilter, words int)

// filterRowsShortAsm applies a horizontal filter that has only the four factors in the middle.
//
//go:noescape
func filterRowsShortAsm(dst unsafe.Pointer, strideD int, src *uint8, strideS, width, height int, filter *interpolationFilter, words int)

// columnFilter applies a vertical filter to a group of columns. The number of rows is a multiple of 2.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows in bytes.
//   - src, strideS: The first row that the filter needs, and the distance between the rows in bytes.
//   - height: The number of rows of the output.
//   - filter: The factors.
type columnFilter func(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

// The functions of the type [columnFilter] have these parts in their names:
//   - filter: The input is pixels. finish: The input is the output of a horizontal filter.
//   - Short: The filter has only the four factors in the middle.
//   - 4, 8, 16: The number of columns.
//   - Bytes: The output is pixels. Words: The output is precise values with 16 bits.

//go:noescape
func filterColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterColumns16BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterColumns16WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns16BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func filterShortColumns16WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishShortColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishShortColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishShortColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

//go:noescape
func finishShortColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)

// columnFilters has the functions for pixels, and finishFilters has those for the output of a horizontal filter. The first index is 1 for a
// filter with four factors, the second index is the logarithm of the number of columns less 2, and the last index is 1 for precise values.
var (
	columnFilters = [2][3][2]columnFilter{
		{{filterColumns4BytesAsm, filterColumns4WordsAsm}, {filterColumns8BytesAsm, filterColumns8WordsAsm}, {filterColumns16BytesAsm, filterColumns16WordsAsm}},
		{{filterShortColumns4BytesAsm, filterShortColumns4WordsAsm}, {filterShortColumns8BytesAsm, filterShortColumns8WordsAsm}, {filterShortColumns16BytesAsm, filterShortColumns16WordsAsm}},
	}
	finishFilters = [2][3][2]columnFilter{
		{{finishColumns4BytesAsm, finishColumns4WordsAsm}, {finishColumns8BytesAsm, finishColumns8WordsAsm}},
		{{finishShortColumns4BytesAsm, finishShortColumns4WordsAsm}, {finishShortColumns8BytesAsm, finishShortColumns8WordsAsm}},
	}
)

// filterMargin is the number of pixels after the end of a block that the horizontal filters can read.
const filterMargin = 12

// filterBlockAsm makes the pixels of a block at a position between the pixels, or their precise values. It returns false if it cannot
// process the block.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows in bytes.
//   - src, at, strideS, across, down, width, height, memory: Refer to [predictPrecise]. One of the filters is not nil.
//   - words: 0 to write pixels, or 1 to write precise values.
func filterBlockAsm(dst unsafe.Pointer, strideD int, src []uint8, at, strideS int, across, down *interpolationFilter, width, height int, memory *interpolationMemory, words int) bool {
	if width&3 != 0 || height&1 != 0 || width <= 0 || height <= 0 || at < h26x.MarginBefore*(strideS+1) ||
		len(src) < at+(height-1+h26x.MarginAfter)*strideS+width+filterMargin {
		return false
	}
	from := unsafe.Pointer(&src[at])
	if down == nil {
		filterRows(dst, strideD, from, strideS, width, height, across, words)
		return true
	}
	// The filter needs these rows before and after the block.
	filters, short, before, more := &columnFilters, 0, h26x.MarginBefore, h26x.MarginBefore+h26x.MarginAfter
	if down[0]|down[1]|down[6]|down[7] == 0 {
		short, before, more = 1, 1, 3
	}
	from, size, largest := unsafe.Add(from, -before*strideS), 1, 16
	if across != nil {
		rows := unsafe.Pointer(&memory.rows)
		filterRows(rows, 2*preciseStride, from, strideS, width, height+more, across, 1)
		filters, from, strideS, size, largest = &finishFilters, rows, 2*preciseStride, 2, 8
	}
	for x := 0; x < width; {
		part := min(partWidth(width-x), largest)
		filters[short][part>>3][words](unsafe.Add(dst, x<<words), strideD, unsafe.Add(from, x*size), strideS, height, down)
		x += part
	}
	return true
}

// filterRows applies a horizontal filter to a block.
//
// Parameters:
//   - dst, strideD, words: Refer to filterBlockAsm.
//   - src, strideS: The first pixel, and the distance between the rows.
//   - width, height: The size of the block. The width is a multiple of 4.
//   - filter: The factors.
func filterRows(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, width, height int, filter *interpolationFilter, words int) {
	apply := filterRowsAsm
	if filter[0]|filter[1]|filter[6]|filter[7] == 0 {
		apply = filterRowsShortAsm
	}
	for x := 0; x < width; {
		part := (width - x) &^ 15
		if part == 0 {
			part = partWidth(width - x)
		}
		apply(unsafe.Add(dst, x<<words), strideD, (*uint8)(unsafe.Add(src, x)), strideS, part, height, filter, words)
		x += part
	}
}

// interpolateAsm is [interpolate] with assembly.
//
// Parameters: Refer to interpolate.
func interpolateAsm(dst []uint8, strideD int, src []uint8, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory) {
	if across != nil || down != nil {
		_ = dst[(height-1)*strideD+width-1]
		if filterBlockAsm(unsafe.Pointer(&dst[0]), strideD, src, at, strideS, across, down, width, height, memory, 0) {
			return
		}
	}
	interpolate(dst, strideD, src, at, strideS, across, down, width, height, depth, memory)
}

// predictPreciseAsm is [predictPrecise] with assembly.
//
// Parameters: Refer to predictPrecise.
func predictPreciseAsm(list int, src []uint8, at, strideS int, across, down *interpolationFilter, width, height, depth int, memory *interpolationMemory) {
	if across != nil || down != nil {
		out := memory.predictions[list][:]
		_ = out[(height-1)*preciseStride+width-1]
		if filterBlockAsm(unsafe.Pointer(&out[0]), 2*preciseStride, src, at, strideS, across, down, width, height, memory, 1) {
			return
		}
	}
	predictPrecise(list, src, at, strideS, across, down, width, height, depth, memory)
}
