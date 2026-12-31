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

package discpcm

import (
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// encoders has the options and the results of the encoders. Refer to [codectest.CheckEncodeList].
const encoders = `pcm_bluray 1 48000 5000 format=s16 = 240 0 16 128000 0 21 20244 14a465ed4330f5a0
pcm_bluray 6 48000 5000 format=s32 raw=24 layout=5.1(side) = 360 0 24 128000 0 14 90776 1ec8f0f03d330452
pcm_bluray 8 96000 5000 format=s16 = 240 0 16 128000 0 21 80724 c57de9bf9db2b30e
pcm_dvd 2 48000 5000 format=s16 = 502 4 16 1536000 0 10 20030 615a6109a49383e3
pcm_dvd 2 96000 5000 format=s32 raw=24 = 168 6 24 4608000 0 30 30090 70e55b7ce8a83df0
s302m 2 48000 5000 format=s16 strict=-2 = 0 0 0 1920000 0 1 25004 49e7aeba22379b9f
s302m 8 48000 1000 format=s32 raw=24 strict=-2 = 0 0 0 10752000 0 1 28004 2a5ad84115d312d9`

// TestEncoders compares the packets with their checksums.
func TestEncoders(t *testing.T) { codectest.CheckEncodeList(t, encoders) }

// TestLossless makes sure that the samples do not change.
func TestLossless(t *testing.T) { codectest.CheckLosslessList(t, encoders) }

// BenchmarkEncoders measures the speed of each line of the list.
func BenchmarkEncoders(b *testing.B) { codectest.BenchmarkEncoders(b, encoders) }
