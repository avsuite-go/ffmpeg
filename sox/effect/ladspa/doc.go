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
// Package ladspa has the effect "ladspa", which uses plugins in the LADSPA format. These are libraries of other projects in
// machine code.
//
// The usual build has only a message in the place of this effect, because plugins need cgo. To build a program with the
// effect, use CGO_ENABLED=1 and the build tag "ffplugins". The effect operates on Unix systems.
package ladspa

import "github.com/avsuite-go/ffmpeg/sox/effect"

func init() {
	effect.Register(&effect.Descriptor{Name: "ladspa", Usage: "[-l] [-r] module [plugin] {argument}", Gain: true, New: newLADSPA})
}
