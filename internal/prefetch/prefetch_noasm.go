// Requests to load samples: processors without assembly code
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

//go:build purego || !(amd64 || arm64)

package prefetch

import "unsafe"

// isUsed tells if the package has code for the processor.
const isUsed = false

// load does nothing.
func load(unsafe.Pointer, int, int) {}
