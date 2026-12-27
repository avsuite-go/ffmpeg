// The colors of filters that scale on a device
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

package scaling

import (
	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// NegotiateDevice sets the formats of a filter that scales frames in the memory of a device. The pixel format in the device is
// not known at this time. Thus the two sides can have different colors, and the filter must find a change that is not possible
// when it gets its configuration.
//
// Parameters:
//   - c: the filter.
//   - device: the format of the frames in the device.
//   - format: the pixel format of the output, or PixelNone for the format of the input.
//   - space, colorRange: the colors of the output, or the values for unknown colors.
func NegotiateDevice(c *avfilter.Context, device, format avutil.PixelFormat, space avutil.ColorSpace, colorRange avutil.ColorRange) {
	isRGB := format.Descriptor().Flags&avutil.PixelRGB != 0
	in, out := avfilter.AnyVideo(), avfilter.AnyVideo()
	in.PixelFormats = avfilter.NewList(device)
	out.PixelFormats = in.PixelFormats
	switch {
	case format == avutil.PixelNone:
		out.Locations = in.Locations
	case isRGB:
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
	if !isRGB {
		if space != avutil.SpaceUnspecified {
			out.Spaces = avfilter.NewList(space)
		}
		if colorRange != avutil.RangeUnknown {
			out.Ranges = avfilter.NewList(colorRange)
		}
	}
	c.Inputs[0].To, c.Outputs[0].From = in, out
}
