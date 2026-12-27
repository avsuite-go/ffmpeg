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

// Ported to Go from libavfilter/vf_hwupload_cuda.c in FFmpeg 9.1.

// Package cudafilter adds filters that operate on frames in the memory of an NVIDIA graphics card.
package cudafilter

import (
	"math"
	"strconv"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avfilter/flow"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
)

func init() {
	for _, d := range []avfilter.Descriptor{
		{
			Name: "hwupload_cuda", Description: "Upload a system memory frame to a CUDA device.",
			Options: []string{"device", "output_format"}, New: newUpload,
		},
		{
			Name: "scale_cuda", Description: "GPU accelerated video resizer",
			Options: []string{"w", "h", "interp_algo", "format", "passthrough", "use_filters", "param", "force_original_aspect_ratio",
				"force_divisible_by", "reset_sar", "out_range", "out_color_matrix"},
			New: newScale,
		},
	} {
		d.Inputs, d.Outputs, d.Hardware = avfilter.VideoPads, avfilter.VideoPads, true
		avfilter.Register(&d)
	}
}

// uploadFormats has the formats that the filter hwupload_cuda accepts.
var uploadFormats = []avutil.PixelFormat{
	avutil.PixelFormatNV12, avutil.PixelFormatYUV420P, avutil.PixelFormatYUVA420P, avutil.PixelFormatNV16, avutil.PixelFormatYUV422P,
	avutil.PixelFormatYUV444P, avutil.PixelFormatP010LE, avutil.PixelFormatP016LE, avutil.PixelFormatP210LE, avutil.PixelFormatP212LE,
	avutil.PixelFormatP216LE, avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE,
	avutil.PixelFormatYUV444P16LE, avutil.PixelFormatYUV444P10MSBLE, avutil.PixelFormatYUV444P12MSBLE, avutil.PixelFormatNV24,
	avutil.PixelFormatP410LE, avutil.PixelFormatP412LE, avutil.PixelFormatP416LE, avutil.PixelFormatBGR0, avutil.PixelFormatRGB0,
	avutil.PixelFormatBGRA, avutil.PixelFormatRGBA,
}

// newUpload makes the filter hwupload_cuda. It opens its own connection to the card.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newUpload(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	index := o.Int("device", 0, 0, math.MaxInt32)
	avutil.Choice(o, "output_format", 0, map[string]int{"cuda": 0})
	kind, err := avutil.DeviceTypeByName(cuda.TypeName)
	if err != nil {
		return nil, err
	}
	device, err := kind.OpenDevice(strconv.Itoa(index), nil)
	if err != nil {
		return nil, err
	}
	return flow.NewUploader(c, device, uploadFormats), nil
}
