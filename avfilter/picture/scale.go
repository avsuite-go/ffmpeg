// the filters that change the size and the format of pictures
// Copyright (c) 2007 Bobby Bingham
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

// Ported to Go from libavfilter/vf_scale.c and libavfilter/scale_eval.c in FFmpeg 9.1.

package picture

import (
	"slices"
	"strings"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
	"github.com/avsuite-go/ffmpeg/swscale"
)

// scaleOptions lists the options that only the scale filters have, in the order for options without names.
var scaleOptions = strings.Fields(`w h flags interl size in_color_matrix out_color_matrix in_range out_range in_chroma_loc
	out_chroma_loc in_primaries out_primaries in_transfer out_transfer in_v_chr_pos in_h_chr_pos out_v_chr_pos
	out_h_chr_pos force_original_aspect_ratio force_divisible_by reset_sar param0 param1 eval`)

// scaleAliases gives the short names of the options.
var scaleAliases = map[string]string{"width": "w", "height": "h", "s": "size"}

func init() {
	common := avfilter.Descriptor{Unnamed: len(scaleOptions), Aliases: scaleAliases}
	common.Options = append(append(common.Options, scaleOptions...), swscale.OptionNames...)

	scale := common
	scale.Name, scale.Description = "scale", "Scale the input video size and/or convert the image format."
	scale.Options = append(scale.Options, avfilter.SyncOptionNames...)
	scale.Inputs, scale.Outputs, scale.New = avfilter.VideoPads, avfilter.VideoPads, newScale
	avfilter.Register(&scale)

	old := common
	old.Name = "scale2ref"
	old.Description = "Scale the input video size and/or convert the image format to the given reference."
	pads := []avfilter.Pad{avfilter.VideoPads[0], referencePad}
	old.Inputs, old.Outputs, old.New = pads, pads, newScaleToReference
	avfilter.Register(&old)
}

// referencePad is the input for the picture whose size the filter uses.
var referencePad = avfilter.Pad{Name: "ref", Type: avutil.MediaVideo}

// scaler is the common part of the filters scale and scale2ref.
type scaler struct {
	*scaling.Sizer
	context    *avfilter.Context
	options    swscale.Options
	converter  *swscale.Context
	in, out    scaling.Overrides
	interlaced int // 1 for interlaced frames, 0 for progressive frames, and -1 for the property of each frame.
}

// newScaler reads the options.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
//   - shape: the index of the input that has the shape of the output.
func newScaler(c *avfilter.Context, o *avutil.Options, shape int) (*scaler, error) {
	sizer, err := scaling.NewSizer(c, o, shape)
	if err != nil {
		return nil, err
	}
	s := &scaler{
		Sizer: sizer, context: c, options: swscale.ParseOptions(o), in: scaling.NewOverrides(o, "in_"), out: scaling.NewOverrides(o, "out_"),
		interlaced: avutil.Option(o, "interl", 0, func(text string) (int, error) {
			if text == "auto" || text == "-1" {
				return -1, nil
			}
			value := avutil.NewOptions(map[string]string{"interl": text})
			if value.Bool("interl", false) {
				return 1, value.Err()
			}
			return 0, value.Err()
		}),
	}
	s.options.Flags = swscale.ParseFlags(o, "flags", s.options.Flags)
	if o.String("threads", "") == "" {
		s.options.Threads = 0
	}
	position := func(name string) int {
		return o.Int(name, swscale.AutoChromaPosition, swscale.AutoChromaPosition, 512)
	}
	s.options.InputChroma = swscale.ChromaPosition{X: position("in_h_chr_pos"), Y: position("in_v_chr_pos")}
	s.options.OutputChroma = swscale.ChromaPosition{X: position("out_h_chr_pos"), Y: position("out_v_chr_pos")}
	s.converter = swscale.New(s.options)
	return s, nil
}

