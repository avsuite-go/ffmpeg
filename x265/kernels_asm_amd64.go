// The use of the assembly code in the x265 encoder: blocks of pixels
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
	"math/bits"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/x264/pixelasm"
	"github.com/avsuite-go/kernels/base/cpu"
)

// moveRowsAsm copies the rows of a block.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows in bytes.
//   - src, strideS: The input and the distance between its rows in bytes.
//   - width, height: The number of bytes in a row, and the number of rows. The width is 4, 8, 16, 32 or a multiple of 64.
//
//go:noescape
func moveRowsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, width, height int)

// fillRowsAsm fills the rows of a block with a value.
//
// Parameters:
//   - dst, stride: The output and the distance between its rows in bytes.
//   - width, height: The number of bytes in a row, and the number of rows. The width is 4, 8, 16 or a multiple of 32.
//   - pattern: Eight bytes of a row.
//
//go:noescape
func fillRowsAsm(dst unsafe.Pointer, stride, width, height int, pattern uint64)

// subtractAsm is [subtract] for blocks with 4 or 8 columns, or a multiple of 16 columns.
//
//go:noescape
func subtractAsm(dst *int16, strideD int, a *uint8, strideA int, b *uint8, strideB, width, height int)

// addResidualAsm is [addResidual] for blocks with 4, 8 or 16 columns, or a multiple of 32 columns.
//
//go:noescape
func addResidualAsm(dst *uint8, strideD int, a *uint8, strideA int, b *int16, strideB, width, height int)

// planarAsm is [predictPlanar] for blocks with 4, 8, 16 or 32 columns.
//
//go:noescape
func planarAsm(dst *uint8, stride int, edge *uint8, size int)

// slantAsm is [slant] for blocks with 4, 8, 16 or 32 columns. The parameter line is the sample above the first column.
//
//go:noescape
func slantAsm(dst *uint8, stride int, line *uint8, size, angle int)

// turnAsm is [turnSquare] for blocks with 4, 8 or 16 columns.
//
//go:noescape
func turnAsm(dst *uint8, strideD int, src *uint8, strideS, size int)

// hasAssembly is true if the processor can use the assembly code.
var hasAssembly = cpu.HasAssembly()

// moveRows copies the rows of a block with assembly. It returns false if it cannot do this.
//
// Parameters: Refer to moveRowsAsm.
func moveRows(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, width, height int) bool {
	if !hasAssembly || width < 4 || width&(width-1) != 0 || height <= 0 {
		return false
	}
	moveRowsAsm(dst, strideD, src, strideS, width, height)
	return true
}

// fillRows fills the rows of a block with assembly. It returns false if it cannot do this.
//
// Parameters: Refer to fillRowsAsm.
func fillRows(dst unsafe.Pointer, stride, width, height int, pattern uint64) bool {
	if !hasAssembly || width < 4 || width&(width-1) != 0 || height <= 0 {
		return false
	}
	fillRowsAsm(dst, stride, width, height, pattern)
	return true
}

// compareAsm is a function of the package pixelasm that compares two blocks.
type compareAsm func(a *uint8, strideA int, b *uint8, strideB, height int) int

// comparisons has the functions for each width, from 4 to 64 columns. A function is nil if the code must divide the block.
type comparisons [5]compareAsm

// These are the comparisons of blocks. The sums of squares and the transforms have no functions for wide blocks.
var (
	sadFunctions       = comparisons{pixelasm.SAD4, pixelasm.SAD8, pixelasm.SAD16, pixelasm.SAD32, pixelasm.SAD64}
	sseFunctions       = comparisons{pixelasm.SSD4, pixelasm.SSD8, pixelasm.SSD16}
	satdFunctions      = comparisons{pixelasm.SATD4, pixelasm.SATD8, pixelasm.SATD16}     // For 8 or 16 rows.
	satdShortFunctions = comparisons{pixelasm.SATD4x4, pixelasm.SATD8x4, pixelasm.SATD16} // For 4 rows.
)

// isBlock returns true if the assembly code can compare two blocks. It panics if the blocks are larger than their memory.
//
// Parameters: Refer to [sad].
func isBlock(a []uint8, strideA int, b []uint8, strideB, width, height int) bool {
	if (width|height)&3 != 0 || width <= 0 || height <= 0 {
		return false
	}
	_, _ = a[(height-1)*strideA+width-1], b[(height-1)*strideB+width-1]
	return true
}

// compare adds the results for the groups of columns in two blocks.
//
// Parameters: Refer to [sad].
func (f *comparisons) compare(a []uint8, strideA int, b []uint8, strideB, width, height int) int {
	sum := 0
	for x := 0; x < width; {
		// Most blocks need only one function. If not, use the largest function that is not wider than the rest of the block.
		i := min(bits.Len(uint(width-x))-3, len(f)-1)
		for f[i] == nil {
			i--
		}
		sum += f[i](&a[x], strideA, &b[x], strideB, height)
		x += 4 << i
	}
	return sum
}

