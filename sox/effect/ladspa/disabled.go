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
//go:build !(cgo && ffplugins && unix)

package ladspa

import (
	"errors"
	"runtime"

	"github.com/avsuite-go/ffmpeg/sox/effect"
)

// newLADSPA tells the user how to get the effect.
//
// Parameters: the function ignores the arguments of the effect.
func newLADSPA([]string) (effect.Effect, error) {
	switch runtime.GOOS {
	case "windows", "plan9", "js", "wasip1":
		return nil, errors.New("this effect does not operate on " + runtime.GOOS)
	}
	return nil, errors.New("this program does not contain the support for plugins. " +
		"Build it with CGO_ENABLED=1 and the build tag ffplugins")
}
