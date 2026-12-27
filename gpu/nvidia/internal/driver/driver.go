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

// Package driver calls the libraries of the NVIDIA graphics driver without cgo.
//
// The libraries are a part of the driver, and the program loads them when it opens a device. Thus a program with this
// package also starts on a computer without an NVIDIA card. The interfaces [CUDA], [Compute], [Video] and [Encoding] contain only the
// functions that the port uses, so that a test can replace the driver.
//
// The layouts of the structures are from the nv-codec-headers of FFmpeg, version 13.1.
package driver

import (
	"fmt"
	"sync"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Libraries contains the open libraries of the driver.
type Libraries struct {
	CUDA    CUDA
	Compute Compute
	Video   Video

	// Encoding opens the library for the encoder. A driver without it can still decode.
	Encoding func() (Encoding, error)
}

// Load opens the libraries at the first call. Later calls return the same result. A test can replace the function.
var Load = sync.OnceValues(open)

// errNoDriver is the error for a computer without a usable driver.
var errNoDriver = fmt.Errorf("the NVIDIA driver is not available: %w", avutil.ErrUnsupported)

// Status is the result of a function in the driver. Zero means that there is no error.
type Status uint32

// Error is an error from the driver.
type Error struct {
	Function    string // The name of the function in the library.
	Status      Status
	Description string // The text from the driver, or empty.
}

// Error implements the interface error.
func (e *Error) Error() string {
	text := fmt.Sprintf("%s failed with the code %d", e.Function, e.Status)
	if e.Description != "" {
		text += ": " + e.Description
	}
	return text
}