// sadAsm is [sad] with assembly.
//
// Parameters: Refer to sad.
func sadAsm(a []uint8, strideA int, b []uint8, strideB, width, height int) int {
	if !isBlock(a, strideA, b, strideB, width, height) {
		return sad(a, strideA, b, strideB, width, height)
	}
	return sadFunctions.compare(a, strideA, b, strideB, width, height)
}

// sseAsm is [sse] with assembly.
//
// Parameters: Refer to sse.
func sseAsm(a []uint8, strideA int, b []uint8, strideB, width, height int) uint64 {
	if !isBlock(a, strideA, b, strideB, width, height) {
		return sse(a, strideA, b, strideB, width, height)
	}
	return uint64(sseFunctions.compare(a, strideA, b, strideB, width, height))
}

// sadManyAsm is a [compareManyFunc] with assembly.
//
// Parameters: Refer to compareManyFunc.
func sadManyAsm(source, ref []uint8, stride int, at *[4]int, count, width, height int, costs *[4]int) {
	last := (height-1)*stride + width - 1
	for _, position := range at[:count] {
		_, _ = ref[position], ref[position+last]
	}
	_ = source[(height-1)*sourceStride+width-1]
	var compare func(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)
	if height&3 == 0 && height > 0 {
		switch width {
		case 8:
			compare = pixelasm.SADMany8
		case 16:
			compare = pixelasm.SADMany16
		case 32:
			compare = pixelasm.SADMany32
		case 64:
			compare = pixelasm.SADMany64
		}
	}
	if compare != nil && count > 0 {
		compare(&source[0], sourceStride, &ref[0], stride, height, &at[0], &costs[0], count)
		return
	}
	for i, position := range at[:count] {
		costs[i] = sadAsm(source, sourceStride, ref[position:], stride, width, height)
	}
}

// satdAsm is [satd] with assembly.
//
// Parameters: Refer to satd.
func satdAsm(a []uint8, strideA int, b []uint8, strideB, width, height int) int {
	if !isBlock(a, strideA, b, strideB, width, height) {
		return satd(a, strideA, b, strideB, width, height)
	}
	sum := 0
	for y := 0; y < height; {
		// The sums of 16 rows fit in the vectors.
		rows, functions := partWidth(height-y), &satdFunctions
		if rows == 4 {
			functions = &satdShortFunctions
		}
		sum += functions.compare(a[y*strideA:], strideA, b[y*strideB:], strideB, width, rows)
		y += rows
	}
	return sum
}

// sa8dAsm is [sa8d] with assembly.
//
// Parameters: Refer to sa8d.
func sa8dAsm(a []uint8, strideA int, b []uint8, strideB, width, height int) int {
	if width < 8 {
		return satdAsm(a, strideA, b, strideB, width, height)
	}
	step := min(width, 16)
	if width%step != 0 || height%step != 0 || !isBlock(a, strideA, b, strideB, width, height) {
		return sa8d(a, strideA, b, strideB, width, height)
	}
	compare := pixelasm.SA8D16
	if step == 8 {
		compare = pixelasm.SA8D8
	}
	sum := 0
	for y := 0; y < height; y += step {
		for x := 0; x < width; x += step {
			sum += (compare(&a[y*strideA+x], strideA, &b[y*strideB+x], strideB, step) + 1) >> 1
		}
	}
	return sum
}

// psychoCostAsm is [psychoCost] with assembly.
//
// Parameters: Refer to psychoCost.
func psychoCostAsm(a []uint8, strideA int, b []uint8, strideB, size int) int {
	if !isBlock(a, strideA, b, strideB, size, size) || size&7 != 0 && size != 4 {
		return psychoCost(a, strideA, b, strideB, size)
	}
	if size == 4 {
		return pixelasm.EnergyChange4(&a[0], strideA, &b[0], strideB)
	}
	return pixelasm.EnergyChange8(&a[0], strideA, &b[0], strideB, size)
}

// forParts calls a function for the parts of the columns of a block.
//
// Parameters:
//   - width: The number of columns. It is a multiple of 4.
//   - unit: The number of columns in the wide parts, a power of two.
//   - do: The function. Its parameters are the first column and the number of columns.
func forParts(width, unit int, do func(x, part int)) {
	for x := 0; x < width; {
		part := (width - x) &^ (unit - 1)
		if part == 0 {
			part = partWidth(width - x)
		}
		do(x, part)
		x += part
	}
}

// meanAsm is [mean] with assembly.
//
// Parameters: Refer to mean.
func meanAsm(dst []uint8, strideD int, a []uint8, strideA int, b []uint8, strideB, width, height int) {
	if width&3 != 0 || width <= 0 || height <= 0 {
		mean(dst, strideD, a, strideA, b, strideB, width, height)
		return
	}
	_, _, _ = dst[(height-1)*strideD+width-1], a[(height-1)*strideA+width-1], b[(height-1)*strideB+width-1]
	for x := 0; x < width; {
		part := partWidth(width - x)
		pixelasm.Mean(&dst[x], strideD, &a[x], strideA, &b[x], strideB, part, height)
		x += part
	}
}

