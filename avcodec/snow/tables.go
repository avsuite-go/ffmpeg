// The tables of Snow
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
// Copyright (C) 2006 Robert Edele <yartrebo@earthlink.net>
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

// Ported to Go from libavcodec/snowdata.h in FFmpeg 9.1.

package snow

import "sync"

// scales has the factors for the coefficients. Each step increases the factor by 2^(1/32). The first factor is 128.
var scales = [32]int32{
	128, 131, 134, 137, 140, 143, 146, 149, 152, 156, 159, 162, 166, 170, 173, 177, 181, 185, 189, 193, 197, 202, 206, 211, 215, 220, 225,
	230, 235, 240, 245, 251,
}

// overlapSizes is the number of tables in [overlaps].
const overlapSizes = 4

// overlaps returns the weights of the pixels for blocks that overlap. The tables are squares for the sizes 32, 16, 8 and 4, which are
// two times the size of a block. The weight decreases with the distance to the middle. At each position, the sum of the weights of the
// four blocks is 256.
var overlaps = sync.OnceValue(func() (tables [overlapSizes][]uint8) {
	for i := range tables {
		size := 32 >> i
		weight := func(at int) int { return 2*min(at, size-1-at) + 1 }
		tables[i] = make([]uint8, size*size+lanes)
		for y := range size {
			for x := range size {
				tables[i][y*size+x] = uint8((weight(x)*weight(y)*128/(size*size) + 1) / 2)
			}
		}
	}
	return tables
})
