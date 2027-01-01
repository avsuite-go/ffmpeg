// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Package all registers all components that the command with the GPL parts has and that are not in the core module. The licence of a
// program that imports it is the GPL, version 2 or later.
package all

import (
	_ "github.com/avsuite-go/ffmpeg/gpl/adpcm"
	_ "github.com/avsuite-go/ffmpeg/gpl/ahx"
	_ "github.com/avsuite-go/ffmpeg/gpl/picture"
	_ "github.com/avsuite-go/ffmpeg/gpl/sid"
	_ "github.com/avsuite-go/ffmpeg/gpu/nvidia/cudafilter"
	_ "github.com/avsuite-go/ffmpeg/gpu/nvidia/cuvid"
	_ "github.com/avsuite-go/ffmpeg/gpu/nvidia/nvenc"
	_ "github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkancodec"
	_ "github.com/avsuite-go/ffmpeg/gpu/vulkan/vulkanfilter"
	_ "github.com/avsuite-go/ffmpeg/x264/libx264"
	_ "github.com/avsuite-go/ffmpeg/x265/libx265"
)
