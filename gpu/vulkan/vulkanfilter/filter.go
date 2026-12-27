// The common part of the filters for graphics cards with Vulkan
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

// Package vulkanfilter adds the filters that operate on a graphics card with Vulkan. The frames stay in the memory of the card.
package vulkanfilter

import (
	"embed"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

// register adds a filter with one input and one output.
//
// Parameters:
//   - name, description: the texts of FFmpeg.
//   - options: the names of the options.
//   - create: reads the options and makes the special part of the filter.
func register(name, description string, options []string, create func(c *avfilter.Context, o *avutil.Options) (effect, error)) {
	avfilter.Register(&avfilter.Descriptor{
		Name: name, Description: description, Options: options, Inputs: avfilter.VideoPads, Outputs: avfilter.VideoPads, Hardware: true,
		New: func(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
			e, err := create(c, o)
			if err != nil {
				return nil, err
			}
			return &filter{context: c, effect: e}, nil
		},
	})
}

// effect is the part that is different for each filter.
type effect interface {
	// configure selects the passes for the input. The output link and the field contents have the values of the input, and the
	// function can change them. Without a pass, the filter does not change the frames.
	configure(f *filter, out *avfilter.Link) ([]pass, error)
}

// negotiator is an [effect] that changes the colors.
type negotiator interface{ negotiate(c *avfilter.Context) }

// describer is an [effect] that needs the properties of each frame.
type describer interface {
	// describe changes the properties of the output frame, which are those of the input frame. It also sets the values for the
	// program.
	describe(f *filter, out, in *avutil.Frame) error
}

// pass is one step of a filter. Each step reads the images of the step before it.
type pass struct {
	vulkan.Source
	push   unsafe.Pointer    // The values for the program, or nil.
	memory []vulkan.Resource // The memory of the second set of resources, if the program has one.
	depth  int               // The number of groups in the third dimension.

	program *vulkan.Program
}

//go:embed shaders/*.spv
var shaders embed.FS

// newPass makes a pass that reads all planes of an image and writes all planes of an image.
//
// Parameters:
//   - shader: the name of the program.
//   - input: the access to the input.
//   - planes: the number of planes of the input and of the output.
//   - size: the number of pixels in a group.
func newPass(shader string, input vulkan.Kind, planes [2]int, size [3]int) (pass, error) {
	code, err := shaders.ReadFile("shaders/" + shader + ".spv")
	return pass{Source: vulkan.Source{
		Code: code, LocalSize: size, Sets: [][]vulkan.Binding{{{Kind: input, Count: planes[0]}, {Kind: vulkan.Storage, Count: planes[1]}}},
	}, depth: 1}, err
}

// setPush sets the values for the program.
//
// Parameters:
//   - p: the pass.
//   - values: the values, in the layout of the program.
func setPush[T any](p *pass, values *T) {
	p.push, p.Push = unsafe.Pointer(values), int(unsafe.Sizeof(*values))
}

// filter runs the passes of an [effect].
type filter struct {
	effect
	context  *avfilter.Context
	device   *vulkan.Device
	contents avutil.PixelFormat  // The format of the output.
	pool     *avutil.SurfacePool // The frames of the output. It is nil if the filter does not change the frames.
	passes   []pass
	last     vulkan.Point // The end of the last work.
}

// planes returns the number of planes of the output.
func (f *filter) planes() int { return f.contents.Descriptor().Planes() }

// Negotiate implements [avfilter.Negotiator].
func (f *filter) Negotiate() error {
	if n, ok := f.effect.(negotiator); ok {
		n.negotiate(f.context)
		return nil
	}
	f.context.SetCommon(avfilter.Formats{PixelFormats: avfilter.NewList(avutil.PixelFormatVULKAN)})
	return nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (f *filter) ConfigureOutput(out *avfilter.Link) error {
	f.Close()
	in := f.context.Inputs[0]
	var err error
	if f.device, err = vulkan.DeviceOf(in.Pool); err != nil {
		return err
	}
	f.contents = in.Pool.Contents
	out.Width, out.Height = in.Width, in.Height
	passes, err := f.configure(f, out)
	if err != nil {
		return err
	}
	if len(passes) == 0 {
		out.Pool = in.Pool
		return nil
	}
	for _, p := range passes {
		if p.program, err = f.device.NewProgram(p.Source); err != nil {
			return err
		}
		f.passes = append(f.passes, p)
	}
	f.pool, err = in.Pool.Device.NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatVULKAN, Contents: f.contents, Width: out.Width, Height: out.Height,
	}, f.context.SurfaceCount)
	out.Pool = f.pool
	return err
}

// Close implements [avfilter.Closer].
func (f *filter) Close() {
	f.last.Wait() // After an error, the card does no more work.
	for _, p := range f.passes {
		p.program.Close()
		for _, r := range p.memory {
			r.Buffer.Close()
		}
	}
	f.pool.Release()
	f.passes, f.pool = nil, nil
}

// FilterFrame implements [avfilter.FrameFilter].
func (f *filter) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) error {
	link := f.context.Outputs[0]
	if f.pool == nil {
		return link.Push(frame)
	}
	defer frame.Release()
	images := []*avutil.Frame{frame} // The input, the results between the passes, and the output.
	defer func() {
		for _, image := range images[1:] {
			image.Release()
		}
	}()
	for range f.passes {
		image, err := f.pool.NewFrame()
		if err != nil {
			return err
		}
		images = append(images, image)
	}
	out := images[len(images)-1]
	width, height := out.Width, out.Height
	out.CopyProperties(frame)
	out.Width, out.Height = width, height
	if d, ok := f.effect.(describer); ok {
		if err := d.describe(f, out, frame); err != nil {
			return err
		}
	}
	if err := f.run(images); err != nil {
		return err
	}
	return link.Push(out.Share())
}

// run gives the passes to the card.
//
// Parameters:
//   - frames: the input, the results between the passes, and the output.
func (f *filter) run(frames []*avutil.Frame) (err error) {
	images := make([]*vulkan.Image, len(frames))
	access := make([]vulkan.Access, len(frames))
	for i, frame := range frames {
		images[i] = vulkan.ImageOf(frame)
		access[i] = vulkan.Store(images[i])
	}
	if f.passes[0].Sets[0][0].Kind == vulkan.Sampled {
		access[0] = vulkan.Sample(images[0])
	} else {
		access[0] = vulkan.Load(images[0])
	}
	out := frames[len(frames)-1]
	f.last, err = f.device.Submit(f.device.Compute, access, func(c *vulkan.Commands) error {
		for i, p := range f.passes {
			if i > 0 {
				c.WaitForPrograms()
			}
			sets := [][]vulkan.Resource{{{Image: images[i]}, {Image: images[i+1]}}}
			if p.memory != nil {
				sets = append(sets, p.memory)
			}
			if err := c.Run(p.program, sets, p.push, out.Width, out.Height, p.depth); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
