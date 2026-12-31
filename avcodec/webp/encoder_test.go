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

package webp

import (
	"hash/crc32"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the encoder, its options and the checksums of the packets. Refer to [codectest.CheckVideoEncoders].
const encoders = `
libwebp yuv420p 354x202 = 96badbca
libwebp yuv420p 101x67 -q 30 -compression_level 6 = 1d22a17f
libwebp yuva420p 101x67 -q 90 -compression_level 0 = 13ed6e0f
libwebp bgra 101x67 -preset photo = 9248c95d
libwebp bgra 101x67 -preset text -q 40 = 2c36af33
libwebp bgra 101x67 -lossless 1 = 1a2964af
libwebp yuva420p 101x67 -lossless 1 -compression_level 2 = 6cb1582a
libwebp yuv420p 101x67 -cr_threshold 5000 -cr_size 8 = c2990e1b
libwebp yuv420p 101x67 -cr_threshold 50 -cr_size 30 -lossless 1 = fab5e2c7
`

// TestEncoders compares the packets with the checksums and with the C version.
func TestEncoders(t *testing.T) { codectest.CheckVideoEncoders(t, encoders, 3) }

// BenchmarkEncoders measures the speed.
func BenchmarkEncoders(b *testing.B) {
	codectest.BenchmarkVideoEncoders(b, `
libwebp yuv420p 1x1 = 0
libwebp yuv420p 1x1 -compression_level 0 = 0
libwebp bgra 1x1 -lossless 1 = 0`)
}

// TestAnimationEncoder makes sure that all frames are in one packet, and compares the packet with a checksum. The comparison with
// the C version is in the package internal/ffmpeg.
func TestAnimationEncoder(t *testing.T) {
	for options, want := range map[string]uint32{
		"": 0x41d481bf, "-lossless 1": 0x42308395, "-cr_threshold 5000 -cr_size 8": 0xa328e13a,
	} {
		frames := codectest.Pictures(avutil.PixelFormatYUV420P, 101, 67, 4)
		packets, _ := codectest.EncodeVideo(t, "libwebp_anim", options, frames)
		if len(packets) != 1 {
			t.Fatalf("%s: got %d packets", options, len(packets))
		}
		if got := crc32.ChecksumIEEE(packets[0].Data); got != want {
			t.Errorf("%s: the checksum is %08x, not %08x", options, got, want)
		}
	}
}
