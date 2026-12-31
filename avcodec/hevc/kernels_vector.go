// Vector code for the HEVC decoder
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

// Ported to Go from libavcodec/hevc/dsp_template.c in FFmpeg 9.1.

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package hevc

import (
	"encoding/binary"
	"math"
	_ "simd/archsimd" // The compiler can then inline the methods of the vectors.
	"unsafe"

	"github.com/avsuite-go/kernels/base/vec"
	"github.com/avsuite-go/kernels/ffmpeg/h26x"
	"github.com/avsuite-go/kernels/ffmpeg/pixelvec"
)

func init() {
	hasAVX2 := vec.HasAVX2()
	byteKernels.Add(vec.NameAVX2, byteVectors, hasAVX2)
	wordKernels.Add(vec.NameAVX2, wordVectors, hasAVX2)
	transformKernels.Add(vec.NameAVX2, invertTransformAVX2, hasAVX2)
}

// byteVectors has the vector functions for samples of 8 bits.
var byteVectors = func() kernels[uint8] {
	bytes := plainKernels[uint8]()
	bytes.addResidual, bytes.fillPlane = addResidualBytesAVX2, fillPlaneAVX2[uint8]
	bytes.deblockLuma = deblockLumaAVX2[uint8]
	return bytes
}()

// wordVectors has the vector functions for samples with more bits.
var wordVectors = func() kernels[uint16] {
	words := plainKernels[uint16]()
	words.addResidual, words.fillPlane = addResidualWordsAVX2, fillPlaneAVX2[uint16]
	words.deblockLuma = deblockLumaAVX2[uint16]
	return words
}()

// addResidualBytesAVX2 is [addResidual] with vectors.
//
// Parameters: refer to addResidual.
func addResidualBytesAVX2(dst area[uint8], residual *[32 * 32]int16, size int, _ int32) {
	if size < 16 {
		for y := range size {
			row := dst.pix[y*dst.stride:]
			var before vec.Uint64x2
			if size == 4 {
				before = before.SetElem(0, uint64(binary.LittleEndian.Uint32(row)))
			} else {
				before = before.SetElem(0, binary.LittleEndian.Uint64(row))
			}
			sum := before.AsUint8x16().ExtendLo8ToUint16().BitsToInt16().AddSaturated(vec.LoadInt16x8(residual[y*size:]))
			sum = sum.Max(vec.Int16x8{}).Min(vec.BroadcastInt16x8(255))
			bytes := sum.AsUint8x16().PermuteOrZero(vec.LoadInt8x16Array(&pixelvec.LowBytes))
			pixelvec.StoreFewBytes(row, bytes, size)
		}
		return
	}
	for y := range size {
		row, in := dst.pix[y*dst.stride:][:size], residual[y*size:][:size]
		for x := 0; x+16 <= size; x += 16 {
			before := vec.LoadUint8x16(row[x:]).ExtendToUint16().BitsToInt16()
			pixelvec.LimitToBytes(before.AddSaturated(vec.LoadInt16x16(in[x:]))).Store(row[x:])
		}
	}
	vec.ClearUpperHalves()
}

// addResidualWordsAVX2 is [addResidual] with vectors.
//
// Parameters: refer to addResidual.
func addResidualWordsAVX2(dst area[uint16], residual *[32 * 32]int16, size int, most int32) {
	if size < 16 {
		limit := vec.BroadcastInt16x8(int16(most))
		for y := range size {
			row, in := pixelvec.Signed(dst.pix[y*dst.stride:]), residual[y*size:]
			if size == 4 {
				before := vec.Int64x2{}.SetElem(0, *(*int64)(unsafe.Pointer(&row[:4][0]))).AsInt16x8()
				sum := before.AddSaturated(vec.LoadInt16x8(in)).Max(vec.Int16x8{}).Min(limit)
				*(*int64)(unsafe.Pointer(&row[0])) = sum.AsInt64x2().GetElem(0)
				continue
			}
			vec.LoadInt16x8(row).AddSaturated(vec.LoadInt16x8(in)).Max(vec.Int16x8{}).Min(limit).Store(row)
		}
		return
	}
	limit := vec.BroadcastInt16x16(int16(most))
	for y := range size {
		row, in := dst.pix[y*dst.stride:][:size], residual[y*size:][:size]
		for x := 0; x+16 <= size; x += 16 {
			before := vec.LoadUint16x16(row[x:]).BitsToInt16()
			pixelvec.LimitWords(before.AddSaturated(vec.LoadInt16x16(in[x:])), limit).Store(row[x:])
		}
	}
	vec.ClearUpperHalves()
}

// columnNumbers has the numbers of the columns, from 1.
var columnNumbers = [32]int16{
	1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32,
}

// fillPlaneAVX2 is [fillPlane] with vectors.
//
// Parameters: refer to fillPlane.
func fillPlaneAVX2[P sample](dst area[P], b *border[P], bits uint) {
	size := 1 << bits
	n, half, unused := vec.BroadcastInt16x16(int16(size)), vec.BroadcastInt32x8(int32(size)), vec.BroadcastUint32x8(uint32(bits+1))
	right, below := int16(b[corner+1+size]), int16(b[corner-1-size])
	limit := vec.BroadcastInt16x16(math.MaxInt16)
	for x := 0; x < size; x += 16 {
		// The function calculates left*(size-column) + right*column + above*(size-row) + below*row.
		columns := vec.LoadInt16x16(columnNumbers[x:])
		low, high := n.Sub(columns).InterleaveLoGrouped(columns), n.Sub(columns).InterleaveHiGrouped(columns)
		above, corners := h26x.LoadSamples(b[corner+1+x:]), vec.BroadcastInt16x16(below)
		aboveLow, aboveHigh := above.InterleaveLoGrouped(corners), above.InterleaveHiGrouped(corners)
		for y := range size {
			sides := vec.BroadcastInt32x8(pixelvec.JoinFactors(int16(b[corner-1-y]), right)).AsInt16x16()
			rows := vec.BroadcastInt32x8(pixelvec.JoinFactors(int16(size-1-y), int16(y+1))).AsInt16x16()
			first := low.DotProductPairs(sides).Add(aboveLow.DotProductPairs(rows)).Add(half).ShiftRight(unused)
			second := high.DotProductPairs(sides).Add(aboveHigh.DotProductPairs(rows)).Add(half).ShiftRight(unused)
			h26x.StoreSamples(dst.pix[y*dst.stride+x:], first.SaturateToInt16ConcatGrouped(second), limit, size-x)
		}
	}
	vec.ClearUpperHalves()
}
