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

package hevc_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/hevc"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/enginetest"
)

// recorder is an [hevc.Engine] that examines the work.
type recorder struct {
	*enginetest.Recorder
	orders map[any]int32 // The position of the picture in each surface.
}

// Configure implements [hevc.Engine].
func (r *recorder) Configure(s *hevc.RawSPS, _ avutil.PixelFormat) (*avutil.SurfacePool, error) {
	return r.Prepare(s.PicWidthInLumaSamples, s.PicHeightInLumaSamples)
}

// Decode implements [hevc.Engine].
func (r *recorder) Decode(p *hevc.EnginePicture) error {
	r.orders[p.Frame.Surface().Handle] = p.Order
	if len(p.Slices) == 0 || p.VPS == nil || p.First == nil {
		r.T.Errorf("the picture %d has %d slices", p.Order, len(p.Slices))
	}
	count := 0
	for _, set := range [][]hevc.EngineFrame{p.Before, p.After, p.FarReferences, p.Other} {
		for _, reference := range set {
			if order, ok := r.orders[reference.Frame.Surface().Handle]; !ok || order != reference.Order {
				r.T.Errorf("the reference %d of the picture %d does not exist", reference.Order, p.Order)
			}
		}
		count += len(set)
	}
	if p.Instant && count > 0 {
		r.T.Errorf("the picture %d has %d references", p.Order, count)
	}
	r.Largest = max(r.Largest, count)
	return nil
}

// openRecorder is the [enginetest.Open] for a [recorder].
//
// Parameters:
//   - r: the common part.
func openRecorder(r *enginetest.Recorder) (avcodec.Decoder, error) {
	stream := &avcodec.Parameters{ID: avcodec.HEVC, Type: avcodec.Video}
	return hevc.NewEngineDecoder(stream, avutil.NewOptions(nil), &recorder{Recorder: r, orders: map[any]int32{}})
}

// TestEngine compares the decoder with an engine with the usual decoder.
func TestEngine(t *testing.T) {
	for _, name := range []string{"main", "main10"} {
		t.Run(name, func(t *testing.T) {
			enginetest.Check(t, avcodec.HEVC, openRecorder, codectest.Packets(t, avcodec.HEVC, load(t, name+".hevc")))
		})
	}
}

// TestEngineError makes sure that the decoder returns the error of the engine.
func TestEngineError(t *testing.T) {
	enginetest.CheckError(t, openRecorder, codectest.Packets(t, avcodec.HEVC, load(t, "main.hevc"))[0])
}
