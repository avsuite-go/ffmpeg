// The connection of the H.264 decoder to a device that makes the pictures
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

package h264

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/engine"
)

// Engine makes the pixels of the pictures, for example on a graphics card.
type Engine = engine.Engine[*SPS, *EnginePicture]

// EngineFrame is a picture that an [Engine] makes or uses as a reference.
type EngineFrame struct {
	Frame       *avutil.Frame
	Top, Bottom bool     // The fields that the current operation makes, or that are references.
	Field       bool     // The fields come from separate pictures.
	Number      int      // The number of the frame, or the index of a long reference.
	Orders      [2]int32 // The positions of the two fields in the output order.
	Long        bool     // The picture is a reference for a long time.
	Missing     bool     // The picture replaces a picture that is not in the stream.
}

// EnginePicture is the work for an [Engine]: one picture or one field.
type EnginePicture struct {
	EngineFrame
	PPS         *PPS
	Key         bool // The picture starts a new sequence (IDR).
	KeyNumber   int
	Intra       bool // The picture does not use the references.
	IsReference bool
	SecondField bool // The first field is in the frame already.
	References  []EngineFrame
	Slices      [][]byte // The NAL units, without start codes.
}

// NewEngineDecoder makes a decoder that uses an engine for the pixels. The decoder closes the engine.
//
// Parameters:
//   - stream: the format of the stream.
//   - options: the options of the usual decoder.
//   - e: the engine.
func NewEngineDecoder(stream *avcodec.Parameters, options *avutil.Options, e Engine) (avcodec.Decoder, error) {
	created, err := newDecoder(stream, options)
	if err != nil {
		return nil, err
	}
	d := created.(*decoder)
	d.settings.threads = 1 // The engine does not need other goroutines.
	d.settings.skipPixels = true
	d.engine = &engineState{Engine: e, Name: "H.264"}
	return d, nil
}

// engineState controls the engine of a decoder.
type engineState = engine.State[*SPS, *EnginePicture]

// engineFrame describes a picture for the engine.
//
// Parameters:
//   - fields: the fields.
func (p *picture) engineFrame(fields structure) EngineFrame {
	return EngineFrame{
		Frame: p.surface, Top: fields&topField != 0, Bottom: fields&bottomField != 0, Field: p.fieldPicture, Number: p.frameNumber,
		Orders: p.fieldOrders, Long: p.long, Missing: p.gap,
	}
}

// configureEngine prepares the engine for the active sequence parameter set. It does nothing without an engine.
func (d *decoder) configureEngine() error {
	if d.engine == nil {
		return nil
	}
	return d.engine.Prepare(d.sps, &d.parameters, d.format.pixels)
}

// allocate gets the memory for the samples of a picture.
//
// Parameters:
//   - p: the picture.
func (d *decoder) allocate(p *picture) {
	if d.engine == nil {
		p.allocate(d.nextID)
	} else {
		p.id = d.nextID
		p.surface = d.engine.NewFrame()
	}
	d.nextID++
}

// addEngineSlice keeps a slice for the engine. The first slice also gives the properties of the picture.
//
// Parameters:
//   - unit: the NAL unit.
func (d *decoder) addEngineSlice(unit []byte) error {
	if unit[0]&0x1F == unitPartitionA {
		return d.engine.Fail(fmt.Errorf("slices with partitions: %w", avutil.ErrUnsupported))
	}
	w, h := &d.work, &d.setup.header
	if len(w.Slices) == 0 {
		*w = EnginePicture{
			EngineFrame: d.current.engineFrame(d.structure), PPS: d.pps, Key: h.key, KeyNumber: h.keyNumber, Intra: true,
			IsReference: h.isReference, SecondField: d.structure != fullFrame && !d.firstField, References: w.References[:0], Slices: w.Slices,
		}
		w.Number = h.frameNumber
		for _, p := range d.references.short {
			w.References = append(w.References, p.engineFrame(p.used))
		}
		for i, p := range d.references.long {
			if p != nil {
				reference := p.engineFrame(p.used)
				reference.Number, reference.Long = i, true
				w.References = append(w.References, reference)
			}
		}
	}
	w.Intra = w.Intra && h.kind == intraSlice
	w.Slices = append(w.Slices, unit)
	return nil
}

// runEngine makes the current picture or field.
func (d *decoder) runEngine() {
	w := &d.work
	if len(w.Slices) > 0 {
		d.engine.Run(w)
	}
	w.Slices = w.Slices[:0]
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.engine == nil {
		return
	}
	for _, o := range d.outputs {
		o.frame.Release()
	}
	for _, p := range d.pictures {
		p.release()
	}
	d.engine.Close()
}
