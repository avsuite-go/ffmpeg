// The declarations of the assembly code
// Copyright (C) 2003-2025 x264 project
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

// Ported to Go from common/x86/pixel-a.asm and common/x86/mc-a.asm in x264 core 165, commit b35605ac.

//go:build !purego

package pixelasm

// The parameters of a function for a comparison are the two blocks, the distances between their rows, and the number of rows. The
// functions do not examine the sizes. The number of rows is a multiple of 4, if the comment does not give a different number.

// SAD16 returns the sum of the absolute differences for 16 columns.
//
//go:noescape
func SAD16(a *uint8, strideA int, b *uint8, strideB, height int) int

// SAD8 returns the same for 8 columns.
//
//go:noescape
func SAD8(a *uint8, strideA int, b *uint8, strideB, height int) int

// SAD4 returns the same for 4 columns.
//
//go:noescape
func SAD4(a *uint8, strideA int, b *uint8, strideB, height int) int

// SAD32 returns the same for 32 columns.
//
//go:noescape
func SAD32(a *uint8, strideA int, b *uint8, strideB, height int) int

// SAD64 returns the same for 64 columns.
//
//go:noescape
func SAD64(a *uint8, strideA int, b *uint8, strideB, height int) int

// SADMany16 writes the sum of the absolute differences for 16 columns, for each position in a picture.
//
// Parameters:
//   - source, strideS: The block of the source and the distance between its rows.
//   - pix, stride, height: The picture, the distance between its rows, and the number of rows in a block.
//   - places, results: The positions in the picture, and the output. They have a number for each position.
//   - count: The number of positions.
//
//go:noescape
func SADMany16(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)

// SADMany8 does the same for 8 columns.
//
//go:noescape
func SADMany8(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)

// SADMany32 does the same for 32 columns.
//
//go:noescape
func SADMany32(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)

// SADMany64 does the same for 64 columns.
//
//go:noescape
func SADMany64(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)

// SSD16 returns the sum of the squared differences for 16 columns.
//
//go:noescape
func SSD16(a *uint8, strideA int, b *uint8, strideB, height int) int

// SSD8 returns the same for 8 columns.
//
//go:noescape
func SSD8(a *uint8, strideA int, b *uint8, strideB, height int) int

// SSD4 returns the same for 4 columns.
//
//go:noescape
func SSD4(a *uint8, strideA int, b *uint8, strideB, height int) int

// SATD16 returns the sum of the absolute differences after the transform of 4x4 pixels, for 16 columns.
//
//go:noescape
func SATD16(a *uint8, strideA int, b *uint8, strideB, height int) int

// SATD8 returns the same for 8 columns and a multiple of 8 rows.
//
//go:noescape
func SATD8(a *uint8, strideA int, b *uint8, strideB, height int) int

// SATD4 returns the same for 4 columns and a multiple of 8 rows.
//
//go:noescape
func SATD4(a *uint8, strideA int, b *uint8, strideB, height int) int

// SATD8x4 returns the same for 8 columns and 4 rows.
//
//go:noescape
func SATD8x4(a *uint8, strideA int, b *uint8, strideB, height int) int

// SATD4x4 returns the same for 4 columns and 4 rows.
//
//go:noescape
func SATD4x4(a *uint8, strideA int, b *uint8, strideB, height int) int

// SA8D16 returns the sum after the transform of 8x8 pixels, for 16 columns and a multiple of 8 rows. The function does not divide it.
//
//go:noescape
func SA8D16(a *uint8, strideA int, b *uint8, strideB, height int) int

// SA8D8 returns the same for 8 columns.
//
//go:noescape
func SA8D8(a *uint8, strideA int, b *uint8, strideB, height int) int

// EnergyChange8 returns the sum of the differences between the energy of the details in two blocks, for each 8x8 pixels. The energy is
// the sum after the transform without the part for the mean value, as x265 calculates it.
//
// Parameters:
//   - a, strideA, b, strideB: The blocks and the distances between their rows.
//   - size: The size of the blocks, a multiple of 8.
//
//go:noescape
func EnergyChange8(a *uint8, strideA int, b *uint8, strideB, size int) int

// EnergyChange4 returns the same for a block of 4x4 pixels.
//
//go:noescape
func EnergyChange4(a *uint8, strideA int, b *uint8, strideB int) int

// Mean writes the mean of two blocks with 16, 8 or 4 columns. The number of rows can be odd.
//
// Parameters:
//   - dst, strideD: The output and the distance between its rows.
//   - a, strideA, b, strideB: The blocks and the distances between their rows.
//   - width, height: The size of the blocks.
//
//go:noescape
func Mean(dst *uint8, strideD int, a *uint8, strideA int, b *uint8, strideB, width, height int)

// The parameters of the functions for a mean value are the source, the two blocks, the distance between the rows of the two blocks, and
// the number of rows. The distance between the rows of the source is 16.

// SADMean16 returns the sum of the absolute differences between the source and the mean of two blocks, for 16 columns.
//
//go:noescape
func SADMean16(source, a, b *uint8, stride, height int) int

// SADMean8 returns the same for 8 columns.
//
//go:noescape
func SADMean8(source, a, b *uint8, stride, height int) int

// SATDMean16 returns the same after the transform of 4x4 pixels, for 16 columns.
//
//go:noescape
func SATDMean16(source, a, b *uint8, stride, height int) int

// SATDMean8 returns the same after the transform for 8 columns and a multiple of 8 rows.
//
//go:noescape
func SATDMean8(source, a, b *uint8, stride, height int) int

// SATDModes4 compares the nine predictions of a 4x4 block in H.264 with the source.
//
// Parameters:
//   - source: the source. The distance between its rows is 16.
//   - p: the corner of the block in the decoded picture. The distance between its rows is 32.
//   - orders: the positions of the samples for each mode. The variable modeOrders of the package x264 describes them.
//   - results: gets the result of each mode. The function also writes the three numbers after them.
//
//go:noescape
func SATDModes4(source, p *uint8, orders *[9][2][32]uint8, results *[12]uint32)
