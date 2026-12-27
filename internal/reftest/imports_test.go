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

package reftest

import (
	"testing"

	"github.com/avsuite-go/kernels/base/kerneltest"
)

// TestImports checks that each package with vectors imports simd/archsimd. Without this import, its vector code is much slower.
func TestImports(t *testing.T) { kerneltest.CheckImports(t, "../..") }
