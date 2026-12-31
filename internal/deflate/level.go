// The compression level of an encoder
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

package deflate

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// ReadLevel reads the option "compression_level". FFmpeg accepts all numbers and uses the nearest correct level.
//
// Parameters:
//   - o: the options of the encoder.
//
// The first result is the correct value of the option, which is -1 if the encoder selects the level. The second result is the level
// for [NewWriter].
func ReadLevel(o *avutil.Options) (option, level int) {
	option = o.Int("compression_level", -1, math.MinInt32, math.MaxInt32)
	if option == -1 {
		return option, Usual
	}
	option = min(max(option, 0), 9)
	return option, option
}
