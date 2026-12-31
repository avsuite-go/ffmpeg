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

package sbc

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `sbc 1 44100 20000 = 128 0 0 128000 0 156 7176 07df26e96b572afb
sbc 2 48000 20000 b=320000 = 128 0 0 320000 0 156 16536 9ca58ab7e2ebb28a
sbc 2 32000 20000 sbc_delay=0.005 = 64 0 0 128000 0 312 9984 98730888747c81fc
sbc 1 16000 20000 msbc=1 = 120 0 0 128000 0 166 9462 2526672d09db746c`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
