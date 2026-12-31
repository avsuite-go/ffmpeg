// dav1d, inverse transforms: processors without assembly code
// Copyright © 2018-2019, VideoLAN and dav1d authors
// Copyright © 2018-2019, Two Orioles, LLC
// The file COPYING has the licence.

//go:build goexperiment.simd && (wasm || arm64 || (purego && amd64))

package dav1d

// cosine does nothing.
func (s *wordSlots) cosine(*transformPass) int { return 0 }

// addBytes does nothing.
func (s *wordSlots) addBytes([]uint8, int, *transformPass, int, int) bool { return false }
