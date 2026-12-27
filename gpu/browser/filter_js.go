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
	"fmt"
	"io"
	"math"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
	"github.com/avsuite-go/ffmpeg/swscale"
)

func init() {
	for _, d := range []avfilter.Descriptor{
		{
			Name: "scale_webgpu", Description: "Change the size and the pixel format of frames in a browser with WebGPU.",
			Options: append([]string{"w", "h", "flags", "format", "size", "out_color_matrix", "out_range", "force_original_aspect_ratio",
				"force_divisible_by", "reset_sar"}, swscale.OptionNames...),
			Aliases: map[string]string{"width": "w", "height": "h", "s": "size"},
			New:     newScaleFilter,
		},
		{
			Name: "gblur_webgpu", Description: "Apply Gaussian Blur filter in a browser with WebGPU.",
			Options: []string{"sigma", "sigmaV", "planes", "size", "sizeV"}, New: newBlurFilter,
		},
	} {
		d.Inputs, d.Outputs, d.Hardware = avfilter.VideoPads, avfilter.VideoPads, true
		avfilter.Register(&d)
	}
}

// planner is the part of a filter that is different for each type.
type planner interface {
	// contents returns the pixel format of the output.
	contents(in avutil.PixelFormat) avutil.PixelFormat
	// filters returns the filters for the rows and the columns of each component.
	filters(dst, src *avutil.Frame) (*[4]swscale.PlaneFilter, error)
}

// filter is the common part of the filters for WebGPU. It has some frames in work at the same time, because the graphics card and the
// browser need time to give the result of each one.
type filter struct {
	planner
	context  *avfilter.Context
	graphics *graphics
	pool     *avutil.SurfacePool // The frames of the output.
	kernel   *kernel
	shape    shape // The input of the kernel.
	tasks    []*task
}

// shape has the properties of an input that change the kernel.
type shape struct {
	format        avutil.PixelFormat
	width, height int
	color         avutil.Color
}

// taskLimit is the largest number of frames in work.
const taskLimit = 4

// task is a frame in work.
type task struct {
	in, out *avutil.Frame
	err     error
	done    chan struct{} // It is closed at the end.
}

// newFilter makes the common part of a filter.
//
// Parameters:
//   - c: the filter.
//   - p: the part that is different.
func newFilter(c *avfilter.Context, p planner) (filter, error) {
	g, err := connectGraphics()
	if err == nil && g.software {
		c.Log("the browser uses no graphics card; the usual filters are faster")
	}
	return filter{planner: p, context: c, graphics: g}, err
}

// Negotiate implements [avfilter.Negotiator].
func (f *filter) Negotiate() error {
	f.context.SetCommon(avfilter.Formats{PixelFormats: avfilter.NewList(avutil.PixelFormatWEBCODECS)})
	return nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (f *filter) ConfigureOutput(out *avfilter.Link) error {
	in := f.context.Inputs[0]
	if in.Pool == nil {
		return errors.New("the frames are not in a browser; use hwupload before the filter")
	}
	if out.Width == 0 {
		out.Width, out.Height = in.Width, in.Height
	}
	format := avutil.SurfaceFormat{
		Format: avutil.PixelFormatWEBCODECS, Contents: f.contents(in.Pool.Contents), Width: out.Width, Height: out.Height,
	}
	f.pool.Release()
	var err error
	f.pool, err = in.Pool.Device.NewPool(format, f.context.SurfaceCount)
	out.Pool = f.pool
	return err
}

// FilterFrame implements [avfilter.FrameFilter].
func (f *filter) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) error {
	t := &task{in: frame, done: make(chan struct{})}
	if err := f.prepare(t); err != nil {
		t.release()
		return err
	}
	f.tasks = append(f.tasks, t)
	go func(k *kernel) {
		defer close(t.done)
		var result js.Value
		if result, t.err = k.run(videoFrame(t.in), t.plain(f.pool.Contents)); t.err == nil {
			t.out.Surface().Handle.(*surface).set(result)
		}
	}(f.kernel)
	if len(f.tasks) >= taskLimit {
		return f.send()
	}
	return nil
}

// plain returns the properties of the output with the format of its pixels.
//
// Parameters:
//   - contents: the format.
func (t *task) plain(contents avutil.PixelFormat) *avutil.Frame {
	return &avutil.Frame{PixelFormat: contents, Width: t.out.Width, Height: t.out.Height, Color: t.out.Color}
}

