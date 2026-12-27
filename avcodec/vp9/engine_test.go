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

package vp9_test

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/vp9"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/enginetest"
)

// recorder is a [vp9.Engine] that examines the work.
type recorder struct {
	*enginetest.Recorder
	known map[any]bool // The surfaces with a picture.
}

// Configure implements [vp9.Engine].
func (r *recorder) Configure(f vp9.EngineFormat, _ avutil.PixelFormat) (*avutil.SurfacePool, error) {
	return r.Prepare(f.Width, f.Height)
}

// Decode implements [vp9.Engine].
func (r *recorder) Decode(p *vp9.EnginePicture) error {
	if p.HeaderSize <= 0 || p.HeaderSize+p.Header.HeaderSizeInBytes >= len(p.Data) {
		r.T.Errorf("the header has %d bytes and the data have %d bytes", p.HeaderSize, len(p.Data))
	}
	if p.Header.IsInter && !p.Header.IntraOnly {
		for _, index := range p.Header.RefFrameIdx {
			if f := p.References[index]; f == nil || !r.known[f.Surface().Handle] {
				r.T.Errorf("the reference %d does not exist", index)
			}
		}
		r.Largest = len(p.Header.RefFrameIdx)
	}
	r.known[p.Frame.Surface().Handle] = true
	return nil
}

// openRecorder is the [enginetest.Open] for a [recorder].
//
// Parameters:
//   - r: the common part.
func openRecorder(r *enginetest.Recorder) (avcodec.Decoder, error) {
	stream := &avcodec.Parameters{ID: avcodec.VP9, Type: avcodec.Video}
	return vp9.NewEngineDecoder(stream, avutil.NewOptions(nil), &recorder{Recorder: r, known: map[any]bool{}})
}

// TestEngine compares the decoder with an engine with the usual decoder.
func TestEngine(t *testing.T) {
	enginetest.Check(t, avcodec.VP9, openRecorder, codectest.Packets(t, avcodec.VP9, load(t, "altref.ivf")))
}

// TestEngineError makes sure that the decoder returns the error of the engine.
func TestEngineError(t *testing.T) {
	enginetest.CheckError(t, openRecorder, codectest.Packets(t, avcodec.VP9, load(t, "altref.ivf"))[0])
}
