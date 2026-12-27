// interpolation in steps, for the vector code and for the assembly code
//
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

// Ported to Go from src/mc_tmpl.c in dav1d 1.6.0.

//go:build (goexperiment.simd && (amd64 || arm64 || wasm)) || (!purego && (amd64 || arm64))

package dav1d

import (
	"unsafe"

	"github.com/avsuite-go/ffmpeg/internal/mocomp"
)

// isByte tells if the type of the samples is uint8. The compiler knows the result.
func isByte[P sample]() bool { return unsafe.Sizeof(P(0)) == 1 }

// sameMemory returns a list with a different type for the same samples.
//
// Parameters:
//   - list: the samples. The size of an element must be the same for the two types.
func sameMemory[Q uint8 | uint16 | int16, P sample](list []P) []Q {
	return unsafe.Slice((*Q)(unsafe.Pointer(unsafe.SliceData(list))), len(list))
}

// filterSource applies the first filter to a block.
//
// Parameters:
//   - dst, stride, step, height, f: refer to [filterBytes].
//   - s: the block.
func filterSource[P sample](dst []int16, stride int, s *interpolation[P], step, height int, f *mocomp.Filter) {
	if isByte[P]() {
		bestFilterBytes(dst, stride, sameMemory[uint8](s.src), s.stride, step, s.width, height, f)
	} else {
		bestFilterWords(dst, stride, sameMemory[int16](s.src), s.stride, step, s.width, height, f)
	}
}

// canRead tells if vector code can read the samples of a block. It reads a maximum of 24 samples after the end of a row.
func (s *interpolation[P]) canRead() bool { return len(s.src) >= (s.height+6)*s.stride+s.width+24 }

// interpolateInSteps is [interpolate] with a different function for each filter. These functions use vectors or assembly.
//
// Parameters: refer to interpolate.
func interpolateInSteps[P sample](dst []P, stride int, s *interpolation[P], rows *middle) {
	if s.across == nil && s.down == nil || !s.canRead() {
		interpolate(dst, stride, s, rows)
		return
	}
	extra := middleBits(s.most)
	switch {
	case s.down == nil:
		f := mocomp.NewFilter(s.across, 32+1<<(6-extra)>>1, 6)
		filterSource(rows[:], 128, s, 1, s.height, &f)
	case s.across == nil:
		f := mocomp.NewFilter(s.down, 32, 6)
		filterSource(rows[:], 128, s, s.stride, s.height, &f)
	default:
		across, down := mocomp.NewFilter(s.across, 1<<(6-extra)>>1, 6-extra), mocomp.NewFilter(s.down, 32<<extra, 6+extra)
		filterSource(rows[:], 128, s, 1, s.height+7, &across)
		bestFilterWords(rows[:], 128, rows[:], 128, 128, s.width, s.height, &down)
	}
	bestStoreRows(dst, stride, rows[:], 128, s.width, s.height, s.most)
	endVectors()
}

// prepareInSteps is [prepare] with the functions of interpolateInSteps.
//
// Parameters: refer to prepare.
func prepareInSteps[P sample](dst []int16, s *interpolation[P], rows *middle) {
	if !s.canRead() || len(dst) < s.width*s.height+16 && s.width < 16 {
		prepare(dst, s, rows)
		return
	}
	extra, bias := middleBits(s.most), middleBias(s.most)
	shift := 6 - extra
	round := int32(1)<<shift>>1 - bias<<shift
	switch {
	case s.across != nil && s.down != nil:
		across, down := mocomp.NewFilter(s.across, 1<<shift>>1, shift), mocomp.NewFilter(s.down, 32-bias<<6, 6)
		filterSource(rows[:], 128, s, 1, s.height+7, &across)
		bestFilterWords(dst, s.width, rows[:], 128, 128, s.width, s.height, &down)
	case s.across != nil:
		f := mocomp.NewFilter(s.across, round, shift)
		filterSource(dst, s.width, s, 1, s.height, &f)
	case s.down != nil:
		f := mocomp.NewFilter(s.down, round, shift)
		filterSource(dst, s.width, s, s.stride, s.height, &f)
	default:
		prepareWhole(dst, s, rows)
	}
	endVectors()
}
