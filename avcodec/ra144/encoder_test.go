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

package ra144

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `real_144 1 8000 16000 = 160 0 0 8000 160 101 2020 2a27a29090579142`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
