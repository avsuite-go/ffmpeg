// dav1d, search for the direction of a pattern: processors without assembly code
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018-2021, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego

package dav1d

// directionAssembly is [findDirection] with vectors, because there is no assembly for this processor.
//
// Parameters: refer to findDirection.
func directionAssembly(src []int16, stride int, extra uint) (direction int, variance uint32) {
	return byteOthers.findDirection(src, stride, extra)
}
