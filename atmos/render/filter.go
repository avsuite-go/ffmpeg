// Copyright 2026 The ffmpeg-go contributors
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package render

import (
	"io"

	"github.com/avsuite-go/ffmpeg/atmos/oamd"
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	avfilter.Register(&avfilter.Descriptor{
		Name: "atmosrender", Description: "Convert Dolby Atmos objects to loudspeaker channels.", Options: []string{"layout", "limiter"},
		Inputs: avfilter.AudioPads, Outputs: avfilter.AudioPads, New: newFilter,
	})
}

// layouts has the usual layouts for Dolby Atmos whose names have a different meaning in FFmpeg, or no meaning.
var layouts = map[string]string{
	"2.0":   "stereo",
	"7.1.6": "FL+FR+FC+LFE+BL+BR+SL+SR+TFL+TFR+TBL+TBR+TSL+TSR",
	"9.1":   "FL+FR+FC+LFE+BL+BR+SL+SR+WL+WR",
	"9.1.2": "FL+FR+FC+LFE+BL+BR+SL+SR+WL+WR+TSL+TSR",
	"9.1.4": "FL+FR+FC+LFE+BL+BR+SL+SR+TFL+TFR+TBL+TBR+WL+WR",
	"9.1.6": "FL+FR+FC+LFE+BL+BR+SL+SR+TFL+TFR+TBL+TBR+WL+WR+TSL+TSR",
}

// filter is the filter atmosrender.
type filter struct {
	context    *avfilter.Context
	layout     avutil.ChannelLayout
	hasLimiter bool

	renderer *renderer
	block    [][blockSize]float32 // The start of the next block, for each source.
	filled   int                  // The number of samples in the block.
	late     int                  // The number of samples to remove from the output, because the limiter has a delay.
	start    int64                // The time of the first sample.
	in, out  int                  // The numbers of samples since the start.
	isEnded  bool
}

// newFilter makes the filter.
//
// Parameters:
//   - c: the context.
//   - o: the options. The option layout is the set of loudspeakers.
func newFilter(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	name := o.String("layout", "7.1.4")
	if list := layouts[name]; list != "" {
		name = list
	}
	f := &filter{context: c, hasLimiter: o.Bool("limiter", true)}
	var err error
	if f.layout, err = avutil.ParseLayout(name); err != nil {
		return nil, err
	}
	_, err = newRoom(f.layout.List()) // Thus an incorrect layout causes an error immediately.
	return f, err
}

// Negotiate implements [avfilter.Negotiator].
func (f *filter) Negotiate() error {
	f.context.Inputs[0].To.Layouts, f.context.Outputs[0].From.Layouts = avfilter.AnyLayout(), avfilter.NewList(f.layout)
	f.context.SetCommon(avfilter.Formats{SampleFormats: avfilter.NewList(avutil.SampleFloatPlanar)})
	return nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (f *filter) ConfigureOutput(out *avfilter.Link) error {
	out.TimeBase = avutil.Rational{Num: 1, Den: out.SampleRate}
	return f.reset(avutil.NoTimestamp)
}

// reset starts a new sound.
//
// Parameters:
//   - start: the time of its first sample.
func (f *filter) reset(start int64) (err error) {
	f.start, f.in, f.out, f.filled, f.late = start, 0, 0, 0, 0
	if f.hasLimiter {
		f.late = blockSize
	}
	layout := f.context.Inputs[0].Layout
	f.block = make([][blockSize]float32, layout.Channels)
	channels := layout.List()
	for len(channels) < layout.Channels {
		channels = append(channels, avutil.ChannelUnknown)
	}
	f.renderer, err = newRenderer(channels, f.layout.List(), f.hasLimiter)
	return err
}

// Activate implements [avfilter.Activator].
func (f *filter) Activate() error {
	if f.context.StopIfClosed() {
		return nil
	}
	in, out := f.context.Inputs[0], f.context.Outputs[0]
	if frame := in.Next(); frame != nil {
		f.context.SetReady() // The queue can have more frames.
		return f.render(frame)
	}
	status, _ := in.Status()
	switch {
	case status == nil:
		return f.context.ForwardRequest()
	case !f.isEnded:
		f.isEnded = true
		f.context.SetReady()
		return f.flush()
	}
	out.Finish(io.EOF, f.time())
	return nil
}

// time returns the time of the next output sample.
func (f *filter) time() int64 {
	if f.start == avutil.NoTimestamp {
		return f.start
	}
	return f.start + int64(f.out)
}

// render uses a frame of the input.
//
// Parameters:
//   - frame: the frame.
func (f *filter) render(frame *avutil.Frame) error {
	if frame.PTS != avutil.NoTimestamp {
		pts := avutil.RescaleTime(frame.PTS, f.context.Inputs[0].TimeBase, f.context.Outputs[0].TimeBase)
		difference := pts - f.start - int64(f.in)
		largest := int64(frame.SampleRate / 20) // A smaller difference is not a jump.
		if f.in == 0 {
			f.start = pts
		} else if f.start != avutil.NoTimestamp && max(difference, -difference) > largest {
			if err := f.flush(); err != nil {
				return err
			}
			if err := f.reset(pts); err != nil {
				return err
			}
		}
	}
	if list, _ := avutil.FindFrameData[*oamd.List](frame.SideData); list != nil {
		if err := f.renderer.add(list, f.in); err != nil {
			return err
		}
	}
	src := make([][]float32, len(f.block))
	for i := range src {
		src[i] = avutil.View[float32](frame.Data[i])[:frame.Samples]
	}
	f.in += frame.Samples
	return f.process(src, f.in-f.out)
}

// flush sends the last samples.
func (f *filter) flush() error {
	rest := f.in - f.out // This includes the delay.
	if rest == 0 {
		return nil
	}
	size := (rest+f.late+blockSize-1)/blockSize*blockSize - f.filled
	silence, src := make([]float32, size), make([][]float32, len(f.block))
	for i := range src {
		src[i] = silence
	}
	return f.process(src, rest)
}

// process calculates the blocks that are complete, and sends them.
//
// Parameters:
//   - src: the samples of each source.
//   - most: the largest number of samples for the output.
func (f *filter) process(src [][]float32, most int) error {
	total := f.filled + len(src[0])
	count := min(total-total%blockSize-f.late, most)
	result := f.context.Outputs[0].NewAudioFrame(max(count, 0))
	planes := make([][]float32, len(result.Data))
	for i := range planes {
		planes[i] = avutil.View[float32](result.Data[i])
	}
	for used := 0; used < len(src[0]); {
		n := 0
		for i := range f.block {
			n = copy(f.block[i][f.filled:], src[i][used:])
		}
		used += n
		if f.filled += n; f.filled < blockSize {
			break
		}
		f.filled = 0
		sound := f.renderer.run(f.block)
		if f.late > 0 {
			f.late -= blockSize
			continue
		}
		for i := range planes {
			planes[i] = planes[i][copy(planes[i], sound[i][:]):]
		}
	}
	if count <= 0 {
		return nil
	}
	result.PTS, result.Duration = f.time(), int64(count)
	f.out += count
	return f.context.Outputs[0].Push(result)
}
