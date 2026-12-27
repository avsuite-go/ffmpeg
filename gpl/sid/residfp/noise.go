// Small random values that hide the steps of the tables
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from FilterModelConfig.h in libresidfp 1.1.0.

package residfp

const noiseLength = 1024 // The number of values in the table with noise. It is a power of 2.

// dither has random values from 0 to 1. It gives the same values as the default random generator of the GNU C++ library.
var dither = func() (table [noiseLength]float64) {
	const multiplier, modulus = 16807, 1<<31 - 1
	state := uint64(1)
	next := func() float64 {
		state = state * multiplier % modulus
		return float64(state - 1)
	}
	for i := range table {
		low := next()
		table[i] = (low + float64(next()*(modulus-1))) / float64((modulus-1)*(modulus-1))
	}
	return table
}()
