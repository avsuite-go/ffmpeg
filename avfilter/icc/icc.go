// Copyright (c) 2022 Niklas Haas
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

// Ported to Go from libavfilter/vf_iccdetect.c and vf_iccgen.c in FFmpeg 9.1.

// Package icc has the filters for the color profiles of the International Color Consortium in the frames.
package icc

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/colorprofile"
)

func init() {
	register("iccdetect", "Detect and parse ICC profiles.", []string{"force"},
		func(f filter, o *avutil.Options) avfilter.Filter {
			return &detector{filter: f, isForced: o.Bool("force", true)}
		})
	register("iccgen", "Generate and attach ICC profiles.", []string{"color_primaries", "color_trc", "force"},
		func(f filter, o *avutil.Options) avfilter.Filter {
			return &generator{
				filter: f, isForced: o.Bool("force", false),
				selected: colors{
					readColor(o, "color_primaries", avutil.ParseColorPrimaries, map[string]avutil.ColorPrimaries{"jedec-p22": avutil.PrimariesEBU3213}),
					readColor(o, "color_trc", avutil.ParseColorTransfer, nil),
				},
			}
		})
}

// register adds a filter that changes only the properties of the frames.
//
// Parameters:
//   - name, description: the name and its explanation.
//   - options: the names of the options.
//   - open: makes the filter from its common part.
func register(name, description string, options []string, open func(f filter, o *avutil.Options) avfilter.Filter) {
	avfilter.Register(&avfilter.Descriptor{
		Name: name, Description: description, Options: options, Inputs: avfilter.VideoPads, Outputs: avfilter.VideoPads,
		New: func(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
			e, err := colorprofile.NewEngine()
			return open(filter{c, e}, o), err
		},
	})
}

// readColor reads an option for a color property. The result is zero if the user does not select a value.
//
// Parameters:
//   - o: the options.
//   - name: the name of the option.
//   - parse: reads the usual names and the numbers of the values.
//   - names: more names.
func readColor[T ~int](o *avutil.Options, name string, parse func(s string) (T, error), names map[string]T) T {
	return avutil.Option(o, name, 0, func(s string) (T, error) {
		if s == "auto" || s == "0" {
			return 0, nil
		}
		if v, found := names[s]; found {
			return v, nil
		}
		return parse(s)
	})
}

// filter is the common part of the filters.
type filter struct {
	context *avfilter.Context
	engine  *colorprofile.Engine
}

// AcceptsAllSizes tells the link that the size of the frames can change.
func (f *filter) AcceptsAllSizes() {}

// push gives a frame to the next filter.
//
// Parameters:
//   - frame: the frame.
func (f *filter) push(frame *avutil.Frame) error { return f.context.Outputs[0].Push(frame) }

// colors is the part of a color space that a profile describes.
type colors struct {
	primaries avutil.ColorPrimaries
	transfer  avutil.ColorTransfer
}

// detector sets the color properties of the frames from their profiles.
type detector struct {
	filter
	isForced bool // Replace the properties that a frame has.

	// These are the last profile and its colors. Most videos have only one profile.
	profile string
	found   colors
}

// FilterFrame implements [avfilter.FrameFilter].
func (d *detector) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) (err error) {
	profile, hasProfile := avutil.FindFrameData[avcodec.FrameICCProfile](frame.SideData)
	if !hasProfile {
		return d.push(frame)
	}
	if profile.Data != d.profile {
		d.profile = ""
		if d.found.primaries, d.found.transfer, err = d.engine.Detect([]byte(profile.Data)); err != nil {
			return err
		}
		d.profile = profile.Data
	}
	c := &frame.Color
	if d.found.primaries != avutil.PrimariesUnspecified && (d.isForced || c.Primaries == avutil.PrimariesUnspecified) {
		c.Primaries = d.found.primaries
	}
	if d.found.transfer != avutil.TransferUnspecified && (d.isForced || c.Transfer == avutil.TransferUnspecified) {
		c.Transfer = d.found.transfer
	}
	return d.push(frame)
}

// generator adds a profile to the frames.
type generator struct {
	filter
	isForced bool   // Replace the profile that a frame has.
	selected colors // The values of the options, or zero for the colors of the frame.

	// These are the last profile and its colors.
	profile string
	made    colors
}

// FilterFrame implements [avfilter.FrameFilter].
func (g *generator) FilterFrame(_ *avfilter.Link, frame *avutil.Frame) error {
	if _, hasProfile := avutil.FindFrameData[avcodec.FrameICCProfile](frame.SideData); hasProfile && !g.isForced {
		return g.push(frame)
	}
	wanted := g.selected
	if wanted.primaries == 0 {
		wanted.primaries = frame.Color.Primaries
	}
	if wanted.primaries == avutil.PrimariesUnspecified {
		wanted.primaries = avutil.PrimariesBT709
	}
	if wanted.transfer == 0 {
		wanted.transfer = frame.Color.Transfer
	}
	if wanted.transfer == avutil.TransferUnspecified {
		wanted.transfer = usualTransfer(frame)
	}
	if g.profile == "" || g.made != wanted {
		data, err := g.engine.Generate(wanted.primaries, wanted.transfer)
		if err != nil {
			return err
		}
		g.profile, g.made = string(data), wanted
	}
	frame.SideData = avutil.SetFrameData(frame.SideData, avcodec.FrameICCProfile{Data: g.profile})
	return g.push(frame)
}

// usualTransfer returns the transfer function that most frames of this type have.
//
// Parameters:
//   - frame: the frame.
func usualTransfer(frame *avutil.Frame) avutil.ColorTransfer {
	descriptor := frame.PixelFormat.Descriptor()
	depth := descriptor.Component[0].Depth
	switch {
	case descriptor.Flags&avutil.PixelRGB != 0 || frame.Color.Range == avutil.RangeFull:
		return avutil.TransferIEC6196621
	case depth >= 12:
		return avutil.TransferBT202012
	case depth >= 10:
		return avutil.TransferBT202010
	}
	return avutil.TransferBT709
}
