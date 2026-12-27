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

package av1_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/av1"
	_ "github.com/avsuite-go/ffmpeg/avcodec/dav1d"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
	"github.com/avsuite-go/ffmpeg/internal/enginetest"
)

// recorder is an [av1.Engine] that examines the work.
type recorder struct {
	*enginetest.Recorder
	hints map[any]int // The order hint of the picture in each surface.
}

// Configure implements [av1.Engine].
func (r *recorder) Configure(f av1.EngineFormat, _ avutil.PixelFormat) (*avutil.SurfacePool, error) {
	return r.Prepare(f.Width, f.Height)
}

// Decode implements [av1.Engine].
func (r *recorder) Decode(p *av1.EnginePicture) error {
	h := p.Header
	if tiles := h.TileCols * h.TileRows; len(p.Tiles) != tiles {
		r.T.Errorf("the picture has %d tiles instead of %d", len(p.Tiles), tiles)
	}
	if h.PrimaryRefFrame < len(h.RefFrameIdx) { // The picture is not an intra picture.
		for i, index := range h.RefFrameIdx {
			f := p.References[index]
			if hint, ok := r.hints[f.Frame.Surface().Handle]; !ok || hint != p.OrderHints[i+1] {
				r.T.Errorf("the reference %d of the picture %d does not exist", p.OrderHints[i+1], h.OrderHint)
			}
		}
	}
	count := 0
	for _, f := range p.References {
		if f != nil {
			count++
		}
	}
	r.Largest = max(r.Largest, count)
	r.hints[p.Frame.Surface().Handle] = h.OrderHint
	return nil
}

// openRecorder is the [enginetest.Open] for a [recorder].
//
// Parameters:
//   - r: the common part.
func openRecorder(r *enginetest.Recorder) (avcodec.Decoder, error) {
	stream := &avcodec.Parameters{ID: avcodec.AV1, Type: avcodec.Video}
	return av1.NewEngineDecoder(stream, avutil.NewOptions(nil), &recorder{Recorder: r, hints: map[any]int{}})
}

// packets reads a stream of the usual decoder.
//
// Parameters:
//   - t: the test.
//   - name: the name of the file.
func packets(t *testing.T, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../dav1d/testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return codectest.Packets(t, avcodec.AV1, data)
}

// TestEngine compares the decoder with an engine with the usual decoder.
func TestEngine(t *testing.T) {
	for _, name := range []string{"hdr.ivf", "layers.ivf", "high422.ivf"} {
		t.Run(name, func(t *testing.T) { enginetest.Check(t, avcodec.AV1, openRecorder, packets(t, name)) })
	}
}

// TestEngineError makes sure that the decoder returns the error of the engine.
func TestEngineError(t *testing.T) { enginetest.CheckError(t, openRecorder, packets(t, "hdr.ivf")[0]) }
