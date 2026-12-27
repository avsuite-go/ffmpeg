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

//go:build goexperiment.simd && (amd64 || arm64 || wasm)

package dovi

import (
	_ "simd/archsimd" // The compiler inlines the methods of vectors only with this import.

	"github.com/avsuite-go/ffmpeg/internal/vec"
)

func init() { regressBlock.Add(vec.NameAVX2, regressBlockAVX2, vec.HasAVX2()) }

// regressBlockAVX2 is [regressBlockPlain] with vectors.
//
// Parameters: refer to regressBlockPlain.
func regressBlockAVX2(dst *block, old *[componentsInPixels]block, p *reshaperPiece) {
	const lanes = 8
	for x := 0; x < blockPixels; x += lanes {
		a, b, c := vec.LoadFloat32x8(old[0][x:]), vec.LoadFloat32x8(old[1][x:]), vec.LoadFloat32x8(old[2][x:])
		ab, ac, bc := a.Mul(b), a.Mul(c), b.Mul(c)
		abc := ab.Mul(c)
		powerA, powerB, powerC, powerAB, powerAC, powerBC, powerABC := a, b, c, ab, ac, bc, abc
		sum := vec.BroadcastFloat32x8(p.constant)
		for order := range p.orders {
			if order > 0 {
				powerA, powerB, powerC, powerAB = powerA.Mul(a), powerB.Mul(b), powerC.Mul(c), powerAB.Mul(ab)
				powerAC, powerBC, powerABC = powerAC.Mul(ac), powerBC.Mul(bc), powerABC.Mul(abc)
			}
			factors := &p.regression[order]
			sum = sum.Add(powerA.Mul(vec.BroadcastFloat32x8(factors[0]))).Add(powerB.Mul(vec.BroadcastFloat32x8(factors[1])))
			sum = sum.Add(powerC.Mul(vec.BroadcastFloat32x8(factors[2]))).Add(powerAB.Mul(vec.BroadcastFloat32x8(factors[3])))
			sum = sum.Add(powerAC.Mul(vec.BroadcastFloat32x8(factors[4]))).Add(powerBC.Mul(vec.BroadcastFloat32x8(factors[5])))
			sum = sum.Add(powerABC.Mul(vec.BroadcastFloat32x8(factors[6])))
		}
		sum.Store(dst[x:])
	}
	vec.ClearUpperHalves()
}
