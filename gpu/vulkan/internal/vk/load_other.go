// Vulkan on systems without access to the driver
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

//go:build !(windows && amd64)

package vk

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Load finds the Vulkan driver. A Go program without cgo cannot load a library on this system.
func Load() (*Table, error) {
	return nil, fmt.Errorf("this program can use Vulkan only on Windows with a 64-bit x86 processor: %w", avutil.ErrUnsupported)
}

// invoke is not possible, because there is no table.
func invoke(uintptr, ...uintptr) uintptr { panic("vk: no driver") }
