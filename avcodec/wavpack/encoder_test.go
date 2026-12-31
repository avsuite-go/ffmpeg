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

package wavpack

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `wavpack 2 44100 30000 format=s16p = 22050 0 0 128000 0 2 29070 8ae779b8cc26cb6b
wavpack 1 48000 30000 format=s16p compression_level=1 = 48000 0 0 128000 0 1 18624 eabada8f232f3e96
wavpack 2 48000 30000 format=s16p compression_level=2 = 24000 0 0 128000 0 2 22230 72528ce4c9dd8efe
wavpack 2 48000 9000 format=s16p compression_level=8 = 24000 0 0 128000 0 1 5440 b65631aef2d83b67
wavpack 1 48000 9000 format=s16p compression_level=5 = 48000 0 0 128000 0 1 4146 592e65128ab24eec
wavpack 2 48000 30000 format=s32p raw=24 joint_stereo=0 compression_level=1 = 24000 0 0 128000 0 2 92432 e77154ba60111307
wavpack 5 48000 30000 format=s32p raw=32 = 24000 0 0 128000 0 2 342344 84c3e3bbc815096b
wavpack 2 48000 30000 format=fltp = 24000 0 0 128000 0 2 24458 a40dae7e20fbaef9
wavpack 2 7000 30000 format=s16p joint_stereo=1 optimize_mono=1 = 28000 0 0 128000 0 2 70598 6c4b5ccb64c398ce`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// TestLossless makes sure that the samples do not change.
func TestLossless(t *testing.T) { codectest.CheckLosslessList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
