// The connection of the HEVC decoder to a device that makes the pictures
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

package hevc

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/engine"
	"github.com/avsuite-go/ffmpeg/internal/progress"
)

// Engine makes the pixels of the pictures, for example on a graphics card.
type Engine = engine.Engine[*RawSPS, *EnginePicture]

// engineState controls the engine of a decoder.
type engineState = engine.State[*RawSPS, *EnginePicture]

// EngineFrame is a picture that an [Engine] makes or uses as a reference.
type EngineFrame struct {
	Frame  *avutil.Frame
	Order  int32 // The position in the output order.
	Far    bool  // The picture is a long-term reference.
	Absent bool  // The picture is not in the stream.
}

// EnginePicture is the work for an [Engine].
type EnginePicture struct {
	EngineFrame
	VPS *RawVPS
	SPS *RawSPS
	PPS *RawPPS

	First       *RawSlice // The header of the first slice.
	Key         bool      // Decoding can start at the picture.
	Instant     bool      // The pictures after it do not use the pictures before it (IDR).
	IsReference bool

	// These are the references of the current picture before and after it in the output order, the long-term references, and the
	// references for subsequent pictures only.
	Before, After, FarReferences, Other []EngineFrame

	Slices [][]byte // The NAL units, without start codes.
}

// NewEngineDecoder makes a decoder that uses an engine for the pixels. The decoder closes the engine.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - e: the engine.
func NewEngineDecoder(stream *avcodec.Parameters, options *avutil.Options, e Engine) (avcodec.Decoder, error) {
	d := createDecoder(stream, options)
	d.settings.threads = 1 // The engine does not need other goroutines.
	d.engine = &engineState{Engine: e, Name: "HEVC"}
	return d, nil
}

// engineFrame describes a picture for the engine.
func (p *picture) engineFrame() EngineFrame {
	return EngineFrame{Frame: p.surface, Order: p.order, Far: p.keep&keepFar != 0, Absent: p.keep&keepAbsent != 0}
}

// runEngine makes the current picture.
func (d *decoder) runEngine() {
	d.current.rows.Report(progress.All)
	if len(d.units) == 0 {
		return
	}
	sets := &d.syntax.sets
	var lists [setCount][]EngineFrame
	for i, set := range d.buffer.sets {
		for _, r := range set {
			lists[i] = append(lists[i], r.picture.engineFrame())
		}
	}
	d.engine.Run(&EnginePicture{
		EngineFrame: d.current.engineFrame(), VPS: sets.vps[d.layout.sps.VideoParameterSetID], SPS: d.layout.sps, PPS: d.layout.pps,
		First: d.first, Key: isRandomAccess(d.kind), Instant: isInstant(d.kind), IsReference: !isUnreferenced(d.kind),
		Before: lists[setBefore], After: lists[setAfter], FarReferences: lists[setFar], Other: lists[setOther], Slices: d.units,
	})
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.engine == nil {
		return
	}
	for _, p := range d.buffer.pictures {
		p.release()
	}
	d.engine.Close()
}

// CodedScaling contains the factors for the coefficients in the order of the stream. The names give the size of the blocks.
type CodedScaling struct {
	Factors4  [6][16]uint8
	Factors8  [6][64]uint8
	Factors16 [6][64]uint8
	Factors32 [2][64]uint8
	First16   [6]uint8 // The factors of the first coefficients.
	First32   [2]uint8
}

// Scaling returns the factors for the coefficients. The result is nil if all factors are the same.
//
// Parameters:
//   - sps: the sequence parameter set.
func (h *RawPPS) Scaling(sps *RawSPS) *CodedScaling {
	lists := findScalingLists(sps, h)
	if lists == nil {
		return nil
	}
	c := &CodedScaling{First16: lists.first[2], First32: [2]uint8{lists.first[3][0], lists.first[3][3]}}
	for i := range lists.factors[0] {
		codeFactors(c.Factors4[i][:], &lists.factors[0][i], 4)
		codeFactors(c.Factors8[i][:], &lists.factors[1][i], 8)
		codeFactors(c.Factors16[i][:], &lists.factors[2][i], 8)
	}
	for i := range c.Factors32 {
		codeFactors(c.Factors32[i][:], &lists.factors[3][3*i], 8)
	}
	return c
}

// codeFactors copies factors to the order of the diagonal scan.
//
// Parameters:
//   - coded: receives the factors.
//   - factors: the factors in rows.
//   - side: the size of a row.
func codeFactors(coded []uint8, factors *[64]uint8, side int) {
	for i, p := range diagonalScan(side).places[:len(coded)] {
		coded[i] = factors[int(p.y)*side+int(p.x)]
	}
}
