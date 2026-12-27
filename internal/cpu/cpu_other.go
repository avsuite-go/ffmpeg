// properties of the processors that are not amd64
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

//go:build !amd64

package cpu

import "runtime"

// HasAssembly tells if the processor has the instructions of all assembly code in this project. All arm64 processors have them.
func HasAssembly() bool { return runtime.GOARCH == "arm64" }
