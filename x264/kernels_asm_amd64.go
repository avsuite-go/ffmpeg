// Assembly code for the x264 encoder: the comparison of blocks and their mean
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

// Ported to Go from common/x86/pixel-a.asm and common/x86/mc-a.asm in x264 core 165, commit b35605ac.

//go:build !purego

package x264

import "github.com/avsuite-go/kernels/base/cpu"

// The parameters of the functions for comparisons are the same as those of [compareFunc], and the number of rows. The functions do not
// examine the lengths of the lists. The number of rows is a multiple of 4, if the comment does not give a different number.

// sad16Asm returns the sum of the absolute differences for 16 columns.
//
//go:noescape
func sad16Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// sad8Asm returns the same for 8 columns.
//
//go:noescape
func sad8Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// sad4Asm returns the same for 4 columns.
//
//go:noescape
func sad4Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// sadMany16Asm writes the sum of the absolute differences for 16 columns, for each position in a picture. Refer to [compareManyFunc].
//
//go:noescape
func sadMany16Asm(source *uint8, strideS int, pix *uint8, stride, height int, places, results *[mostPlaces]int, count int)

// sadMany8Asm does the same for 8 columns.
//
//go:noescape
func sadMany8Asm(source *uint8, strideS int, pix *uint8, stride, height int, places, results *[mostPlaces]int, count int)

// ssd16Asm returns the sum of the squared differences for 16 columns.
//
//go:noescape
func ssd16Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// ssd8Asm returns the same for 8 columns.
//
//go:noescape
func ssd8Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// satd16Asm returns the sum of the absolute differences after the transform of 4x4 pixels, for 16 columns.
//
//go:noescape
func satd16Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// satd8Asm returns the same for 8 columns and a multiple of 8 rows.
//
//go:noescape
func satd8Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// satd4Asm returns the same for 4 columns and a multiple of 8 rows.
//
//go:noescape
func satd4Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// satd8x4Asm returns the same for 8 columns and 4 rows.
//
//go:noescape
func satd8x4Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// satd4x4Asm returns the same for 4 columns and 4 rows.
//
//go:noescape
func satd4x4Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// sa8d16Asm returns the sum after the transform of 8x8 pixels, for 16 columns and a multiple of 8 rows. The function does not divide it.
//
//go:noescape
func sa8d16Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// sa8d8Asm returns the same for 8 columns.
//
//go:noescape
func sa8d8Asm(a *uint8, strideA int, b *uint8, strideB, height int) int

// meanAsm writes the mean of two blocks with 16, 8 or 4 columns. The number of rows can be odd.
//
// Parameters: refer to [meanBlocks].
//
//go:noescape
func meanAsm(dst *uint8, strideD int, a *uint8, strideA int, b *uint8, strideB, width, height int)

// The parameters of the functions for a mean value are the same as those of [compareMeanFunc], and the number of rows.

// sadMean16Asm returns the sum of the absolute differences between the source and the mean of two blocks, for 16 columns.
//
//go:noescape
func sadMean16Asm(source, a, b *uint8, stride, height int) int

// sadMean8Asm returns the same for 8 columns.
//
//go:noescape
func sadMean8Asm(source, a, b *uint8, stride, height int) int

// satdMean16Asm returns the same after the transform of 4x4 pixels, for 16 columns.
//
//go:noescape
func satdMean16Asm(source, a, b *uint8, stride, height int) int

// satdMean8Asm returns the same after the transform for 8 columns and a multiple of 8 rows.
//
//go:noescape
func satdMean8Asm(source, a, b *uint8, stride, height int) int

// satdModes4Asm compares the nine predictions of a 4x4 block with the source. Refer to [kernels.satdModes4].
//
// Parameters:
//   - source, p: refer to satdModes4.
//   - orders: refer to [modeOrders].
//   - results: gets the result of each mode. The function also writes the three numbers after them.
//
//go:noescape
func satdModes4Asm(source, p *uint8, orders *[9][2][32]uint8, results *[12]uint32)

// modeOrders has the sources of the samples for each mode of a 4x4 block, without [predictDC]. Each row of the block is there two times.
// The first list is for the mean values of two samples, and the second list is for those of three samples. A value of 128 or more gives
// a zero. For [predictV] and [predictH], the first list is for the neighbors.
var modeOrders = newModeOrders()

// newModeOrders calculates [modeOrders].
func newModeOrders() (orders [9][2][32]uint8) {
	const corner = 5 // The index of the corner in the line of neighbors.
	for mode := range orders {
		for i := range 32 {
			x, y := i&3, i>>3
			part, at := 1, 0
			switch mode {
			case predictV:
				part, at = 0, corner+1+x
			case predictH:
				part, at = 0, corner-1-y
			case predictDDL:
				at = corner + 2 + x + y
			case predictDDR:
				at = corner + x - y
			case predictVL:
				part, at = y&1, corner+1+x+(y+1)/2
			case predictVR:
				if at = corner + x - y/2; at >= corner {
					part = y & 1
				} else {
					at = corner + 1 + 2*x - y
				}
			case predictHD:
				if step := x - 2*y; step < 2 {
					part, at = step&1, corner-1-y+(x+1)/2
				} else {
					at = corner - 1 + step
				}
			case predictHU:
				step := x + 2*y
				if part, at = step&1, corner-2-step/2; at <= 0 {
					part, at = 0, 0 // This is the last sample of the left column.
				}
			}
			orders[mode][part][i], orders[mode][1-part][i] = uint8(at), 128
		}
	}
	return orders
}

