// The arithmetic coder of the x265 encoder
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

// Ported to Go from encoder/entropy.cpp and common/contexts.h in x265 4.2, commit e444744c.

package x265

import "math/bits"

// These are the positions of the contexts of each symbol in the state of the entropy coder.
const (
	contextSplit         = 0
	contextSkip          = 3
	contextMerge         = 6
	contextMergeIndex    = 7
	contextShape         = 8
	contextPredMode      = 12
	contextLumaMode      = 13
	contextChromaMode    = 14
	contextDeltaQP       = 16
	contextDirection     = 19
	contextReference     = 24
	contextVector        = 26
	contextCBF           = 28
	contextTransform     = 35
	contextRootCBF       = 38
	contextGroups        = 39
	contextFlags         = 43
	contextLast          = 85
	contextOne           = 121
	contextTwo           = 145
	contextVectorIndex   = 151
	contextSAOMerge      = 152
	contextSAOType       = 153
	contextTransformSkip = 154
	contextBypass        = 156
	contextCount         = 157

	groupContexts      = 2  // The number of contexts for the flags of the groups in each type of plane.
	flagContextsLuma   = 27 // The number of contexts for the flags of the coefficients in the plane of the brightness.
	lastContexts       = 18 // The number of contexts for one part of the position of the last coefficient.
	lastContextsLuma   = 15
	oneContextsLuma    = 16 // The number of contexts for the flags of the coefficients larger than 1.
	oneContextsChroma  = 8
	twoContextsLuma    = 4 // The number of contexts for the flags of the coefficients larger than 2.
	twoContextsChroma  = 2
	cbfContexts        = 7
	oneFlagLimit       = 8     // The number of flags for coefficients larger than 1 in a group.
	riceLimit          = 3     // The largest number of bits before the code of a coefficient changes.
	signHidingDistance = 4     // The smallest distance between the first and the last coefficient that hides a sign.
	equalBitCost       = 32768 // The cost of a bit with equal probabilities.
)

// contextStarts has the start value of each context. The first index is the type of the slice.
var contextStarts = [3][contextCount]uint8{
	{
		107, 139, 126,
		197, 185, 201,
		154,
		137,
		154, 139, 154, 154,
		134,
		183,
		152, 139,
		154, 154, 154,
		95, 79, 63, 31, 31,
		153, 153,
		169, 198,
		153, 111, 149, 92, 167, 154, 154,
		224, 167, 122,
		79,
		121, 140, 61, 154,
		170, 154, 139, 153, 139, 123, 123, 63, 124, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 170, 153, 138, 138, 122, 121, 122, 121, 167, 151, 183, 140, 151, 183, 140,
		125, 110, 124, 110, 95, 94, 125, 111, 111, 79, 125, 126, 111, 111, 79, 108, 123, 93,
		125, 110, 124, 110, 95, 94, 125, 111, 111, 79, 125, 126, 111, 111, 79, 108, 123, 93,
		154, 196, 167, 167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 122, 169, 208, 166, 167, 154, 152, 167, 182,
		107, 167, 91, 107, 107, 167,
		168,
		153,
		160,
		139, 139,
		154,
	},
	{
		107, 139, 126,
		197, 185, 201,
		110,
		122,
		154, 139, 154, 154,
		149,
		154,
		152, 139,
		154, 154, 154,
		95, 79, 63, 31, 31,
		153, 153,
		140, 198,
		153, 111, 149, 107, 167, 154, 154,
		124, 138, 94,
		79,
		121, 140, 61, 154,
		155, 154, 139, 153, 139, 123, 123, 63, 153, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 166, 183, 140, 136, 153, 154, 170, 153, 123, 123, 107, 121, 107, 121, 167, 151, 183, 140, 151, 183, 140,
		125, 110, 94, 110, 95, 79, 125, 111, 110, 78, 110, 111, 111, 95, 94, 108, 123, 108,
		125, 110, 94, 110, 95, 79, 125, 111, 110, 78, 110, 111, 111, 95, 94, 108, 123, 108,
		154, 196, 196, 167, 154, 152, 167, 182, 182, 134, 149, 136, 153, 121, 136, 137, 169, 194, 166, 167, 154, 167, 137, 182,
		107, 167, 91, 122, 107, 167,
		168,
		153,
		185,
		139, 139,
		154,
	},
	{
		139, 141, 157,
		154, 154, 154,
		154,
		154,
		184, 154, 154, 154,
		154,
		184,
		63, 139,
		154, 154, 154,
		154, 154, 154, 154, 154,
		154, 154,
		154, 154,
		111, 141, 94, 138, 182, 154, 154,
		153, 138, 138,
		154,
		91, 171, 134, 141,
		111, 111, 125, 110, 110, 94, 124, 108, 124, 107, 125, 141, 179, 153, 125, 107, 125, 141, 179, 153, 125, 107, 125, 141, 179, 153, 125, 140, 139, 182, 182, 152, 136, 152, 136, 153, 136, 139, 111, 136, 139, 111,
		110, 110, 124, 125, 140, 153, 125, 127, 140, 109, 111, 143, 127, 111, 79, 108, 123, 63,
		110, 110, 124, 125, 140, 153, 125, 127, 140, 109, 111, 143, 127, 111, 79, 108, 123, 63,
		140, 92, 137, 138, 140, 152, 138, 139, 153, 74, 149, 92, 139, 107, 122, 152, 140, 179, 166, 182, 140, 227, 122, 197,
		138, 153, 136, 167, 152, 152,
		154,
		153,
		200,
		139, 139,
		154,
	},
}

