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

// Package browser connects the port to the video codecs of a web browser, through the interface WebCodecs, and to
// its graphics card, through the interface WebGPU. The browser usually decodes and encodes video with the hardware of the computer.
//
// A program for GOOS=js imports the package for its effects:
//
//	import _ "github.com/avsuite-go/ffmpeg/gpu/browser"
//
// This adds the type of device "webcodecs", the decoders that use it, the encoders "h264_webcodecs", "hevc_webcodecs",
// "vp9_webcodecs" and "av1_webcodecs", and the filters "scale_webgpu" and "gblur_webgpu". On other systems, the package has no effect.
package browser