// release releases the frames.
func (t *task) release() {
	t.in.Release()
	if t.out != nil {
		t.out.Release()
	}
}

// prepare makes the frame for the output. It also makes a new kernel if the input is different from the last one.
//
// Parameters:
//   - t: the task with the input.
func (f *filter) prepare(t *task) (err error) {
	in, link := t.in, f.context.Outputs[0]
	pool := in.Pool()
	if pool == nil || !videoFrame(in).Truthy() {
		return errors.New("the frame has no pixels in a browser")
	}
	if t.out, err = link.NewVideoFrame(); err != nil {
		return err
	}
	color, aspect := t.out.Color, t.out.SampleAspect
	t.out.CopyProperties(in)
	t.out.SampleAspect = aspect
	t.out.Color.Space, t.out.Color.Range = color.Space, color.Range
	if in.Width != t.out.Width || in.Height != t.out.Height {
		t.out.SideData = t.out.SideData.WithoutSize()
	}
	if next := (shape{pool.Contents, in.Width, in.Height, in.Color}); f.kernel == nil || f.shape != next {
		for len(f.tasks) > 0 { // They use the memory of the kernel.
			if err := f.send(); err != nil {
				return err
			}
		}
		f.kernel.close()
		f.kernel = nil
		source := &avutil.Frame{PixelFormat: next.format, Width: next.width, Height: next.height, Color: next.color}
		if f.kernel, err = f.compile(t.plain(f.pool.Contents), source); err != nil {
			return err
		}
		f.shape = next
	}
	return nil
}

// compile makes the kernel.
//
// Parameters:
//   - dst, src: the frames. They have only properties.
func (f *filter) compile(dst, src *avutil.Frame) (*kernel, error) {
	filters, err := f.filters(dst, src)
	if err != nil {
		return nil, err
	}
	r := &resampling{filters: *filters}
	if r.colors, err = newColorChange(dst, src); err != nil {
		return nil, err
	}
	if r.src, err = newPicture(src.PixelFormat, src.Width, src.Height); err != nil {
		return nil, err
	}
	if r.dst, err = newPicture(dst.PixelFormat, dst.Width, dst.Height); err != nil {
		return nil, err
	}
	return newKernel(f.graphics, r)
}

// take waits for the oldest task and removes it.
func (f *filter) take() *task {
	t := f.tasks[0]
	f.tasks = f.tasks[1:]
	<-t.done
	return t
}

// send waits for the oldest task and gives its frame to the next filter.
func (f *filter) send() error {
	t := f.take()
	if t.err != nil {
		t.release()
		return fmt.Errorf("the graphics card cannot change the frame: %w", t.err)
	}
	t.in.Release()
	return f.context.Outputs[0].Push(t.out)
}

// RequestFrame implements [avfilter.Requester]. At the end of the input, it gives the frames in work.
func (f *filter) RequestFrame(*avfilter.Link) error {
	err := f.context.Inputs[0].RequestFrame()
	if err == io.EOF && len(f.tasks) > 0 {
		return f.send()
	}
	return err
}

// Close implements [avfilter.Closer].
func (f *filter) Close() {
	for len(f.tasks) > 0 {
		f.take().release()
	}
	f.kernel.close()
	f.kernel = nil
	f.pool.Release()
	f.pool = nil
}

// scaleFilter changes the size, the pixel format and the range of the colors.
type scaleFilter struct {
	filter
	*scaling.Sizer
	options swscale.Options
	format  avutil.PixelFormat // The format of the output, or PixelNone for the format of the input.
	colors  scaling.Overrides
}

// newScaleFilter makes the filter scale_webgpu.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newScaleFilter(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	s := &scaleFilter{
		options: swscale.ParseOptions(o), colors: scaling.NewOverrides(o, "out_"),
		format: avutil.Option(o, "format", avutil.PixelNone, avutil.ParsePixelFormat),
	}
	s.options.Flags = swscale.ParseFlags(o, "flags", s.options.Flags)
	var err error
	if s.Sizer, err = scaling.NewSizer(c, o, 0); err != nil {
		return nil, err
	}
	if s.UsesReference {
		return nil, errors.New("the filter has no second input for the size")
	}
	s.filter, err = newFilter(c, s)
	return s, err
}

