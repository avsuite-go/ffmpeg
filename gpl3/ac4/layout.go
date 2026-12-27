// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import "github.com/avsuite-go/ffmpeg/avutil"

// The channels. The numbers are the bits in the mask of an [avutil.ChannelLayout].
const (
	frontLeft         avutil.Channel = 0
	frontRight        avutil.Channel = 1
	frontCentre       avutil.Channel = 2
	lowFrequency      avutil.Channel = 3
	backLeft          avutil.Channel = 4
	backRight         avutil.Channel = 5
	innerLeft         avutil.Channel = 6
	innerRight        avutil.Channel = 7
	backCentre        avutil.Channel = 8
	sideLeft          avutil.Channel = 9
	sideRight         avutil.Channel = 10
	topCentre         avutil.Channel = 11
	topFrontLeft      avutil.Channel = 12
	topFrontCentre    avutil.Channel = 13
	topFrontRight     avutil.Channel = 14
	topBackLeft       avutil.Channel = 15
	topBackCentre     avutil.Channel = 16
	topBackRight      avutil.Channel = 17
	wideLeft          avutil.Channel = 31
	wideRight         avutil.Channel = 32
	secondLow         avutil.Channel = 35
	topSideLeft       avutil.Channel = 36
	topSideRight      avutil.Channel = 37
	bottomFrontCentre avutil.Channel = 38
	bottomFrontLeft   avutil.Channel = 39
	bottomFrontRight  avutil.Channel = 40

	mostChannels = 41
)

// maskOf returns the mask for channels.
//
// Parameters:
//   - channels: the channels.
func maskOf(channels ...avutil.Channel) (mask uint64) {
	for _, c := range channels {
		mask |= 1 << c
	}
	return mask
}

// The channels that each mode adds to the ones of a simpler mode.
var (
	maskMono   = maskOf(frontCentre)
	maskStereo = maskOf(frontLeft, frontRight)
	mask30     = maskStereo | maskMono
	mask50     = mask30 | maskOf(sideLeft, sideRight)
	maskBacks  = maskOf(backLeft, backRight)
	maskWide   = maskOf(wideLeft, wideRight)
	maskInner  = maskOf(innerLeft, innerRight)
	maskTops   = maskOf(topFrontLeft, topFrontRight)
	maskAbove  = maskTops | maskOf(topBackLeft, topBackRight)
	maskLow    = maskOf(lowFrequency)
	mask222    = mask50 | maskBacks | maskInner | maskAbove | maskLow | maskOf(backCentre, topCentre, topFrontCentre, topBackCentre,
		secondLow, topSideLeft, topSideRight, bottomFrontCentre, bottomFrontLeft, bottomFrontRight)
)

// modeMasks contains the channels for each mode.
var modeMasks = [modeCount]uint64{
	modeMono: maskMono, modeStereo: maskStereo, mode30: mask30, mode50: mask50, mode51: mask50 | maskLow,
	mode70: mask50 | maskBacks, mode71: mask50 | maskBacks | maskLow,
	mode70Wide: mask50 | maskWide, mode71Wide: mask50 | maskWide | maskLow,
	mode70Top: mask50 | maskTops, mode71Top: mask50 | maskTops | maskLow,
	mode704: mask50 | maskBacks | maskAbove, mode714: mask50 | maskBacks | maskAbove | maskLow,
	mode904: mask50 | maskBacks | maskAbove | maskInner, mode914: mask50 | maskBacks | maskAbove | maskInner | maskLow,
	mode222: mask222,
}

// hasLow tells if a mode has one channel for low frequencies.
//
// Parameters:
//   - mode: the mode.
func hasLow(mode int) bool { return mode != mode222 && modeMasks[mode]&maskLow != 0 }

// The values of group.tops.
const (
	topsNone = iota
	topsInFront
	topsBehind
)

// layoutOf returns the channels of a group. It does not contain the channels for which the stream has only silence.
//
// Parameters:
//   - g: the group.
func layoutOf(g *group) uint64 {
	mask := modeMasks[g.mode]
	if g.mode < mode704 || g.mode > mode914 {
		return mask
	}
	if !g.backs {
		mask &^= maskBacks
	}
	if !g.centre {
		mask &^= maskMono
	}
	switch g.tops {
	case topsNone:
		mask &^= maskAbove
	case topsInFront, topsBehind:
		mask = mask&^maskAbove | maskTops
	}
	return mask
}
