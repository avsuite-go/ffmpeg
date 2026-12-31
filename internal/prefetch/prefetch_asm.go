// Requests to load samples: declaration of the assembly code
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

//go:build !purego && (amd64 || arm64)

package prefetch

import "unsafe"

// isUsed tells if the package has code for the processor.
const isUsed = true

// load asks for the data at some positions.
//
// Parameters:
//   - at: the first position.
//   - stride: the distance between two positions in bytes.
//   - count: the number of positions. It is not zero.
//
//go:noescape
func load(at unsafe.Pointer, stride, count int)
