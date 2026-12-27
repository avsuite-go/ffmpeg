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

package driver

import (
	"testing"
	"unsafe"
)

// TestLayouts compares the structures with the sizes and the offsets that a C compiler gives for the headers of the driver.
func TestLayouts(t *testing.T) {
	var (
		format     VideoFormat
		parser     parserSettings
		settings   DecoderSettings
		limits     Capabilities
		processing Processing
		picture    Picture
		source     packet
	)
	for _, test := range []struct {
		name      string
		got, want uintptr
	}{
		{"Copy", unsafe.Sizeof(Copy{}), 128},
		{"VideoFormat", unsafe.Sizeof(format), 64},
		{"VideoFormat.Display", unsafe.Offsetof(format.Display), 24},
		{"VideoFormat.Signal", unsafe.Offsetof(format.Signal), 56},
		{"VideoFormat.headerSize", unsafe.Offsetof(format.headerSize), 60},
		{"extendedFormat", unsafe.Sizeof(extendedFormat{}), 1088},
		{"parserSettings", unsafe.Sizeof(parser), 136},
		{"parserSettings.user", unsafe.Offsetof(parser.user), 40},
		{"parserSettings.format", unsafe.Offsetof(parser.format), 128},
		{"packet", unsafe.Sizeof(source), 24},
		{"packet.time", unsafe.Offsetof(source.time), 16},
		{"Shown", unsafe.Sizeof(Shown{}), 24},
		{"Capabilities", unsafe.Sizeof(limits), 88},
		{"Capabilities.MaxWidth", unsafe.Offsetof(limits.MaxWidth), 28},
		{"Capabilities.MinWidth", unsafe.Offsetof(limits.MinWidth), 40},
		{"DecoderSettings", unsafe.Sizeof(settings), 112},
		{"DecoderSettings.Display", unsafe.Offsetof(settings.Display), 44},
		{"DecoderSettings.Layout", unsafe.Offsetof(settings.Layout), 52},
		{"DecoderSettings.lock", unsafe.Offsetof(settings.lock), 72},
		{"DecoderSettings.Target", unsafe.Offsetof(settings.Target), 80},
		{"Processing", unsafe.Sizeof(processing), 264},
		{"Processing.stream", unsafe.Offsetof(processing.stream), 56},
		{"Processing.histogram", unsafe.Offsetof(processing.histogram), 248},
		{"Picture.Index", unsafe.Offsetof(picture.Index), 8},
		{"Picture.Intra", unsafe.Offsetof(picture.Intra), 60},
	} {
		if test.got != test.want {
			t.Errorf("%s: %d instead of %d", test.name, test.got, test.want)
		}
	}
}
