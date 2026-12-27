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

// Ported to Go from libavfilter/vf_scale_cuda.c in FFmpeg 9.1.

package cudafilter

import (
	"errors"
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
)

// scaleFormats gives the formats of the filter and their names in the programs.
var scaleFormats = map[avutil.PixelFormat]string{
	avutil.PixelFormatYUV420P: "planar8", avutil.PixelFormatYUV422P: "planar8", avutil.PixelFormatYUV444P: "planar8",
	avutil.PixelFormatYUV420P10LE: "planar10", avutil.PixelFormatYUV422P10LE: "planar10", avutil.PixelFormatYUV444P10LE: "planar10",
	avutil.PixelFormatYUV444P10MSBLE: "planar16", avutil.PixelFormatYUV444P12MSBLE: "planar16", avutil.PixelFormatYUV444P16LE: "planar16",
	avutil.PixelFormatNV12: "semiplanar8", avutil.PixelFormatNV16: "semiplanar8",
	avutil.PixelFormatP010LE: "semiplanar10", avutil.PixelFormatP210LE: "semiplanar10",
	avutil.PixelFormatP012LE: "semiplanar16", avutil.PixelFormatP212LE: "semiplanar16",
	avutil.PixelFormatP016LE: "semiplanar16", avutil.PixelFormatP216LE: "semiplanar16",
	avutil.PixelFormatBGR0: "bgr0", avutil.PixelFormatRGB0: "rgb0", avutil.PixelFormatBGRA: "bgra", avutil.PixelFormatRGBA: "rgba",
}

// algorithm selects how the filter calculates a sample.
type algorithm int

// These are the algorithms. The usual one is bicubic, or nearest if the size does not change.
const (
	usual algorithm = iota
	nearest
	bilinear
	bicubic
	lanczos
)

// direct describes the programs that read all necessary samples at the same time. The index is the algorithm.
var direct = [...]struct {
	name string
	mode driver.TextureMode
}{
	usual:    {name: "Bicubic"},
	nearest:  {"Nearest", driver.TextureMode{Integer: 1}},
	bilinear: {"Bilinear", driver.TextureMode{Linear: 1, Integer: 1}},
	bicubic:  {name: "Bicubic"},
	lanczos:  {name: "Lanczos"},
}

// usualParameter is the value for the programs if the user does not set the option param.
const usualParameter = 999999

// conversion is the change between YUV and RGB.
type conversion int

const (
	sameModel conversion = iota
	toRGB
	toYUV
)

// scale is the filter scale_cuda.
type scale struct {
	*scaling.Sizer
	context *avfilter.Context

	// These are the options.
	algorithm   algorithm
	parameter   float64
	format      avutil.PixelFormat // The format of the output, or PixelNone for the format of the input.
	pass        bool               // Do not change frames that have the properties of the output.
	separate    int                // 1 uses one filter for each direction, 0 uses the direct programs, and -1 selects.
	outputRange avutil.ColorRange
	outputSpace avutil.ColorSpace

	pool       *avutil.SurfacePool // The frames of the output. It is nil if the filter does not change the frames.
	kernels    *kernels
	chain      *chain
	src, dst   *avutil.PixelDescriptor
	names      [2]string // The names of the input format and the output format in the programs.
	conversion conversion
	common     parameters
}

