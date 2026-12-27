// A change of the size and of the pixel format with Vulkan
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

// Ported to Go from libavfilter/vf_scale_vulkan.c in FFmpeg 9.1.

package vulkanfilter

import (
	"errors"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkan"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
)

func init() {
	register("scale_vulkan", "Scale Vulkan frames", []string{"w", "h", "scaler", "format", "out_range"}, newScale)
}

// scale is the effect that changes the size and the pixel format.
type scale struct {
	*scaling.Sizer
	nearest     bool               // Do not mix adjacent pixels.
	format      avutil.PixelFormat // The format of the output, or PixelNone for the format of the input.
	outputRange avutil.ColorRange

	src, dst *avutil.PixelDescriptor
	same     *copyValues    // The values for the program that does not change the format, or nil.
	convert  *convertValues // The values for the program that changes the format, or nil.
}

// copyValues is the layout of the values for the program scale. The program can also change RGB to YUV, but the program convert
// does this for more formats.
type copyValues struct {
	_             [4][4]float32
	left, top     int32
	width, height int32
	inputSize     [2]float32
	inputChroma   [2]float32
	outputChroma  [2]float32
}

// convertValues is the layout of the values for the program convert.
type convertValues struct {
	rows          [3][4]float32
	visible       [2]float32
	offset        [2]float32
	inputSize     [2]float32
	inputChroma   [2]float32
	outputChroma  [2]float32
	alpha, output float32
}

// newScale makes the effect of the filter scale_vulkan.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newScale(c *avfilter.Context, o *avutil.Options) (effect, error) {
	e := &scale{
		nearest: o.NamedInt("scaler", 0, 0, 1, map[string]int{"bilinear": 0, "nearest": 1}) == 1,
		format:  avutil.Option(o, "format", avutil.PixelNone, avutil.ParsePixelFormat),
		outputRange: avutil.Choice(o, "out_range", avutil.RangeUnknown, map[string]avutil.ColorRange{
			"full": avutil.RangeFull, "jpeg": avutil.RangeFull, "pc": avutil.RangeFull,
			"limited": avutil.RangeLimited, "mpeg": avutil.RangeLimited, "tv": avutil.RangeLimited,
		}),
	}
	var err error
	if e.Sizer, err = scaling.NewSizer(c, o, 0); err != nil {
		return nil, err
	}
	if e.UsesReference {
		return nil, errors.New("the filter has no second input for the size")
	}
	return e, nil
}

// negotiate implements [negotiator].
func (e *scale) negotiate(c *avfilter.Context) {
	scaling.NegotiateDevice(c, avutil.PixelFormatVULKAN, e.format, avutil.SpaceUnspecified, e.outputRange)
}

// isRGB tells if a format has red, green and blue.
//
// Parameters:
//   - d: the description of the format.
func isRGB(d *avutil.PixelDescriptor) bool { return d.Flags&avutil.PixelRGB != 0 }

// isSubsampled tells if a format has fewer chroma samples than luma samples.
//
// Parameters:
//   - d: the description of the format.
func isSubsampled(d *avutil.PixelDescriptor) bool { return d.ChromaShiftX != 0 || d.ChromaShiftY != 0 }

// configure implements [effect].
func (e *scale) configure(f *filter, out *avfilter.Link) ([]pass, error) {
	in := f.context.Inputs[0]
	if err := e.Sizer.ConfigureOutput(out); err != nil {
		return nil, err
	}
	e.src, e.same, e.convert = f.contents.Descriptor(), nil, nil
	if e.format != avutil.PixelNone {
		f.contents = e.format
	}
	e.dst = f.contents.Descriptor()
	name, group := "scale", [3]int{32, 32, 1}
	planes := [2]int{e.src.Planes(), e.dst.Planes()}
	if e.src != e.dst {
		name = "convert"
	} else if e.outputRange != avutil.RangeUnknown && e.outputRange != in.Color.Range && !isRGB(e.src) {
		return nil, fmt.Errorf("the filter cannot change the range without a change of the format: %w", avutil.ErrUnsupported)
	}
	p, err := newPass(name, vulkan.Sampled, planes, group)
	if err != nil {
		return nil, err
	}
	p.Nearest = e.nearest
	size := [2]float32{float32(in.Pool.Width), float32(in.Pool.Height)}
	if e.src != e.dst {
		e.convert = &convertValues{inputSize: size}
		if p.Constants, err = e.convert.set(e.src, e.dst, in.Color, out.Color); err != nil {
			return nil, err
		}
		setPush(&p, e.convert)
		return []pass{p}, nil
	}
	e.same = &copyValues{inputSize: size}
	chroma := int32(0) // Each bit is a plane with fewer samples.
	if isSubsampled(e.src) {
		chroma = 1<<e.src.Component[1].Plane | 1<<e.src.Component[2].Plane
	}
	p.Constants = []int32{int32(planes[1]), 0, 0, chroma, int32(e.src.ChromaShiftX), int32(e.src.ChromaShiftY)}
	setPush(&p, e.same)
	return []pass{p}, nil
}