// coderState is the part of the entropy coder that the analysis saves and restores.
type coderState struct {
	contexts [contextCount]uint8
	fraction uint64 // The cost of the symbols, in 1/32768 bits. The coder uses it only when there is no output.
	low      uint32
	span     uint32
	held     uint32 // The last byte, which a carry can change.
	waiting  int    // The number of bytes that a carry can change.
	left     int    // The number of bits in low, less the number that is necessary to write a byte.
}

// entropyCoder writes the symbols of the slices with binary arithmetic codes. Without an output, it only counts the bits.
type entropyCoder struct {
	coderState
	out   *bitstream
	costs coefficientCosts // The costs for the quantizer.
}

// load copies the state from a different coder.
//
// Parameters:
//   - from: The coder.
func (e *entropyCoder) load(from *entropyCoder) { e.coderState = from.coderState }

// loadContexts copies only the contexts from a different coder.
//
// Parameters:
//   - from: The coder.
func (e *entropyCoder) loadContexts(from *entropyCoder) { e.contexts = from.contexts }

// loadLumaMode copies only the cost and the context for the mode of the brightness.
//
// Parameters:
//   - from: The coder.
func (e *entropyCoder) loadLumaMode(from *entropyCoder) {
	e.fraction, e.contexts[contextLumaMode] = from.fraction, from.contexts[contextLumaMode]
}

// counted returns the number of bits since the last reset.
func (e *entropyCoder) counted() int { return int(e.fraction >> costScaleBits) }

// resetBits removes the bits. The contexts stay the same.
func (e *entropyCoder) resetBits() {
	e.low, e.left, e.waiting, e.held = 0, -12, 0, 0xff
	e.fraction &= equalBitCost - 1
	if e.out != nil {
		e.out.reset()
	}
}

// resetContexts sets the start values of all contexts for a slice.
//
// Parameters:
//   - s: The slice.
func (e *entropyCoder) resetContexts(s *slice) {
	qp := clip3(qpMin, qpMaxSpec, s.qp)
	for i, v := range contextStarts[s.kind] {
		slope, offset := int(v>>4)*5-45, int(v&15)<<3-16
		state := min(max(1, (slope*qp)>>4+offset), 126)
		if state >= 64 {
			e.contexts[i] = uint8((state-64)<<1 | 1)
		} else {
			e.contexts[i] = uint8((63 - state) << 1)
		}
	}
	e.start()
}

// start prepares the arithmetic coder for new data.
func (e *entropyCoder) start() {
	e.low, e.span, e.left, e.waiting, e.held = 0, 510, -12, 0, 0xff
}

// finish writes the bits that are still in the arithmetic coder.
func (e *entropyCoder) finish() {
	if e.low>>(21+e.left) != 0 {
		e.out.bytes = append(e.out.bytes, byte(e.held+1))
		for ; e.waiting > 1; e.waiting-- {
			e.out.bytes = append(e.out.bytes, 0)
		}
		e.low -= 1 << (21 + e.left)
	} else {
		if e.waiting > 0 {
			e.out.bytes = append(e.out.bytes, byte(e.held))
		}
		for ; e.waiting > 1; e.waiting-- {
			e.out.bytes = append(e.out.bytes, 0xff)
		}
	}
	e.out.write(e.low>>8, 13+e.left)
}

