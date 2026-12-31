// dav1d, inverse transforms: assembly code
// Copyright © 2018-2019, VideoLAN and dav1d authors
// Copyright © 2018-2019, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && goexperiment.simd

package dav1d

import "github.com/avsuite-go/kernels/base/cpu"

// cosineLevels is the number of the largest transform in assembly: the logarithm of its size less 2.
const cosineLevels = 3

// cosineFactors has the factors of all rotations of the transform with 32 values. The smaller transforms use the first rotations.
var cosineFactors = func() (factors [][2][16]int16) {
	for _, s := range networks[cosineLevels][cosine][0].stages {
		for _, r := range s.rotations {
			var f [2][16]int16
			for i := range f[0] {
				f[0][i], f[1][i] = int16(r.factors[0]>>(i&1*16)), int16(r.factors[1]>>(i&1*16))
			}
			factors = append(factors, f)
		}
	}
	return factors
}()

// hasTransformAssembly tells if the processor can run the assembly code.
var hasTransformAssembly = cpu.HasAssembly()

// cosineAsm does the cosine transform of 8, 16 or 32 slots.
//
//go:noescape
func cosineAsm(slots *[16]int16, factors *[2][16]int16, size int)

// cosine does the first stages of a transform with assembly. It returns the number of these stages.
//
// Parameters:
//   - p: the transform.
func (s *wordSlots) cosine(p *transformPass) int {
	if !hasTransformAssembly || p.kind != cosine || p.level == 0 {
		return 0
	}
	level := min(p.level, cosineLevels)
	cosineAsm(&s[0], &cosineFactors[0], 4<<level)
	return cosineStages[level]
}

// cosineStages is the number of the stages in the networks that the assembly code replaces.
var cosineStages = func() (stages [cosineLevels + 1]int) {
	for level := range stages {
		stages[level] = len(networks[level][cosine][0].stages)
	}
	return stages
}()

// addSlotsAsm is [addSlots] for samples with 8 bits.
//
// Parameters:
//   - dst, stride, slots, width, height: refer to addSlots.
//   - outputs, last: the fields of the transform with these names.
//
//go:noescape
func addSlotsAsm(dst *uint8, stride int, slots *[16]int16, outputs *uint8, last, width, height int)

// addBytes is [addSlots] with assembly. It returns false if the processor does not support it.
//
// Parameters: refer to addSlots.
func (s *wordSlots) addBytes(dst []uint8, stride int, p *transformPass, width, height int) bool {
	if !hasTransformAssembly {
		return false
	}
	_, _ = dst[(height-1)*stride+width-1], p.outputs[height-1]
	addSlotsAsm(&dst[0], stride, &s[0], &p.outputs[0], int(p.last), width, height)
	return true
}
