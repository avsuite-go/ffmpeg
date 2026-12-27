// Filters that change the positions of pixels with Vulkan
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

// Ported to Go from libavfilter/vf_flip_vulkan.c and vf_transpose_vulkan.c in FFmpeg 9.1.

package vulkanfilter

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
)

func init() {
	for i, f := range []struct{ name, description string }{
		{"vflip_vulkan", "Vertically flip the input video in Vulkan"},
		{"hflip_vulkan", "Horizontally flip the input video in Vulkan"},
		{"flip_vulkan", "Flip both horizontally and vertically"},
	} {
		register(f.name, f.description, nil, func(*avfilter.Context, *avutil.Options) (effect, error) {
			return &flip{direction: int32(i)}, nil
		})
	}
	register("transpose_vulkan", "Transpose Vulkan Filter", []string{"dir", "passthrough"}, newTranspose)
}

// flip is the effect of the filters that turn a picture upside down or change its left and right sides.
type flip struct {
	direction int32 // 0 is vertical, 1 is horizontal, and 2 is the two directions.
}

// configure implements [effect].
func (e *flip) configure(f *filter, _ *avfilter.Link) ([]pass, error) {
	p, err := newPass("flip", vulkan.Storage, [2]int{f.planes(), f.planes()}, [3]int{32, 8, f.planes()})
	setPush(&p, &e.direction)
	return []pass{p}, err
}

// These are the values of the option passthrough. They select the pictures that do not change.
const (
	keepNone = iota
	keepLandscape
	keepPortrait
)

// transpose is the effect that makes the rows of the input the columns of the output.
type transpose struct {
	direction int32 // Bit 0 reverses the columns, and bit 1 reverses the rows.
	keep      int
}

// newTranspose makes the effect of the filter transpose_vulkan.
//
// Parameters:
//   - o: the options.
func newTranspose(_ *avfilter.Context, o *avutil.Options) (effect, error) {
	direction := o.NamedInt("dir", 0, 0, 7, map[string]int{"cclock_flip": 0, "clock": 1, "cclock": 2, "clock_flip": 3})
	e := &transpose{direction: int32(direction & 3), keep: avutil.Choice(o, "passthrough", keepNone, map[string]int{
		"none": keepNone, "landscape": keepLandscape, "portrait": keepPortrait,
	})}
	if direction&4 != 0 {
		e.keep = keepLandscape
	}
	return e, nil
}

// configure implements [effect].
func (e *transpose) configure(f *filter, out *avfilter.Link) ([]pass, error) {
	in, d := f.context.Inputs[0], f.contents.Descriptor()
	if in.Width >= in.Height && e.keep == keepLandscape || in.Width <= in.Height && e.keep == keepPortrait {
		return nil, nil
	}
	if d.ChromaShiftX != d.ChromaShiftY {
		return nil, fmt.Errorf("the format %s has a different chroma subsampling for rows and columns: %w", f.contents, avutil.ErrUnsupported)
	}
	out.Width, out.Height = in.Height, in.Width
	if in.SampleAspect.Num != 0 {
		out.SampleAspect = in.SampleAspect.Inverse()
	}
	p, err := newPass("transpose", vulkan.Storage, [2]int{f.planes(), f.planes()}, [3]int{32, 1, f.planes()})
	setPush(&p, &e.direction)
	return []pass{p}, err
}

// describe implements [describer].
func (e *transpose) describe(_ *filter, out, _ *avutil.Frame) error {
	if out.SampleAspect.Num != 0 {
		out.SampleAspect = out.SampleAspect.Inverse()
	}
	return nil
}