// newScale makes the filter scale_cuda.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newScale(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	s := &scale{
		context: c,
		algorithm: avutil.Choice(o, "interp_algo", usual, map[string]algorithm{
			"nearest": nearest, "bilinear": bilinear, "bicubic": bicubic, "lanczos": lanczos,
		}),
		parameter: o.Float("param", usualParameter, -math.MaxFloat32, math.MaxFloat32),
		format:    avutil.Option(o, "format", avutil.PixelNone, avutil.ParsePixelFormat),
		pass:      o.Bool("passthrough", true),
		separate:  o.AutoBool("use_filters"),
		outputRange: avutil.Choice(o, "out_range", avutil.RangeUnknown, map[string]avutil.ColorRange{
			"auto": avutil.RangeUnknown, "full": avutil.RangeFull, "jpeg": avutil.RangeFull, "pc": avutil.RangeFull,
			"limited": avutil.RangeLimited, "mpeg": avutil.RangeLimited, "tv": avutil.RangeLimited,
		}),
		outputSpace: avutil.Choice(o, "out_color_matrix", avutil.SpaceUnspecified, map[string]avutil.ColorSpace{
			"auto": avutil.SpaceUnspecified, "bt601": avutil.SpaceSMPTE170M, "smpte170m": avutil.SpaceSMPTE170M,
			"bt470": avutil.SpaceBT470BG, "bt470bg": avutil.SpaceBT470BG, "bt709": avutil.SpaceBT709, "fcc": avutil.SpaceFCC,
			"smpte240m": avutil.SpaceSMPTE240M, "ycgco": avutil.SpaceYCgCo, "bt2020": avutil.SpaceBT2020NCL, "bt2020nc": avutil.SpaceBT2020NCL,
		}),
	}
	var err error
	if s.Sizer, err = scaling.NewSizer(c, o, 0); err != nil {
		return nil, err
	}
	if s.UsesReference {
		return nil, errors.New("the filter has no second input for the size")
	}
	return s, nil
}

