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

package tta

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `tta 1 44100 30000 format=s16 = 46080 0 0 128000 0 1 16735 14b0e60704220fd0
tta 2 48000 30000 format=s16 = 50155 0 0 128000 0 1 20139 12aa350f5d7d1c45
tta 2 48000 30000 format=u8 = 50155 0 0 128000 0 1 11114 e8c7df6ed905f83b
tta 6 48000 20000 format=s32 raw=24 = 50155 0 0 128000 0 1 173520 2d4c05137e12d2f8`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