func (s *scaleFilter) contents(in avutil.PixelFormat) avutil.PixelFormat {
	if s.format != avutil.PixelNone {
		return s.format
	}
	return in
}

func (s *scaleFilter) filters(dst, src *avutil.Frame) (*[4]swscale.PlaneFilter, error) {
	f, err := s.options.NewFilters(dst, src)
	if err != nil {
		return nil, err
	}
	return &[4]swscale.PlaneFilter{f.Luma, f.Chroma, f.Chroma, f.Luma}, nil
}

// Negotiate implements [avfilter.Negotiator].
func (s *scaleFilter) Negotiate() error {
	in, out := avfilter.AnyVideo(), avfilter.AnyVideo()
	in.PixelFormats = avfilter.NewList(avutil.PixelFormatWEBCODECS)
	out.PixelFormats = in.PixelFormats
	if s.colors.Space != nil {
		out.Spaces = avfilter.NewList(*s.colors.Space)
	}
	if s.colors.Range != nil {
		out.Ranges = avfilter.NewList(*s.colors.Range)
	}
	s.context.Inputs[0].To, s.context.Outputs[0].From = in, out
	return nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (s *scaleFilter) ConfigureOutput(out *avfilter.Link) error {
	if err := s.Sizer.ConfigureOutput(out); err != nil {
		return err
	}
	return s.filter.ConfigureOutput(out)
}

// blurFilter is a blur with a Gaussian function.
type blurFilter struct {
	filter
	horizontal, vertical []float32
	planes               int // The bit with the index of a plane selects it.
}

// newBlurFilter makes the filter gblur_webgpu.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newBlurFilter(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	b := &blurFilter{planes: o.Int("planes", 15, 0, 15)}
	deviation, size := o.Float("sigma", 0.5, 0.01, 1024), o.Int("size", 19, 1, 127)
	b.horizontal = gaussian(deviation, size)
	vertical, height := o.Float("sigmaV", 0, 0, 1024), o.Int("sizeV", 0, 0, 127)
	if vertical <= 0 {
		vertical = deviation
	}
	if height <= 0 {
		height = size
	}
	b.vertical = gaussian(vertical, height)
	var err error
	b.filter, err = newFilter(c, b)
	return b, err
}

// gaussian returns the weights of a Gaussian function. Their sum is 1.
//
// Parameters:
//   - deviation: the standard deviation in samples.
//   - size: the number of weights. If it is even, the function returns one more.
func gaussian(deviation float64, size int) []float32 {
	weights := make([]float32, size|1)
	sum := 0.0
	value := func(i int) float64 {
		d := float64(i-size/2) / deviation
		return math.Exp(-0.5 * d * d)
	}
	for i := range weights {
		sum += value(i)
	}
	for i := range weights {
		weights[i] = float32(value(i) / sum)
	}
	return weights
}

func (b *blurFilter) contents(in avutil.PixelFormat) avutil.PixelFormat { return in }

func (b *blurFilter) filters(_, src *avutil.Frame) (*[4]swscale.PlaneFilter, error) {
	p, err := newPicture(src.PixelFormat, src.Width, src.Height)
	if err != nil {
		return nil, err
	}
	filters := &[4]swscale.PlaneFilter{}
	for c := range filters {
		width, height := p.component(c)
		horizontal, vertical := []float32{1}, []float32{1}
		if b.planes>>src.PixelFormat.Descriptor().Component[c].Plane&1 != 0 {
			horizontal, vertical = b.horizontal, b.vertical
		}
		filters[c] = swscale.PlaneFilter{Horizontal: repeat(horizontal, width), Vertical: repeat(vertical, height)}
	}
	return filters, nil
}

// repeat makes a filter that has the same weights for each position. The kernel repeats the samples at the edges.
//
// Parameters:
//   - weights: the weights. Their number is odd.
//   - count: the number of positions.
func repeat(weights []float32, count int) swscale.Filter {
	f := swscale.Filter{Size: len(weights)}
	for i := range count {
		f.Weights = append(f.Weights, weights...)
		f.Positions = append(f.Positions, int32(i-len(weights)/2))
	}
	return f
}