// satdModes4 is [kernels.satdModes4] in assembly.
//
// Parameters: refer to satdModes4.
func satdModes4(source, p []uint8, costs *[9]int) {
	_, _ = source[3*sourceStride+3], p[4*outputStride]
	var results [12]uint32
	satdModes4Asm(&source[0], &p[0], &modeOrders, &results)
	for mode := range costs {
		costs[mode] = int(results[mode])
	}
}

// compareWith makes a function that examines the lengths of the lists and then calls assembly.
//
// Parameters:
//   - compare: the assembly.
//   - width, height: the size of the blocks.
func compareWith(compare func(a *uint8, strideA int, b *uint8, strideB, height int) int, width, height int) compareFunc[uint8] {
	return func(a []uint8, strideA int, b []uint8, strideB int) int {
		_, _ = a[(height-1)*strideA+width-1], b[(height-1)*strideB+width-1]
		return compare(&a[0], strideA, &b[0], strideB, height)
	}
}

// compareMeanWith makes a [compareMeanFunc] that examines the lengths of the lists and then calls assembly.
//
// Parameters:
//   - compare: the assembly.
//   - width, height: the size of the blocks.
func compareMeanWith(compare func(source, a, b *uint8, stride, height int) int, width, height int) compareMeanFunc[uint8] {
	return func(source, a, b []uint8, stride int) int {
		last := (height-1)*stride + width - 1
		_, _, _ = source[(height-1)*sourceStride+width-1], a[last], b[last]
		return compare(&source[0], &a[0], &b[0], stride, height)
	}
}

// compareManyAsm makes a [compareManyFunc] that examines the positions and then calls assembly.
//
// Parameters:
//   - compare: the assembly.
//   - width, height: the size of the blocks.
func compareManyAsm(
	compare func(source *uint8, strideS int, pix *uint8, stride, height int, places, results *[mostPlaces]int, count int), width, height int,
) compareManyFunc[uint8] {
	return func(source, pix []uint8, stride int, places, results *[mostPlaces]int, count int) {
		_ = source[(height-1)*sourceStride+width-1]
		last := (height-1)*stride + width - 1
		for _, at := range places[:count] {
			_, _ = pix[at], pix[at+last]
		}
		compare(&source[0], sourceStride, &pix[0], stride, height, places, results, count)
	}
}

// addAssembly adds the kernels in assembly to the table. The other kernels stay the same.
func addAssembly() {
	k := byteKernels.Best
	for size := range blockSizes {
		width, height := blockWidths[size], blockHeights[size]
		if height < 4 {
			continue
		}
		switch width {
		case 16:
			k.sad[size], k.ssd[size] = compareWith(sad16Asm, 16, height), compareWith(ssd16Asm, 16, height)
			k.satd[size], k.sadMany[size] = compareWith(satd16Asm, 16, height), compareManyAsm(sadMany16Asm, 16, height)
			k.sadMean[size], k.satdMean[size] = compareMeanWith(sadMean16Asm, 16, height), compareMeanWith(satdMean16Asm, 16, height)
		case 8:
			k.sad[size], k.ssd[size] = compareWith(sad8Asm, 8, height), compareWith(ssd8Asm, 8, height)
			k.satd[size], k.sadMany[size] = compareWith(satd8Asm, 8, height), compareManyAsm(sadMany8Asm, 8, height)
			k.sadMean[size] = compareMeanWith(sadMean8Asm, 8, height)
			if height >= 8 {
				k.satdMean[size] = compareMeanWith(satdMean8Asm, 8, height)
			}
		case 4:
			k.sad[size], k.satd[size] = compareWith(sad4Asm, 4, height), compareWith(satd4Asm, 4, height)
		}
	}
	k.satd[size8x4], k.satd[size4x4] = compareWith(satd8x4Asm, 8, 4), compareWith(satd4x4Asm, 4, 4)
	k.useComparisons(compareWith(sa8d16Asm, 16, 16), compareWith(sa8d8Asm, 8, 8))

	k.satdModes4 = satdModes4

	otherMean := k.mean
	k.mean = func(dst []uint8, strideD int, a []uint8, strideA int, b []uint8, strideB, width, height int) {
		if width != 16 && width != 8 && width != 4 || height <= 0 {
			otherMean(dst, strideD, a, strideA, b, strideB, width, height)
			return
		}
		_, _, _ = dst[(height-1)*strideD+width-1], a[(height-1)*strideA+width-1], b[(height-1)*strideB+width-1]
		meanAsm(&dst[0], strideD, &a[0], strideA, &b[0], strideB, width, height)
	}
	byteKernels.AddAssembly(k, cpu.HasAssembly())
}
