// The x264 encoder: programs without vector code for the transforms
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

//go:build !(goexperiment.simd && (amd64 || arm64 || wasm))

package x264

// hasVectors is false, thus the program does not use the functions below.
const hasVectors = false

// The functions of transform_vector.go have no version in this program.
func transform4Vector(dst *block4, source, output []uint8)                      {}
func transform8Vector(dst *block8, source, output []uint8)                      {}
func addInverse4Vector(output []uint8, src *block4)                             {}
func addInverse8Vector(output []uint8, src *block8)                             {}
func quantizeVector(d []int32, factors, bias []uint32) bool                     { return false }
func dequantizeVector(d, factors []int32, shift int)                            {}
func filterLineVector(line, two, three *borderLine[uint8])                      {}
func planeVector(dst []uint8, width, height, start, stepX, stepY int)           {}
func stepLinesVector(steps *[32]uint8, two, three *borderLine[uint8], mode int) {}
func interleaveVector(dst, a, b []uint8) int                                    { return 0 }
func separateVector(a, b, src []uint8) int                                      { return 0 }
