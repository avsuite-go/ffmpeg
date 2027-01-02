// The description of the package
// Copyright (C) 2003-2025 x264 project
//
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

// Package pixelasm has the assembly code for the comparison of blocks of pixels with 8 bits. The encoders for H.264 and H.265 use it.
//
// The functions are only available on amd64, and only without the build tag purego. They need a processor with AVX2. They do not examine
// their parameters, thus the caller must make sure that the blocks are in the memory.
package pixelasm
