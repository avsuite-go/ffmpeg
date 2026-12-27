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

package h264_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/h264"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/enginetest"
)

// recorder is an [h264.Engine] that examines the work.
type recorder struct {
	*enginetest.Recorder
	fields map[any]int // The number of fields in each surface.
	limit  int         // The largest number of references.
}

// Configure implements [h264.Engine].
func (r *recorder) Configure(s *h264.SPS, _ avutil.PixelFormat) (*avutil.SurfacePool, error) {
	r.limit = s.ReferenceFrames
	return r.Prepare(16*s.WidthInBlocks, 16*s.HeightInBlocks)
}

// Decode implements [h264.Engine].
func (r *recorder) Decode(p *h264.EnginePicture) error {
	current := p.Frame.Surface().Handle
	if count := r.fields[current]; p.SecondField && (!p.Field || count != 1) {
		r.T.Errorf("the second field %d comes after %d fields", p.Number, count)
	}
	if !p.SecondField {
		r.fields[current] = 0
	}
	if r.fields[current]++; !p.Field {
		r.fields[current]++
	}
	if len(p.Slices) == 0 || p.Top == p.Bottom && p.Field {
		r.T.Errorf("the picture %d has %d slices, top %v, bottom %v", p.Number, len(p.Slices), p.Top, p.Bottom)
	}
	if !p.Intra && len(p.References) == 0 {
		r.T.Errorf("the picture %d has no references", p.Number)
	}
	if r.Largest = max(r.Largest, len(p.References)); len(p.References) > max(r.limit, 1) {
		r.T.Errorf("%d references", len(p.References))
	}
	for _, reference := range p.References {
		if r.fields[reference.Frame.Surface().Handle] == 0 || !reference.Top && !reference.Bottom {
			r.T.Errorf("the reference %d of the picture %d does not exist", reference.Number, p.Number)
		}
	}
	return nil
}

// openRecorder is the [enginetest.Open] for a [recorder].
//
// Parameters:
//   - r: the common part.
func openRecorder(r *enginetest.Recorder) (avcodec.Decoder, error) {
	stream := &avcodec.Parameters{ID: avcodec.H264, Type: avcodec.Video}
	return h264.NewEngineDecoder(stream, avutil.NewOptions(nil), &recorder{Recorder: r, fields: map[any]int{}})
}

// TestEngine compares the decoder with an engine with the usual decoder.
func TestEngine(t *testing.T) {
	for _, name := range []string{"baseline", "cabac", "cavlc", "fields", "fieldscavlc"} {
		t.Run(name, func(t *testing.T) {
			enginetest.Check(t, avcodec.H264, openRecorder, codectest.Packets(t, avcodec.H264, load(t, name+".h264")))
		})
	}
}

// TestEngineError makes sure that the decoder returns the error of the engine.
func TestEngineError(t *testing.T) {
	enginetest.CheckError(t, openRecorder, codectest.Packets(t, avcodec.H264, load(t, "cabac.h264"))[0])
}