// describe implements [describer].
func (e *scale) describe(f *filter, out, in *avutil.Frame) error {
	crop := in.Crop
	width, height := in.Width-crop.Left-crop.Right, in.Height-crop.Top-crop.Bottom
	if min(crop.Left, crop.Top, width-1, height-1) < 0 {
		return errors.New("the visible part of the frame is not in the frame")
	}
	visible := &avfilter.Link{Properties: avfilter.Properties{Width: width, Height: height}}
	out.Crop = avutil.Crop{}
	if in.Width != out.Width || in.Height != out.Height || crop != out.Crop {
		out.SideData = out.SideData.WithoutSize()
	}
	if in.SampleAspect.Num != 0 {
		out.SampleAspect = e.OutputAspect(visible, f.context.Outputs[0], in.SampleAspect)
	}
	e.describeColor(&out.Color, f.context.Outputs[0].Color)

	location := in.Color.Location
	if location == avutil.ChromaUnspecified {
		location = out.Color.Location
	}
	from, to := chromaOffset(location, e.src), chromaOffset(out.Color.Location, e.dst)
	if v := e.same; v != nil {
		v.left, v.top, v.width, v.height = int32(crop.Left), int32(crop.Top), int32(width), int32(height)
		v.inputChroma, v.outputChroma = from, to
	}
	if v := e.convert; v != nil {
		v.visible = [2]float32{float32(width) / v.inputSize[0], float32(height) / v.inputSize[1]}
		v.offset = [2]float32{float32(crop.Left) / v.inputSize[0], float32(crop.Top) / v.inputSize[1]}
		v.inputChroma, v.outputChroma = from, to
	}
	return nil
}

// describeColor changes the colors of the input to those of the output.
//
// Parameters:
//   - c: the colors.
//   - link: the colors of the output link.
func (e *scale) describeColor(c *avutil.Color, link avutil.Color) {
	switch fromRGB, toRGB := isRGB(e.src), isRGB(e.dst); {
	case toRGB && !fromRGB:
		c.Space, c.Range, c.Location = avutil.SpaceRGB, avutil.RangeFull, avutil.ChromaUnspecified
	case fromRGB && !toRGB:
		c.Space, c.Range = link.Space, link.Range
	}
	if toRGB := isRGB(e.dst); !toRGB && link.Location != avutil.ChromaUnspecified {
		c.Location = link.Location
	} else if !toRGB && e.src != e.dst && isSubsampled(e.dst) && !isSubsampled(e.src) {
		c.Location = avutil.ChromaTopleft
	}
}

// chromaOffset returns the distance of the first chroma sample from the first luma sample, in luma samples. A position that is
// not known is the center.
//
// Parameters:
//   - location: the position.
//   - d: the description of the format.
func chromaOffset(location avutil.ChromaLocation, d *avutil.PixelDescriptor) [2]float32 {
	position, ok := map[avutil.ChromaLocation][2]float32{
		avutil.ChromaLeft: {0, 0.5}, avutil.ChromaTopleft: {0, 0}, avutil.ChromaTop: {0.5, 0},
		avutil.ChromaBottomleft: {0, 1}, avutil.ChromaBottom: {0.5, 1},
	}[location]
	if !ok {
		position = [2]float32{0.5, 0.5}
	}
	return [2]float32{position[0] * float32(int(1)<<d.ChromaShiftX-1), position[1] * float32(int(1)<<d.ChromaShiftY-1)}
}
