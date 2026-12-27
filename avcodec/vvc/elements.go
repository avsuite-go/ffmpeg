// Elements of VVC slices
// Copyright (C) 2021 Nuo Mi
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

// Ported to Go from libavcodec/vvc/cabac.c in FFmpeg 9.1.

package vvc

import (
	_ "embed"

	"github.com/avsuite-go/ffmpeg/avcodec/cabac"
)

// These are the numbers of the first context of each element of the stream. The comment tells how many contexts an element has,
// if it has more than one.
const (
	contextFilter         = 0                         // 9: 3 for each plane.
	contextFilterSet      = contextFilter + 9         //
	contextCrossFilter    = contextFilterSet + 1      // 6: 3 for each chroma plane.
	contextFilterNumber   = contextCrossFilter + 6    // 2
	contextOffsetMerge    = contextFilterNumber + 2   //
	contextOffsetKind     = contextOffsetMerge + 1    //
	contextSplit          = contextOffsetKind + 1     // 9
	contextSplitQuad      = contextSplit + 9          // 6
	contextSplitVertical  = contextSplitQuad + 6      // 5
	contextSplitBinary    = contextSplitVertical + 5  // 4
	contextNoInter        = contextSplitBinary + 4    // 2
	contextSkip           = contextNoInter + 2        // 3
	contextCopy           = contextSkip + 3           // 3
	contextIntra          = contextCopy + 3           // 2
	contextPalette        = contextIntra + 2          //
	contextColorTransform = contextPalette + 1        //
	contextDirectLuma     = contextColorTransform + 1 //
	contextDirectLumaUp   = contextDirectLuma + 1     //
	contextMatrix         = contextDirectLumaUp + 1   // 4
	contextLine           = contextMatrix + 4         // 2
	contextParts          = contextLine + 2           //
	contextPartsVertical  = contextParts + 1          //
	contextLikely         = contextPartsVertical + 1  //
	contextNotPlanar      = contextLikely + 1         // 2
	contextDirectChroma   = contextNotPlanar + 2      //
	contextDirectChromaUp = contextDirectChroma + 1   //
	contextFromLuma       = contextDirectChromaUp + 1 //
	contextFromLumaSide   = contextFromLuma + 1       //
	contextChromaMode     = contextFromLumaSide + 1   //
	contextMerge          = contextChromaMode + 1     //
	contextLists          = contextMerge + 1          // 6
	contextAffine         = contextLists + 6          // 3
	contextAffineSix      = contextAffine + 3         //
	contextSymmetric      = contextAffineSix + 1      //
	contextReference      = contextSymmetric + 1      // 2
	contextPredictor      = contextReference + 2      //
	contextPrecision      = contextPredictor + 1      // 2
	contextPrecisionStep  = contextPrecision + 2      // 3
	contextWeight         = contextPrecisionStep + 3  //
	contextCoded          = contextWeight + 1         //
	contextHalfCoded      = contextCoded + 1          // 2
	contextQuarterCoded   = contextHalfCoded + 2      //
	contextHalfHorizontal = contextQuarterCoded + 1   // 3
	contextHalfSecond     = contextHalfHorizontal + 3 //
	contextSecondary      = contextHalfSecond + 1     // 3
	contextTransform      = contextSecondary + 3      // 4
	contextCopyAbove      = contextTransform + 4      //
	contextTranspose      = contextCopyAbove + 1      //
	contextRun            = contextTranspose + 1      // 8
	contextRegularMerge   = contextRun + 8            // 2
	contextOffsetVector   = contextRegularMerge + 2   //
	contextOffsetBase     = contextOffsetVector + 1   //
	contextOffsetDistance = contextOffsetBase + 1     //
	contextCombined       = contextOffsetDistance + 1 //
	contextSubMerge       = contextCombined + 1       // 3
	contextSubMergeNumber = contextSubMerge + 3       //
	contextMergeNumber    = contextSubMergeNumber + 1 //
	contextDifference     = contextMergeNumber + 1    //
	contextDifferenceMore = contextDifference + 1     //
	contextCodedLuma      = contextDifferenceMore + 1 // 4
	contextCodedCb        = contextCodedLuma + 4      // 2
	contextCodedCr        = contextCodedCb + 2        // 3
	contextQuantizer      = contextCodedCr + 3        // 2
	contextChromaOffset   = contextQuantizer + 2      //
	contextChromaNumber   = contextChromaOffset + 1   //
	contextNoTransform    = contextChromaNumber + 1   // 2
	contextJoint          = contextNoTransform + 2    // 3
	contextLastX          = contextJoint + 3          // 23
	contextLastY          = contextLastX + 23         // 23
	contextGroupCoded     = contextLastY + 23         // 7
	contextSignificant    = contextGroupCoded + 7     // 63
	contextParity         = contextSignificant + 63   // 33
	contextLarger         = contextParity + 33        // 72
	contextSign           = contextLarger + 72        // 6
	contextCount          = contextSign + 6
)

// initialContexts has the slope and the offset for each context of the three types of slices. The last row has the speeds.
//
//go:embed contexts.bin
var initialContexts string

// entropy reads the elements of the slices.
type entropy struct {
	cabac.Decoder
	contexts [contextCount]cabac.Adaptive
	sizes    [3]int // The typical sizes of the coefficients in each plane.
}

