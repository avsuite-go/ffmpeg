// The connection of the VP9 decoder to a device that makes the pictures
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

package vp9

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/vpx"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/engine"
)

// Engine makes the pixels of the pictures, for example on a graphics card.
type Engine = engine.Engine[EngineFormat, *EnginePicture]

// engineState controls the engine of a decoder.
type engineState = engine.State[EngineFormat, *EnginePicture]

// EngineFormat contains the properties of a picture that can need a new pool.
type EngineFormat struct {
	Profile       int
	Contents      avutil.PixelFormat
	Width, Height int
}

// EngineSegment contains the values for the blocks of a segment. The index is the number of the feature in the stream.
type EngineSegment struct {
	Enabled [4]bool
	Values  [4]int
}

// EnginePicture is the work for an [Engine]. Some elements stay valid for subsequent pictures, and the header does not repeat
// them. Such elements are in this structure with their current values.
type EnginePicture struct {
	Format     EngineFormat
	Frame      *avutil.Frame
	Header     *vpx.RawVP9Frame
	References [8]*avutil.Frame // The pictures that stay available. An element is nil if there is no picture.

	ReferenceDeltas [4]int // The changes of the level of the loop filter.
	ModeDeltas      [2]int
	Absolute        bool // The values of the segments replace the values of the picture.
	Segments        [8]EngineSegment
	MapTree         [7]uint8 // The probabilities for the map of the segments.
	MapPredictions  [3]uint8
	UsesLastVectors bool

	Data       []byte // All data of the picture.
	HeaderSize int    // The size of the first header.
}

// NewEngineDecoder makes a decoder that uses an engine for the pixels. The decoder closes the engine.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - e: the engine.
func NewEngineDecoder(stream *avcodec.Parameters, options *avutil.Options, e Engine) (avcodec.Decoder, error) {
	d, err := createDecoder(stream, options)
	if err != nil {
		return nil, err
	}
	d.engine = &engineState{Engine: e, Name: "VP9"}
	return d, nil
}

// runEngine makes the current picture.
//
// Parameters:
//   - data: all data of the frame.
//   - raw: the elements in the stream.
//   - f: the format of the frame.
//   - packet: the packet with the frame.
func (d *decoder) runEngine(data []byte, raw *vpx.RawVP9Frame, f format, packet *avcodec.Packet) error {
	w, h := &d.work, &d.work.header
	target := EngineFormat{Profile: raw.Profile(), Contents: f.pixels, Width: f.width, Height: f.height}
	if err := d.engine.Prepare(target, &d.parameters, f.pixels); err != nil {
		return d.engine.TakeError()
	}
	w.picture = d.newPicture(f, packet)
	p := &EnginePicture{
		Format: target, Frame: w.picture.surface, Header: raw,
		ReferenceDeltas: h.referenceDeltas, ModeDeltas: h.modeDeltas, Absolute: h.absolute,
		MapTree: h.mapTree, MapPredictions: h.mapPredictions, UsesLastVectors: h.usesLastVectors,
		Data: data, HeaderSize: len(data) - len(raw.Data),
	}
	for i, reference := range d.references {
		if reference != nil {
			p.References[i] = reference.surface
		}
	}
	for i := range h.segments {
		s := &h.segments[i]
		p.Segments[i] = EngineSegment{
			Enabled: [4]bool{s.hasQuantizer, s.hasLevel, s.hasReference, s.skip},
			Values:  [4]int{s.quantizer, s.level, int(s.reference)},
		}
	}
	d.engine.Run(p)
	return d.engine.TakeError()
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.engine == nil {
		return
	}
	for _, p := range d.pictures {
		p.release()
	}
	d.engine.Close()
}
