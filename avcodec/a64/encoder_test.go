// Tests of the Commodore 64 encoders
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

package a64

import (
	"hash/crc32"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestEncoders compares the packets with the checksums. A packet has some pictures. Thus, there are fewer packets than pictures.
func TestEncoders(t *testing.T) {
	for _, c := range []struct {
		name, options string
		packets       int
		want          uint32
	}{
		{"a64multi", "", 2, 0x4e7c9cdd},
		{"a64multi", "-q 2", 3, 0xdf344d16},
		{"a64multi5", "", 2, 0x11b2f78d},
		{"a64multi5", "-q 1", 5, 0xe36e244d},
	} {
		t.Run(c.name+c.options, func(t *testing.T) {
			packets, _ := codectest.EncodeVideo(t, c.name, c.options, codectest.Pictures(avutil.PixelFormatGRAY8, 320, 200, 5))
			sum := uint32(0)
			for i := range packets {
				sum = crc32.Update(sum, crc32.IEEETable, packets[i].Data)
			}
			if len(packets) != c.packets || sum != c.want {
				t.Errorf("got %d packets with the checksum %08x, want %d packets with %08x", len(packets), sum, c.packets, c.want)
			}
		})
	}
}

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
a64multi gray 1x1 = 0
a64multi5 gray 1x1 = 0`)
}
