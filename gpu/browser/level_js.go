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

package browser

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/h264"
	"github.com/avsuite-go/ffmpeg/avformat/isom"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// codecLevel contains the limits of a level of HEVC or AV1.
type codecLevel struct {
	level         int   // The number in the stream.
	picture, rate int64 // The largest number of luma samples in a picture and in a second.
	bitRate       int64 // In kilobits per second, for the main tier.
}

// hevcLevels and av1Levels contain the limits of all levels, from the lowest one to the highest one.
var (
	hevcLevels = []codecLevel{
		{30, 36864, 552960, 128}, {60, 122880, 3686400, 1500}, {63, 245760, 7372800, 3000}, {90, 552960, 16588800, 6000},
		{93, 983040, 33177600, 10000}, {120, 2228224, 66846720, 12000}, {123, 2228224, 133693440, 20000},
		{150, 8912896, 267386880, 25000}, {153, 8912896, 534773760, 40000}, {156, 8912896, 1069547520, 60000},
		{180, 35651584, 1069547520, 60000}, {183, 35651584, 2139095040, 120000}, {186, 35651584, 4278190080, 240000},
	}
	av1Levels = []codecLevel{
		{0, 147456, 4423680, 1500}, {1, 278784, 8363520, 3000}, {4, 665856, 19975680, 6000}, {5, 1065024, 31950720, 10000},
		{8, 2359296, 70778880, 12000}, {9, 2359296, 141557760, 20000}, {12, 8912896, 267386880, 30000},
		{13, 8912896, 534773760, 40000}, {14, 8912896, 1069547520, 60000}, {16, 35651584, 1069547520, 60000},
		{17, 35651584, 2139095040, 100000}, {18, 35651584, 4278190080, 160000},
	}
)

// lowestLevel returns the lowest level that is sufficient for a stream. If there is none, the result is the highest level.
//
// Parameters:
//   - levels: the levels.
//   - stream: the format of the stream.
func lowestLevel(levels []codecLevel, stream *avcodec.Parameters) int {
	picture := int64(stream.Width) * int64(stream.Height)
	for _, l := range levels {
		if picture <= l.picture && float64(picture)*framesPerSecond(stream) <= float64(l.rate) && stream.BitRate <= l.bitRate*1000 {
			return l.level
		}
	}
	return levels[len(levels)-1].level
}

// framesPerSecond returns the frame rate of a stream. If it is not known, the result is 30.
//
// Parameters:
//   - stream: the format of the stream.
func framesPerSecond(stream *avcodec.Parameters) float64 {
	if r := stream.FrameRate; r.Num > 0 && r.Den > 0 {
		return float64(r.Num) / float64(r.Den)
	}
	return 30
}

// h264Profiles contains the numbers of the profiles and the flags after them in the name of the codec.
var h264Profiles = map[string][2]int{"baseline": {66, 0xE0}, "main": {77, 0}, "high": {100, 0}}

// h264Name returns the name of the codec H.264 with a profile and the necessary level.
//
// Parameters:
//   - stream: the format of the stream.
//   - profile: the name of the profile, or empty.
func h264Name(stream *avcodec.Parameters, profile string) (string, error) {
	if profile == "" {
		profile = "high"
	}
	numbers, found := h264Profiles[profile]
	if !found {
		return "", fmt.Errorf("the profile %q is not baseline, main or high", profile)
	}
	const block, highest = 16, 62
	level := h264.GuessLevel(numbers[0], stream.BitRate, int(framesPerSecond(stream)+0.5), (stream.Width+block-1)/block, (stream.Height+block-1)/block, 1)
	if level == 0 {
		level = highest
	}
	return fmt.Sprintf("avc1.%02x%02x%02x", numbers[0], numbers[1], level), nil
}

// onlyMain returns a function for the name of a codec that has only the main profile here.
//
// Parameters:
//   - name: makes the name.
func onlyMain(name func(stream *avcodec.Parameters) string) func(*avcodec.Parameters, string) (string, error) {
	return func(stream *avcodec.Parameters, profile string) (string, error) {
		if profile != "" && profile != "main" {
			return "", fmt.Errorf("the profile %q is not main", profile)
		}
		return name(stream), nil
	}
}

// hevcName returns the name of the codec HEVC for a stream. For the parameter, refer to h264Name.
func hevcName(stream *avcodec.Parameters) string {
	return fmt.Sprintf("hvc1.1.6.L%d.B0", lowestLevel(hevcLevels, stream))
}

// vp9Name returns the name of the codec VP9 for a stream. For the parameter, refer to h264Name.
func vp9Name(stream *avcodec.Parameters) string {
	video := avcodec.Parameters{ID: avcodec.VP9, Width: stream.Width, Height: stream.Height, PixelFormat: avutil.PixelFormatYUV420P}
	return isom.CodecString(&video, stream.FrameRate)
}

// av1Name returns the name of the codec AV1 for a stream. For the parameter, refer to h264Name.
func av1Name(stream *avcodec.Parameters) string {
	return fmt.Sprintf("av01.0.%02dM.08", lowestLevel(av1Levels, stream))
}