// supported returns a list with the values that the scaler supports.
//
// Parameters:
//   - values: the possible values.
//   - condition: tells if the scaler supports a value.
func supported[T comparable](values []T, condition func(T) bool) *avfilter.List[T] {
	return avfilter.NewList(slices.DeleteFunc(slices.Clone(values), func(v T) bool { return !condition(v) })...)
}

// Negotiate implements [avfilter.Negotiator].
func (s *scaler) Negotiate() error {
	in, out := avfilter.AnyVideo(), avfilter.AnyVideo()
	in.PixelFormats = supported(avutil.PixelFormats(), swscale.SupportsInput)
	in.Spaces = supported(avfilter.AnySpace().Values(), swscale.SupportsSpace)
	if s.options.AlphaBlend != swscale.AlphaIgnore {
		in.Alphas = avfilter.NewList(avutil.AlphaStraight)
	}
	out.PixelFormats = supported(avutil.PixelFormats(), func(f avutil.PixelFormat) bool {
		return swscale.SupportsOutput(f) || f == avutil.PixelFormatPAL8
	})
	out.Spaces = supported(avfilter.AnySpace().Values(), swscale.SupportsSpace)
	if s.out.Space != nil {
		out.Spaces = avfilter.NewList(*s.out.Space)
	}
	if s.out.Range != nil {
		out.Ranges = avfilter.NewList(*s.out.Range)
	}
	if s.out.Location != nil {
		out.Locations = avfilter.NewList(*s.out.Location)
	}
	s.context.Inputs[0].To, s.context.Outputs[0].From = in, out
	return nil
}

// convert changes the size and the format of a frame. The frame then belongs to the function.
//
// Parameters:
//   - in: the frame.
func (s *scaler) convert(in *avutil.Frame) (*avutil.Frame, error) {
	if err := s.Reconfigure(in); err != nil {
		in.Release()
		return nil, err
	}
	link, first := s.context.Outputs[0], s.context.Inputs[0]
	s.in.Apply(&in.Color)
	interlaced := in.Interlaced
	if s.interlaced >= 0 {
		in.Interlaced = s.interlaced > 0
	}
	out := &avutil.Frame{PixelFormat: link.PixelFormat, Width: link.Width, Height: link.Height}
	out.CopyProperties(in)
	if out.Width != in.Width || out.Height != in.Height {
		out.SideData = out.SideData.WithoutSize()
	}
	out.Color.Range, out.Color.Space, out.Color.Alpha = link.Color.Range, link.Color.Space, link.Color.Alpha
	if link.Color.Location != avutil.ChromaUnspecified {
		out.Color.Location = link.Color.Location
	}
	scaling.Replace(&out.Color.Location, s.out.Location)
	scaling.Replace(&out.Color.Primaries, s.out.Primaries)
	scaling.Replace(&out.Color.Transfer, s.out.Transfer)
	if out.Color.Primaries != in.Color.Primaries || out.Color.Transfer != in.Color.Transfer {
		out.SideData = out.SideData.WithoutColor()
	}
	if s.ResetAspect {
		out.SampleAspect = link.SampleAspect
	} else if in.SampleAspect.Num != 0 {
		out.SampleAspect = s.OutputAspect(first, link, in.SampleAspect)
	}
	if swscale.Same(out, in) {
		in.Color.Location, in.Interlaced = out.Color.Location, interlaced
		return in, nil
	}
	defer in.Release()
	if err := out.AllocateImage(); err != nil {
		return nil, err
	}
	if out.PixelFormat == avutil.PixelFormatPAL8 {
		out.PixelFormat = avutil.PixelFormatBGR8
		swscale.SetPalette(out.Data[1], out.PixelFormat)
	}
	if err := s.converter.Scale(out, in); err != nil {
		out.Release()
		return nil, err
	}
	out.PixelFormat, out.Interlaced = link.PixelFormat, interlaced
	return out, nil
}

// AcceptsAllSizes tells the graph that the size and the format of the frames can change.
func (s *scaler) AcceptsAllSizes() {}