// subtractBytes is [subtract] with assembly.
//
// Parameters: Refer to subtract.
func subtractBytes(dst []int16, strideD int, a []uint8, strideA int, b []uint8, strideB, width, height int) {
	if width&3 != 0 || width <= 0 || height <= 0 {
		subtract(dst, strideD, a, strideA, b, strideB, width, height)
		return
	}
	_, _, _ = dst[(height-1)*strideD+width-1], a[(height-1)*strideA+width-1], b[(height-1)*strideB+width-1]
	forParts(width, 16, func(x, part int) {
		subtractAsm(&dst[x], strideD, &a[x], strideA, &b[x], strideB, part, height)
	})
}

// addResidualBytes is [addResidual] with assembly.
//
// Parameters: Refer to addResidual.
func addResidualBytes(dst []uint8, strideD int, prediction []uint8, strideP int, residual []int16, strideR, width, height, limit int) {
	if width&3 != 0 || width <= 0 || height <= 0 || limit != 255 {
		addResidual(dst, strideD, prediction, strideP, residual, strideR, width, height, limit)
		return
	}
	_, _, _ = dst[(height-1)*strideD+width-1], prediction[(height-1)*strideP+width-1], residual[(height-1)*strideR+width-1]
	forParts(width, 32, func(x, part int) {
		addResidualAsm(&dst[x], strideD, &prediction[x], strideP, &residual[x], strideR, part, height)
	})
}

// planarBytes is [predictPlanar] with assembly.
//
// Parameters: Refer to predictPlanar.
func planarBytes(dst []uint8, stride int, edge []uint8, size int) {
	_, _ = dst[(size-1)*(stride+1)], edge[3*size+1]
	planarAsm(&dst[0], stride, &edge[0], size)
}

// slantBytes is [slant] with assembly.
//
// Parameters: Refer to slant.
func slantBytes(dst []uint8, stride int, line []uint8, at, size, angle int) {
	_ = dst[(size-1)*(stride+1)]
	first, last := at+angle>>5, at+(size*angle)>>5
	_, _ = line[min(first, last)], line[max(first, last)+size]
	slantAsm(&dst[0], stride, &line[at], size, angle)
}

// weighAsm is [weighPixels] for a multiple of 16 columns.
//
// Parameters:
//   - dst, src: The output and the input.
//   - stride: The distance between two rows of the input and of the output.
//   - width, height: The size of the block.
//   - factors: The scale and the value for the rounding, from [joinFactors].
//   - precision, shift: The number of bits to add to the pixels, and the number of bits to remove from the products.
//   - offset: The value to add to the result.
//
//go:noescape
func weighAsm(dst, src *uint8, stride, width, height int, factors int32, precision, shift uint, offset int)

// weighBytes is [weighPixels] with assembly.
//
// Parameters: Refer to weighPixels.
func weighBytes(dst, src []uint8, stride, width, height int, w weighting, depth int) {
	wide := width &^ 15
	if fits := int(int16(w.scale)) == w.scale && int(int16(w.round)) == w.round; !fits || wide == 0 || height <= 0 {
		wide = 0
	} else {
		last := (height-1)*stride + width - 1
		_, _ = dst[last], src[last]
		weighAsm(&dst[0], &src[0], stride, wide, height, joinFactors(int32(w.scale), int32(w.round)), uint(interpolationPrecision-depth), uint(w.shift), w.offset)
	}
	if wide < width {
		weighPixels(dst[wide:], src[wide:], stride, width-wide, height, w, depth)
	}
}

// turnBytes is [turnSquare] with assembly.
//
// Parameters: Refer to turnSquare.
func turnBytes(dst []uint8, strideD int, src []uint8, strideS, size int) {
	_, _ = dst[(size-1)*(strideD+1)], src[(size-1)*(strideS+1)]
	step := min(size, 16)
	for y := 0; y < size; y += step {
		for x := 0; x < size; x += step {
			turnAsm(&dst[y*strideD+x], strideD, &src[x*strideS+y], strideS, step)
		}
	}
}

// addAssembly adds the functions in assembly to the tables. The other functions stay the same.
func addAssembly() {
	k := byteKernels.Best
	k.sad, k.sadMany, k.satd, k.sa8d, k.sse, k.psychoCost = sadAsm, sadManyAsm, satdAsm, sa8dAsm, sseAsm, psychoCostAsm
	k.mean, k.subtract, k.addResidual = meanAsm, subtractBytes, addResidualBytes
	k.weigh = weighBytes
	k.planar, k.slant, k.turn = planarBytes, slantBytes, turnBytes
	k.interpolate, k.precise = interpolateAsm, predictPreciseAsm
	byteKernels.AddAssembly(k, hasAssembly)
	levelKernels.AddAssembly(coefficientKernels{
		transform: forwardAsm, sine: forwardSineAsm,
		quantize: quantizeBlock, quantizeSizes: quantizeSizesBlock, dequantize: dequantizeBlock,
	}, hasAssembly)
}
