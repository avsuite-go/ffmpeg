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

package wma

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `wmav1 2 44100 20000 format=fltp = 2048 743 0 128000 2048 10 7430 cb1fb501a63bc4fb
wmav1 1 16000 20000 b=32000 format=fltp = 512 128 0 32000 512 40 5120 0910093f72690aad
wmav2 2 48000 20000 format=fltp = 2048 682 0 128000 2048 10 6820 b829af9c45b1de09
wmav2 2 44100 20000 b=48000 format=fltp = 2048 278 0 48000 2048 10 2780 5df343fac8abc7a2
wmav2 1 22050 20000 b=24000 format=fltp = 1024 139 0 24000 1024 20 2780 d02e710838314370`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
