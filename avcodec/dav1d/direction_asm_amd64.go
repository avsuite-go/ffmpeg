// dav1d, search for the direction of a pattern: assembly code
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018-2021, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego

package dav1d

// findDirectionAsm is [findDirection] in assembly.
//
// Parameters:
//   - src: the first sample.
//   - stride: the distance between two rows in bytes.
//   - extra: the number of bits in a sample minus 8.
//
//go:noescape
func findDirectionAsm(src *int16, stride int, extra uint64) (direction int, variance uint32)

// directionAssembly is [findDirection] with assembly.
//
// Parameters: refer to findDirection.
func directionAssembly(src []int16, stride int, extra uint) (direction int, variance uint32) {
	_, _ = src[stride], src[7*stride+7]
	return findDirectionAsm(&src[0], 2*stride, uint64(extra))
}
