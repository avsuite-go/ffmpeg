// Levels of AV1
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
// Ported to Go from libavcodec/av1_levels.c in FFmpeg 9.1.

package av1

// levelLimits contains the limits of a level.
type levelLimits struct {
	index           int // The number of the level in the stream.
	samples         int // The number of luma samples in a picture.
	width, height   int
	sampleRate      int64 // The number of luma samples in a second.
	bitRate         int64
	bitRateHighTier int64 // It is 0 if the level has no high tier.
	tiles, columns  int
}

// levels contains the limits, from the lowest level to the highest one. The specification has no limits for the other numbers.
var levels = [...]levelLimits{
	{0, 147456, 2048, 1152, 4423680, 1_500_000, 0, 8, 4},
	{1, 278784, 2816, 1584, 8363520, 3_000_000, 0, 8, 4},
	{4, 665856, 4352, 2448, 19975680, 6_000_000, 0, 16, 6},
	{5, 1065024, 5504, 3096, 31950720, 10_000_000, 0, 16, 6},
	{8, 2359296, 6144, 3456, 70778880, 12_000_000, 30_000_000, 32, 8},
	{9, 2359296, 6144, 3456, 141557760, 20_000_000, 50_000_000, 32, 8},
	{12, 8912896, 8192, 4352, 267386880, 30_000_000, 100_000_000, 64, 8},
	{13, 8912896, 8192, 4352, 534773760, 40_000_000, 160_000_000, 64, 8},
	{14, 8912896, 8192, 4352, 1069547520, 60_000_000, 240_000_000, 64, 8},
	{15, 8912896, 8192, 4352, 1069547520, 60_000_000, 240_000_000, 64, 8},
	{16, 35651584, 16384, 8704, 1069547520, 60_000_000, 240_000_000, 128, 16},
	{17, 35651584, 16384, 8704, 2139095040, 100_000_000, 480_000_000, 128, 16},
	{18, 35651584, 16384, 8704, 4278190080, 160_000_000, 800_000_000, 128, 16},
	{19, 35651584, 16384, 8704, 4278190080, 160_000_000, 800_000_000, 128, 16},
}

// Demand contains the properties of a stream that need a sufficient level.
type Demand struct {
	Width, Height  int
	FrameRate      float64 // It is 0 if it is not known.
	BitRate        int64   // It is 0 if it is not known.
	HighTier       bool
	Tiles, Columns int
}

// GuessLevel returns the number of the lowest level for a stream. The result is negative if no level is sufficient.
//
// Parameters:
//   - d: the properties of the stream.
func GuessLevel(d Demand) int {
	size := d.Width * d.Height
	for _, l := range levels {
		most := l.bitRate
		if d.HighTier {
			most = l.bitRateHighTier
		}
		if most > 0 && size <= l.samples && d.Width <= l.width && d.Height <= l.height && int64(float64(size)*d.FrameRate) <= l.sampleRate &&
			d.BitRate <= most && d.Tiles <= l.tiles && d.Columns <= l.columns {
			return l.index
		}
	}
	return -1
}