// Negotiate implements [avfilter.Negotiator]. The format in the memory of the card is not known at this time. Thus the two sides
// can have different colors, and ConfigureOutput finds a change that is not possible.
func (s *scale) Negotiate() error {
	in, out := avfilter.AnyVideo(), avfilter.AnyVideo()
	in.PixelFormats = avfilter.NewList(avutil.PixelFormatCUDA)
	out.PixelFormats = in.PixelFormats
	switch {
	case s.format == avutil.PixelNone:
		out.Locations = in.Locations
	case isRGB(s.format.Descriptor()):
		out.Spaces = avfilter.NewList(avutil.SpaceRGB)
		out.Ranges = avfilter.NewList(avutil.RangeFull, avutil.RangeUnknown)
		out.Locations = avfilter.NewList(avutil.ChromaUnspecified)
	default:
		spaces := []avutil.ColorSpace{avutil.SpaceSMPTE170M, avutil.SpaceUnspecified}
		for _, space := range avutil.ColorSpaces() {
			if space != avutil.SpaceSMPTE170M && space != avutil.SpaceUnspecified && space != avutil.SpaceRGB {
				spaces = append(spaces, space)
			}
		}
		out.Spaces = avfilter.NewList(spaces...)
		out.Ranges = avfilter.NewList(avutil.RangeLimited, avutil.RangeFull)
	}
	if !isRGB(s.format.Descriptor()) {
		if s.outputSpace != avutil.SpaceUnspecified {
			out.Spaces = avfilter.NewList(s.outputSpace)
		}
		if s.outputRange != avutil.RangeUnknown {
			out.Ranges = avfilter.NewList(s.outputRange)
		}
	}
	s.context.Inputs[0].To, s.context.Outputs[0].From = in, out
	return nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (s *scale) ConfigureOutput(out *avfilter.Link) error {
	in := s.context.Inputs[0]
	if in.Pool == nil {
		return errors.New("the frames are not in the memory of a graphics card; use hwupload_cuda before the filter")
	}
	device, ok := in.Pool.Device.Driver.(*cuda.Device)
	if !ok {
		return errors.New("the frames are not in the memory of an NVIDIA graphics card")
	}
	if err := s.Sizer.ConfigureOutput(out); err != nil {
		return err
	}
	s.Close()
	from, to := in.Pool.Contents, s.format
	if to == avutil.PixelNone {
		to = from
	}
	for i, f := range []avutil.PixelFormat{from, to} {
		if s.names[i] = scaleFormats[f]; s.names[i] == "" {
			return fmt.Errorf("the filter does not support the format %s: %w", f, avutil.ErrUnsupported)
		}
	}
	s.src, s.dst = from.Descriptor(), to.Descriptor()
	if err := s.configureColors(in, out); err != nil {
		return err
	}
	if s.pass && in.Width == out.Width && in.Height == out.Height && from == to {
		out.Pool = in.Pool
		return nil
	}

	var err error
	s.pool, err = in.Pool.Device.NewPool(avutil.SurfaceFormat{
		Format: avutil.PixelFormatCUDA, Contents: to, Width: out.Width, Height: out.Height,
	}, s.context.SurfaceCount)
	if err != nil {
		return err
	}
	out.Pool = s.pool
	text, err := scalePrograms()
	if err != nil {
		return err
	}
	s.kernels = newKernels(device, text)
	return device.Do(func() error { return s.prepare(in.Width, in.Height, false) })
}

// configureColors selects the change of the colors and calculates its matrix.
//
// Parameters:
//   - in, out: the input and the output.
func (s *scale) configureColors(in, out *avfilter.Link) error {
	s.common = parameters{parameter: float32(s.parameter)}
	switch fromRGB, resultRGB := isRGB(s.src), isRGB(s.dst); {
	case fromRGB == resultRGB:
		s.conversion = sameModel
	case resultRGB:
		s.conversion = toRGB
		if err := s.setMatrix(in.Color); err != nil {
			return err
		}
	default:
		s.conversion = toYUV
		if err := s.setMatrix(out.Color); err != nil {
			return err
		}
	}
	return s.checkColors(in.Color, out.Color)
}

// setMatrix calculates the matrix for a change between YUV and RGB.
//
// Parameters:
//   - c: the colors of the YUV side.
func (s *scale) setMatrix(c avutil.Color) error {
	space := c.Space
	if space == avutil.SpaceUnspecified {
		space = avutil.SpaceSMPTE170M
	}
	matrix, ok := space.FromRGB()
	if !ok || space == avutil.SpaceRGB || space == avutil.SpaceBT2020CL {
		return fmt.Errorf("the filter does not support the color space %v for a change between YUV and RGB: %w", space, avutil.ErrUnsupported)
	}
	luma, chroma := float32(1), float32(1) // The parts of the full range that the samples use.
	if c.Range != avutil.RangeFull {
		luma, chroma = 219./255, 224./255
		if space == avutil.SpaceYCgCo {
			chroma = luma
		}
		s.common.limitedRange = 1
	}
	if s.conversion == toRGB {
		matrix = scaling.Inverse(matrix)
	}
	for i, row := range matrix {
		for j, v := range row {
			part, plane := chroma, i // The index of the YUV plane is the row, or the column of the inverse matrix.
			if s.conversion == toRGB {
				plane = j
			}
			if plane == 0 {
				part = luma
			}
			if s.conversion == toRGB {
				part = 1 / part
			}
			s.common.matrix[i][j] = float32(v) * part
		}
	}
	return nil
}

// differ tells if two properties are known and not the same.
//
// Parameters:
//   - a, b: the properties.
//   - unknown: the value of a property that is not known.
func differ[T comparable](a, b, unknown T) bool { return a != b && a != unknown && b != unknown }

// checkColors finds a change of the colors that the programs cannot do.
//
// Parameters:
//   - in, out: the colors of the input and of the output.
func (s *scale) checkColors(in, out avutil.Color) error {
	subsampled := s.dst.ChromaShiftX != 0 || s.dst.ChromaShiftY != 0
	switch {
	case isRGB(s.dst):
		if s.outputRange != avutil.RangeUnknown || s.outputSpace != avutil.SpaceUnspecified {
			return errors.New("the options out_range and out_color_matrix cannot be used with RGB output")
		}
	case s.conversion == toYUV:
		if subsampled && differ(out.Location, avutil.ChromaCenter, avutil.ChromaUnspecified) {
			return fmt.Errorf("the filter puts the chroma in the center, and not at the position %v: %w", out.Location, avutil.ErrUnsupported)
		}
	case differ(in.Space, out.Space, avutil.SpaceUnspecified) || differ(in.Range, out.Range, avutil.RangeUnknown):
		return fmt.Errorf("the filter can only change the color space and the range (%v and %v to %v and %v) if the input is RGB: %w",
			in.Space, in.Range, out.Space, out.Range, avutil.ErrUnsupported)
	case subsampled && s.src.ChromaShiftX == s.dst.ChromaShiftX && s.src.ChromaShiftY == s.dst.ChromaShiftY &&
		differ(in.Location, out.Location, avutil.ChromaUnspecified):
		return fmt.Errorf("the filter cannot change the position of the chroma from %v to %v: %w", in.Location, out.Location, avutil.ErrUnsupported)
	}
	return nil
}

// Close implements [avfilter.Closer].
func (s *scale) Close() {
	if s.kernels != nil {
		s.kernels.Do(func() error {
			var err error
			if s.chain != nil {
				err = s.chain.close()
			}
			return errors.Join(err, s.kernels.close())
		})
	}
	s.pool.Release()
	s.pool, s.kernels, s.chain = nil, nil, nil
}

// FilterFrame implements [avfilter.FrameFilter].
func (s *scale) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) error {
	link := s.context.Outputs[0]
	if s.pool == nil {
		s.describe(frame)
		return link.Push(frame)
	}
	defer frame.Release()
	result, err := s.change(frame)
	if err != nil {
		return err
	}
	return link.Push(result)
}

