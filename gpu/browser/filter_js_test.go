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
package browser

import (
	"errors"
	"io"
	"math"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avfilter"
	_ "github.com/avsuite-go/ffmpeg/avfilter/flow"
	_ "github.com/avsuite-go/ffmpeg/avfilter/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// filterFrames sends frames through a graph of filters.
//
// Parameters:
//   - tb: the test.
//   - text: the filters. They have one input and one output.
//   - frames: the frames.
//   - emit: gets the results.
func filterFrames(tb testing.TB, text string, frames []*avutil.Frame, emit func(*avutil.Frame) error) {
	tb.Helper()
	graph := &avfilter.Graph{Device: openDevice(tb)}
	defer graph.Close()
	inputs, outputs, err := graph.Parse(text)
	if err != nil {
		if errors.Is(err, avutil.ErrUnsupported) {
			tb.Skip(err) // The browser has no WebGPU.
		}
		tb.Fatal(err)
	}
	first := frames[0]
	source, err := graph.AddSource("in", avfilter.Properties{
		Type: avutil.MediaVideo, TimeBase: testBase, PixelFormat: first.PixelFormat, Width: first.Width, Height: first.Height,
		SampleAspect: first.SampleAspect, Color: first.Color, Pool: first.Pool(),
	})
	if err != nil {
		tb.Fatal(err)
	}
	sink, err := graph.AddSink("out", avutil.MediaVideo, avfilter.Formats{})
	if err != nil {
		tb.Fatal(err)
	}
	err = errors.Join(avfilter.Connect(source.Context(), 0, inputs[0].Filter, inputs[0].Index),
		avfilter.Connect(outputs[0].Filter, outputs[0].Index, sink.Context(), 0))
	if err == nil {
		err = graph.Configure()
	}
	if err != nil {
		tb.Fatal(err)
	}
	for i := 0; ; {
		frame, err := sink.Read()
		switch {
		case err == io.EOF:
			return
		case err == avfilter.ErrAgain && i < len(frames):
			err = source.Write(frames[i].Share())
			i++
		case err == avfilter.ErrAgain:
			source.Finish(int64(len(frames)))
			err = nil
		case err == nil:
			err = emit(frame)
			frame.Release()
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
}

// precision returns the peak signal-to-noise ratio of two images in decibels, for each depth.
//
// Parameters:
//   - got, want: the images.
func precision(got, want image) float64 {
	depth := got.format.Descriptor().Component[0].Depth
	if depth == 8 {
		return quality(got.pixels, want.pixels)
	}
	sum, limit := 0.0, float64(int(1)<<depth-1)
	count := len(got.pixels) / 2
	for i := range count {
		at := func(p []byte) float64 { return float64(int(p[2*i]) | int(p[2*i+1])<<8) }
		d := at(got.pixels) - at(want.pixels)
		sum += d * d
	}
	return 10 * math.Log10(limit*limit*float64(count)/max(sum, 1e-9))
}

// TestScale compares the filter with the scaler in Go.
func TestScale(t *testing.T) {
	const flags = "flags=bicubic+accurate_rnd+full_chroma_int+full_chroma_inp"
	for _, test := range []struct {
		name          string
		input, output string // The pixel formats.
		options       string
		size          string // The options for the size.
	}{
		{name: "smaller", size: "w=160:h=90:"},
		{name: "larger", size: "w=641:h=-2:"},
		{name: "lanczos", size: "w=200:h=200:", options: ":sws_flags=lanczos"},
		{name: "ten bits", input: "yuv420p10le", size: "w=160:h=90:"},
		{name: "fewer bits", input: "yuv420p10le", output: "yuv420p"},
		{name: "more bits", output: "yuv420p10le", size: "w=160:h=90:"},
		{name: "chroma", input: "yuv444p", output: "nv12"},
		{name: "full chroma", input: "nv12", output: "yuv444p"},
		{name: "range", options: ":out_range=full", size: "w=160:h=90:"},
		{name: "to rgb", output: "rgba"},
		{name: "to bgr", output: "bgr0", size: "w=160:h=90:"},
		{name: "to rgb with bt709", output: "bgra", options: ":in_color_matrix=bt709"},
		{name: "from rgb", input: "bgra", output: "yuv420p", size: "w=160:h=90:"},
		{name: "from rgb with bt709", input: "rgba", output: "yuv444p10le", options: ":out_color_matrix=bt709"},
		{name: "alpha", input: "yuva420p", size: "w=160:h=90:"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input, output := "yuv420p", test.output
			if test.input != "" {
				input = test.input
			}
			if output == "" {
				output = input
			}
			var frames []*avutil.Frame
			for i := range 6 {
				f := testFrame(t, 320, 180, i)
				defer f.Release()
				frames = append(frames, f)
			}
			var sources []*avutil.Frame
			filterFrames(t, "format="+input, frames, func(f *avutil.Frame) error {
				sources = append(sources, f.Share())
				return nil
			})
			defer func() {
				for _, f := range sources {
					f.Release()
				}
			}()
			gpuOptions := test.options
			if gpuOptions == ":in_color_matrix=bt709" { // The filter for WebGPU gets this from the frame.
				gpuOptions = ""
				for _, f := range sources {
					f.Color.Space = avutil.SpaceBT709
				}
			}
			var got, want []image
			filterFrames(t, "hwupload,scale_webgpu="+test.size+flags+":format="+output+gpuOptions+",hwdownload,format="+output, sources, collect(t, &got))
			filterFrames(t, "scale="+test.size+flags+":sws_dither=none"+test.options+",format="+output, sources, collect(t, &want))
			if len(got) != len(want) {
				t.Fatalf("%d frames instead of %d", len(got), len(want))
			}
			worst := math.Inf(1)
			for i := range got {
				if got[i].format != want[i].format || got[i].pts != want[i].pts || len(got[i].pixels) != len(want[i].pixels) {
					t.Fatalf("frame %d has the format %s, the time %d and %d bytes instead of %s, %d and %d", i,
						got[i].format, got[i].pts, len(got[i].pixels), want[i].format, want[i].pts, len(want[i].pixels))
				}
				worst = min(worst, precision(got[i], want[i]))
			}
			t.Logf("%.1f dB", worst)
			if worst < 48 {
				t.Error("the pictures are too different")
			}
		})
	}
}

// TestBlur compares the filter with a simple calculation.
func TestBlur(t *testing.T) {
	const width, height = 70, 50
	frame := testFrame(t, width, height, 0)
	defer frame.Release()
	var got []image
	filterFrames(t, "hwupload,gblur_webgpu=sigma=2:sigmaV=1:size=9:planes=1,hwdownload,format=yuv420p", []*avutil.Frame{frame}, collect(t, &got))
	if len(got) != 1 {
		t.Fatalf("%d frames instead of 1", len(got))
	}
	original := codectest.AppendImage(nil, frame)
	want := slices.Clone(original)
	at := func(x, y int) float64 {
		return float64(original[min(max(y, 0), height-1)*width+min(max(x, 0), width-1)])
	}
	for y := range height {
		for x := range width {
			sum, weights := 0.0, 0.0
			for dy := -4; dy <= 4; dy++ {
				for dx := -4; dx <= 4; dx++ {
					w := math.Exp(-float64(dx*dx)/8 - float64(dy*dy)/2)
					sum, weights = sum+w*at(x+dx, y+dy), weights+w
				}
			}
			want[y*width+x] = byte(sum/weights + 0.5)
		}
	}
	for i := range want {
		if d := int(got[0].pixels[i]) - int(want[i]); d < -1 || d > 1 || i >= width*height && d != 0 {
			t.Fatalf("the byte %d is %d instead of %d", i, got[0].pixels[i], want[i])
		}
	}
}

// TestFilterErrors examines options that a filter must not accept.
func TestFilterErrors(t *testing.T) {
	device := openDevice(t)
	for _, text := range []string{"scale_webgpu=rw:rh", "scale_webgpu=format=none", "scale_webgpu=flags=best", "gblur_webgpu=size=200"} {
		graph := &avfilter.Graph{Device: device}
		if _, _, err := graph.Parse(text); err == nil {
			t.Errorf("the graph accepts %s", text)
		}
		graph.Close()
	}
}
