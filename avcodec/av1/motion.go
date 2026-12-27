// Values that an AV1 decoder calculates from the elements of a frame header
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

// Ported to Go from libavcodec/av1dec.c in FFmpeg 9.1.

package av1

// These are the types of [GlobalMotion].
const (
	MotionIdentity = iota
	MotionTranslation
	MotionRotationZoom
	MotionAffine
)

// These are the numbers of bits after the point in the parameters of the motion.
const (
	warpedModelPrecBits = 16
	gmAlphaPrecBits     = 15
	gmTransOnlyPrecBits = 3
	gmTransPrecBits     = 6
)

// GlobalMotion is the motion of the full picture relative to a reference.
type GlobalMotion struct {
	Type   int
	Params [6]int // The translation, and the matrix.
}

// noMotion is the motion of a picture that does not move.
var noMotion = GlobalMotion{Params: [6]int{2: 1 << warpedModelPrecBits, 5: 1 << warpedModelPrecBits}}

// inverseRecenter converts a code to a number that is near a reference. The codes 1, 2, 3 and 4 are for the numbers -1, 1, -2 and
// 2, relative to the reference.
//
// Parameters:
//   - reference: the reference.
//   - code: the code.
func inverseRecenter(reference, code int) int {
	switch {
	case code > 2*reference:
		return code
	case code&1 != 0:
		return reference - (code+1)>>1
	}
	return reference + code>>1
}

// nearReference converts a code to a number from -largest to largest.
//
// Parameters:
//   - reference: the number that has the code 0.
//   - code: the code.
//   - largest: the largest number.
func nearReference(reference, code, largest int) int {
	count := 2*largest + 1
	if reference += largest; 2*reference <= count {
		return inverseRecenter(reference, code) - largest
	}
	return count - 1 - inverseRecenter(count-1-reference, code) - largest
}

// globalMotion calculates the motion for all references.
//
// Parameters:
//   - before: the motion in the frame that gives the start values, or nil.
func (h *RawFrameHeader) globalMotion(before *[totalRefsPerFrame]GlobalMotion) (motion [totalRefsPerFrame]GlobalMotion) {
	for i := range motion {
		motion[i] = noMotion
	}
	if h.isIntra() {
		return motion
	}
	if before == nil {
		start := motion
		before = &start
	}
	for ref := refFrameLast; ref <= refFrameAltref; ref++ {
		m := &motion[ref]
		read := func(index, bits, precision int) {
			steps, one := warpedModelPrecBits-precision, 0
			if index%3 == 2 {
				one = 1 << warpedModelPrecBits
			}
			start := before[ref].Params[index]>>steps - one>>steps
			m.Params[index] = nearReference(start, h.GmParams[ref][index], 1<<bits)<<steps + one
		}
		translationBits, translationPrecision := gmAbsTransBits, gmTransPrecBits
		switch {
		case !h.IsGlobal[ref]:
			continue
		case h.IsRotZoom[ref]:
			m.Type = MotionRotationZoom
		case !h.IsTranslation[ref]:
			m.Type = MotionAffine
		default:
			m.Type = MotionTranslation
			translationBits, translationPrecision = gmAbsTransOnlyBits, gmTransOnlyPrecBits
			if !h.AllowHighPrecisionMV {
				translationBits--
				translationPrecision--
			}
		}
		if m.Type >= MotionRotationZoom {
			read(2, gmAbsAlphaBits, gmAlphaPrecBits)
			read(3, gmAbsAlphaBits, gmAlphaPrecBits)
			if m.Type == MotionAffine {
				read(4, gmAbsAlphaBits, gmAlphaPrecBits)
				read(5, gmAbsAlphaBits, gmAlphaPrecBits)
			} else {
				m.Params[4], m.Params[5] = -m.Params[3], m.Params[2]
			}
		}
		read(0, translationBits, translationPrecision)
		read(1, translationBits, translationPrecision)
	}
	return motion
}

// isIntra tells if the frame does not use other frames.
func (h *RawFrameHeader) isIntra() bool {
	return h.FrameType == frameKey || h.FrameType == frameIntraOnly
}

// skipReferences finds the two references of the blocks without other elements: the nearest frames before and after the current
// frame, or the two nearest frames before it. The result is zero if the frame has no such references. The first reference has the
// number 1.
//
// Parameters:
//   - s: the sequence header.
//   - hints: the order hints of the references. The first element is not used.
func (h *RawFrameHeader) skipReferences(s *RawSequenceHeader, hints *[totalRefsPerFrame]int) [2]int {
	if h.isIntra() || !h.ReferenceSelect || !s.EnableOrderHint {
		return [2]int{}
	}
	before, second, after := 0, 0, 0
	for i := refFrameLast; i <= refFrameAltref; i++ {
		switch distance := s.distance(hints[i], h.OrderHint); {
		case distance < 0 && (before == 0 || s.distance(hints[i], hints[before]) > 0):
			before = i
		case distance > 0 && (after == 0 || s.distance(hints[i], hints[after]) < 0):
			after = i
		}
	}
	if before != 0 && after == 0 {
		for i := refFrameLast; i <= refFrameAltref; i++ {
			if s.distance(hints[i], hints[before]) < 0 && (second == 0 || s.distance(hints[i], hints[second]) > 0) {
				second = i
			}
		}
		after = second
	}
	if before == 0 || after == 0 {
		return [2]int{}
	}
	return [2]int{min(before, after), max(before, after)}
}