// scale changes the size of one input. The size can come from a second input.
type scale struct {
	*scaler
	avfilter.Synchronizer
	syncOptions avfilter.SyncOptions
	started     bool
}

// newScale makes the filter scale.
func newScale(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	s, err := newScaler(c, o, 0)
	if err != nil {
		return nil, err
	}
	if s.UsesReference {
		c.SetInputs([]avfilter.Pad{avfilter.VideoPads[0], referencePad})
	}
	return &scale{scaler: s, syncOptions: avfilter.ParseSyncOptions(o)}, nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (s *scale) ConfigureOutput(out *avfilter.Link) error {
	if err := s.scaler.ConfigureOutput(out); err != nil {
		return err
	}
	inputs := []avfilter.SyncInput{{Level: 1, Before: avfilter.ExtensionStop, After: avfilter.ExtensionStop}}
	if s.UsesReference {
		inputs = append(inputs, avfilter.SyncInput{Before: avfilter.ExtensionNone, After: avfilter.ExtensionInfinity})
	}
	return s.Start(s.context, s.syncOptions, s.makeFrame, inputs...)
}

// makeFrame sends one frame to the output.
func (s *scale) makeFrame() error {
	frame := s.Take(0)
	out := s.context.Outputs[0]
	if s.UsesReference {
		if err := s.examine(s.Current(1)); err != nil {
			frame.Release()
			return err
		}
	}
	pts := avutil.RescaleTime(s.PTS, s.TimeBase, out.TimeBase)
	result, err := s.convert(frame)
	if err != nil {
		return err
	}
	result.PTS = pts
	return out.Push(result)
}

// examine gets the size of the reference.
//
// Parameters:
//   - frame: the frame of the second input, or nil.
func (s *scale) examine(frame *avutil.Frame) error {
	if frame == nil {
		return nil
	}
	link := s.context.Inputs[1]
	if scaling.Changed(link, frame) {
		scaling.Update(link, frame)
		if err := s.scaler.ConfigureOutput(s.context.Outputs[0]); err != nil {
			return err
		}
	}
	if s.EachFrame {
		s.SetFrame(link, frame, "ref_")
	}
	return nil
}

// scaleToReference changes the size of its first input to agree with its second input. It also sends the second input
// to its second output.
type scaleToReference struct{ *scaler }

// newScaleToReference makes the filter scale2ref.
func newScaleToReference(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	s, err := newScaler(c, o, 1)
	return scaleToReference{s}, err
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (s scaleToReference) ConfigureOutput(out *avfilter.Link) error {
	if out == s.context.Outputs[0] {
		return s.scaler.ConfigureOutput(out)
	}
	in := s.context.Inputs[1]
	out.Width, out.Height, out.SampleAspect = in.Width, in.Height, in.SampleAspect
	out.TimeBase, out.FrameRate = in.TimeBase, in.FrameRate
	out.Color.Space, out.Color.Range = in.Color.Space, in.Color.Range
	return nil
}

// RequestFrame implements [avfilter.Requester].
func (s scaleToReference) RequestFrame(out *avfilter.Link) error {
	if out == s.context.Outputs[0] {
		return s.context.Inputs[0].RequestFrame()
	}
	return s.context.Inputs[1].RequestFrame()
}

// FilterFrame implements [avfilter.FrameFilter].
func (s scaleToReference) FilterFrame(in *avfilter.Link, frame *avutil.Frame) error {
	if in == s.context.Inputs[0] {
		result, err := s.convert(frame)
		if err != nil {
			return err
		}
		return s.context.Outputs[0].Push(result)
	}
	out := s.context.Outputs[1]
	if scaling.Changed(in, frame) {
		scaling.Update(in, frame)
		if err := s.ConfigureOutput(out); err != nil {
			return err
		}
	}
	if s.EachFrame {
		s.SetFrame(in, frame, "")
	}
	return out.Push(frame)
}
