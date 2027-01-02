// The x265 encoder without assembly code
// Copyright (C) 2013-2020 MulticoreWare, Inc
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

//go:build !amd64 || purego

package x265

import "unsafe"

// moveRows returns false, because the program has no assembly code.
func moveRows(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, width, height int) bool {
	return false
}

// fillRows returns false, because the program has no assembly code.
func fillRows(dst unsafe.Pointer, stride, width, height int, pattern uint64) bool { return false }

// countLevels returns false, because the program has no assembly code.
func countLevels(values []int16) (count int, ok bool) { return 0, false }

// findLevels returns false, because the program has no assembly code.
func findLevels(m *levelMap, order *coefficientOrder, levels []int16, count int) bool { return false }

// addAssembly does nothing, because the program has no assembly code.
func addAssembly() {}
