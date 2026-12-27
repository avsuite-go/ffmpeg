// Tables of the SpeedHQ codec
// Copyright 2017 Steinar H. Gunderson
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

// Ported to Go from libavcodec/speedhq.c in FFmpeg 9.1.

package mpegtables

// SpeedHQExtras has the coefficients that have a code in SpeedHQ, but not in the table of MPEG-2 for intra blocks. The first bit of
// these codes is the lowest one. The other codes are the same as in MPEG-2, but SpeedHQ writes the last bit first.
var SpeedHQExtras = [10]struct {
	Run, Level int
	Code       Code
}{
	{1, 19, Code{0x0300, 13}}, {1, 20, Code{0x1D00, 13}}, {2, 6, Code{0x0180, 12}},
	{2, 7, Code{0x0280, 12}}, {2, 8, Code{0x0C80, 12}}, {2, 9, Code{0x0080, 12}},
	{2, 10, Code{0x0B00, 13}}, {2, 11, Code{0x1300, 13}}, {3, 5, Code{0x0D80, 12}},
	{4, 4, Code{0x0B80, 12}},
}