// change returns the changed frame.
//
// Parameters:
//   - frame: the frame.
func (s *scale) change(frame *avutil.Frame) (result *avutil.Frame, err error) {
	in, out, crop := s.context.Inputs[0], s.context.Outputs[0], frame.Crop
	width, height := frame.Width-crop.Left-crop.Right, frame.Height-crop.Top-crop.Bottom
	if min(width, height, crop.Left, crop.Right, crop.Top, crop.Bottom+1) < 0 || width == 0 || height == 0 {
		return nil, errors.New("the visible part of the frame is not in the frame")
	}
	if result, err = s.pool.NewFrame(); err != nil {
		return nil, err
	}
	result.CopyProperties(frame)
	result.Width, result.Height, result.Crop = out.Width, out.Height, avutil.Crop{}
	if crop != (avutil.Crop{}) || width != out.Width || height != out.Height {
		result.SideData = result.SideData.WithoutSize()
	}
	if s.ResetAspect {
		result.SampleAspect = avutil.Rational{Num: 1, Den: 1}
	} else if frame.SampleAspect.Num != 0 {
		visible := &avfilter.Link{Properties: avfilter.Properties{Width: width, Height: height}}
		result.SampleAspect = s.OutputAspect(visible, out, frame.SampleAspect)
	}
	s.describe(result)

	cropped := crop.Left != 0 || crop.Top != 0 || width != in.Width || height != in.Height
	err = s.kernels.Do(func() error {
		if err := s.prepare(width, height, cropped); err != nil {
			return err
		}
		return s.chain.run(result, frame, s.common)
	})
	if err != nil {
		result.Release()
		return nil, err
	}
	return result, nil
}

// describe sets the colors of an output frame.
//
// Parameters:
//   - f: the frame with the colors of the input.
func (s *scale) describe(f *avutil.Frame) {
	link := s.context.Outputs[0].Color
	subsampled := s.dst.ChromaShiftX != 0 || s.dst.ChromaShiftY != 0
	switch {
	case s.conversion == toRGB:
		f.Color.Space, f.Color.Range, f.Color.Location = avutil.SpaceRGB, avutil.RangeFull, avutil.ChromaUnspecified
	case s.conversion == toYUV:
		f.Color.Space, f.Color.Range, f.Color.Location = link.Space, link.Range, avutil.ChromaUnspecified
		if subsampled {
			f.Color.Location = avutil.ChromaCenter
		}
	case !isRGB(s.dst):
		if f.Color.Space == avutil.SpaceUnspecified {
			f.Color.Space = link.Space
		}
		if f.Color.Range == avutil.RangeUnknown {
			f.Color.Range = link.Range
		}
		if subsampled && f.Color.Location == avutil.ChromaUnspecified {
			f.Color.Location = link.Location
		}
	}
}