// finishSlice writes the end of a slice or of a row.
func (e *entropyCoder) finishSlice() {
	e.terminate(1)
	e.finish()
	e.out.align()
}

// bitCost returns the cost of a symbol in 1/32768 bits.
//
// Parameters:
//   - v: The symbol, 0 or 1.
//   - context: The number of the context.
func (e *entropyCoder) bitCost(v uint32, context int) int {
	return int(entropyBits[(uint32(e.contexts[context])^v)&127])
}

// bitsOf returns the number of full bits that the count increases for a symbol.
//
// Parameters:
//   - v, context: Refer to bitCost.
func (e *entropyCoder) bitsOf(v uint32, context int) int {
	return int((e.fraction&(equalBitCost-1) + uint64(e.bitCost(v, context))) >> costScaleBits)
}

// code writes a symbol.
//
// Parameters:
//   - v: The symbol, 0 or 1.
//   - context: The number of the context.
func (e *entropyCoder) code(v uint32, context int) {
	state := &e.contexts[context]
	if e.out == nil {
		e.fraction += uint64(entropyBits[(uint32(*state)^v)&127])
		*state = nextStates[*state&127][v&1]
		return
	}
	e.writeCode(v, state)
}

// codeFlag writes a symbol for a condition.
//
// Parameters:
//   - v: The condition.
//   - context: The number of the context.
func (e *entropyCoder) codeFlag(v bool, context int) { e.code(uint32(toInt(v)), context) }

// writeCode writes a symbol to the output.
//
// Parameters:
//   - v: The symbol, 0 or 1.
//   - context: The state of the context.
func (e *entropyCoder) writeCode(v uint32, context *uint8) {
	state := uint32(*context)
	*context = nextStates[state&127][v&1]
	rare := uint32(lpsTable[state>>1&63][e.span>>6&3])
	span, low, n := e.span-rare, e.low, 0
	if (v^state)&1 != 0 {
		// This is the less probable symbol.
		n = 9 - bits.Len32(rare)
		if state>>1 >= 63 {
			n = 6
		}
		low, span = low+span, rare
	} else if span < 256 {
		n = 1
	}
	e.low, e.span = low<<n, span<<n
	e.left += n
	if e.left >= 0 {
		e.writeByte()
	}
}

// codeEqual writes a number of bits with equal probabilities.
//
// Parameters:
//   - v: The bits.
//   - n: The number of bits.
func (e *entropyCoder) codeEqual(v uint32, n int) {
	if e.out == nil {
		e.fraction += equalBitCost * uint64(n)
		return
	}
	for n > 8 {
		n -= 8
		pattern := v >> n
		e.low = e.low<<8 + e.span*pattern
		v -= pattern << n
		e.left += 8
		if e.left >= 0 {
			e.writeByte()
		}
	}
	e.low = e.low<<n + e.span*v
	e.left += n
	if e.left >= 0 {
		e.writeByte()
	}
}

// terminate writes the symbol that tells if the slice ends.
//
// Parameters:
//   - v: The symbol, 0 or 1.
func (e *entropyCoder) terminate(v uint32) {
	if e.out == nil {
		e.fraction += uint64(entropyBits[126^v])
		return
	}
	e.span -= 2
	switch {
	case v != 0:
		e.low = (e.low + e.span) << 7
		e.span = 2 << 7
		e.left += 7
	case e.span >= 256:
		return
	default:
		e.low <<= 1
		e.span <<= 1
		e.left++
	}
	if e.left >= 0 {
		e.writeByte()
	}
}

// writeByte moves a byte from the arithmetic coder to the output. It keeps the bytes that a carry can change.
func (e *entropyCoder) writeByte() {
	lead := e.low >> (13 + e.left)
	e.low &= ^uint32(0) >> (19 - e.left)
	e.left -= 8
	if lead == 0xff {
		e.waiting++
		return
	}
	if e.waiting > 0 {
		carry := lead >> 8
		e.out.bytes = append(e.out.bytes, byte(e.held+carry))
		for ; e.waiting > 1; e.waiting-- {
			e.out.bytes = append(e.out.bytes, byte(0xff+carry))
		}
	}
	e.waiting, e.held = 1, lead&0xff
}
