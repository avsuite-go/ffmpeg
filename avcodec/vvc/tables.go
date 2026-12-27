// Tables of VVC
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

// Ported to Go from libavcodec/vvc/data.c in FFmpeg 9.1.

package vvc

import (
	_ "embed"
	"unsafe"
)

// constantTables has the large tables of the standard. All elements have one byte, thus the file has the same layout.
type constantTables struct {
	luma         [7][16][8]int8     // The interpolation filters for luma. The last index is the sample.
	chroma       [3][32][4]int8     // The interpolation filters for chroma.
	secondary8   [4][2][16][48]int8 // The secondary transforms of the blocks of 8x8 coefficients.
	secondary4   [4][2][16][16]int8 // The same for 4x4 coefficients.
	matrix4      [16][16 * 4]uint8  // The matrices of the intra prediction: 16 samples, 4 factors.
	matrix8      [8][16 * 8]uint8
	matrix16     [6][64 * 7]uint8
	fixedFilters [64][lumaCoefficients]int8 // The adaptive filters that are not in the stream.
	fixedClasses [16][lumaClasses]uint8     // The filter for each class in each of the 16 sets.
}

// constantFile contains [constantTables].
//
//go:embed tables.bin
var constantFile string

// constants has the tables.
var constants = (*constantTables)(unsafe.Pointer(unsafe.StringData(constantFile)))

// This makes sure that the file has the correct size.
var _ = constantFile[unsafe.Sizeof(constantTables{})-1]