// startContexts sets the contexts to the state at the start of a slice.
//
// Parameters:
//   - s: the slice.
//   - l: the layout of the picture.
func (e *entropy) startContexts(s *slice, l *layout) {
	kind := sliceI - s.SliceType
	if s.CABACInitFlag && s.SliceType != sliceI {
		kind ^= 3
	}
	values, speeds := initialContexts[kind*contextCount:], initialContexts[3*contextCount:]
	quantizer := min(max(s.quantizer, 0), mostQuantizer)
	for i := range e.contexts {
		e.contexts[i].Reset(values[i], speeds[i], quantizer)
	}
	e.startSizes(l)
}

// startSizes sets the typical sizes of the coefficients to the values at the start of a slice.
//
// Parameters:
//   - l: the layout of the picture.
func (e *entropy) startSizes(l *layout) {
	size := 0
	if l.PersistentRiceAdaptationEnabledFlag && l.depth > 11 {
		size = 2 * logarithm(l.depth-10)
	}
	e.sizes = [3]int{size, size, size}
}

// symbol reads a symbol.
//
// Parameters:
//   - context: the number of the context.
func (e *entropy) symbol(context int) int { return e.Adapt(&e.contexts[context]) }

// flag reads a symbol that is true or false.
//
// Parameters:
//   - context: the number of the context.
func (e *entropy) flag(context int) bool { return e.Adapt(&e.contexts[context]) != 0 }

// countOnes reads symbols without a context until the first zero. The result is the number of ones.
//
// Parameters:
//   - most: the largest result.
func (e *entropy) countOnes(most int) (count int) {
	for count < most && e.Direct() != 0 {
		count++
	}
	return count
}

// afterFlag reads a symbol with a context, and then symbols without a context until the first zero. The result is the number of
// ones.
//
// Parameters:
//   - context: the number of the context.
//   - most: the largest result.
func (e *entropy) afterFlag(context, most int) int {
	if !e.flag(context) {
		return 0
	}
	return 1 + e.countOnes(most-1)
}

// number reads a number with a fixed number of bits.
//
// Parameters:
//   - n: the number of bits.
func (e *entropy) number(n int) int {
	if n > 16 {
		return int(e.Bits(n-16))<<16 | int(e.Bits(16))
	}
	return int(e.Bits(n))
}

// truncated reads a number that uses one more bit if it is large.
//
// Parameters:
//   - most: the largest number.
func (e *entropy) truncated(most int) int {
	bits := logarithm(most + 1)
	short := 1<<uint(bits+1) - most - 1 // The number of values that use fewer bits.
	v := e.number(bits)
	if v >= short {
		v = v<<1 | e.Direct() - short
	}
	return v
}

// golomb reads an exponential Golomb code. The result is -1 if the number is too large.
//
// Parameters:
//   - order: the number of bits of the smallest numbers.
//   - most: the largest number.
func (e *entropy) golomb(order, most int) int {
	value := 0
	for e.Direct() != 0 {
		if value += 1 << uint(order); value > most {
			return -1
		}
		order++
	}
	if value += e.number(order); value > most {
		return -1
	}
	return value
}

// limitedGolomb reads an exponential Golomb code with a limited size.
//
// Parameters:
//   - order: the number of bits of the smallest numbers.
//   - mostPrefix: the largest number of ones at the start.
//   - longest: the number of bits after the longest start.
func (e *entropy) limitedGolomb(order, mostPrefix, longest int) int {
	prefix := e.countOnes(mostPrefix)
	size := prefix + order
	if prefix == mostPrefix {
		size = longest
	}
	return e.number(size) + (1<<uint(prefix)-1)<<uint(order)
}

// readDifference reads the difference between a motion vector and its prediction.
func (e *entropy) readDifference() vector {
	var v [2]int32
	for i := range v {
		v[i] = int32(e.symbol(contextDifference))
	}
	for i := range v {
		if v[i] != 0 {
			v[i] += int32(e.symbol(contextDifferenceMore))
		}
	}
	for i := range v {
		if v[i] == 2 {
			v[i] += int32(e.limitedGolomb(1, 15, 17))
		}
		if v[i] != 0 {
			v[i] = e.Sign(v[i])
		}
	}
	return vector{v[0], v[1]}
}

// readReference reads the number of a reference picture.
//
// Parameters:
//   - count: the number of pictures in the list.
func (e *entropy) readReference(count int) (index int) {
	for index < min(count-1, 2) && e.flag(contextReference+index) {
		index++
	}
	if index == 2 {
		index += e.countOnes(count - 3)
	}
	return index
}

// readQuantizer reads the difference between the quantizer and its prediction.
func (e *entropy) readQuantizer() int {
	if !e.flag(contextQuantizer) {
		return 0
	}
	v := 1
	for v < 5 && e.flag(contextQuantizer+1) {
		v++
	}
	if v == 5 {
		size := e.countOnes(6)
		v += 1<<uint(size) - 1 + e.number(size)
	}
	return int(e.Sign(int32(v)))
}

// boolean returns 1 for true and 0 for false.
//
// Parameters:
//   - v: the value.
func boolean(v bool) int {
	if v {
		return 1
	}
	return 0
}
