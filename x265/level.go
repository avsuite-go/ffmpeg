// The profiles and the levels of the x265 encoder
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

// Ported to Go from encoder/level.h and encoder/level.cpp in x265 4.2, commit e444744c.

package x265

import (
	"fmt"
	"math"
	"strings"
)

// unlimited is the limit of a level that has no limit.
const unlimited = math.MaxUint32

// levelLimits has the limits of a level. The rates are for the main tier and for the high tier.
type levelLimits struct {
	samples        int // The number of pixels in a picture.
	samplesRate    uint64
	bitrate        [2]int
	bufferSize     [2]int
	minCompression int
	number         int // The number in the stream.
	name           string
	option         int // The value of the option for the level.
}

// levels has the limits of all levels.
var levels = []levelLimits{
	{36864, 552960, [2]int{128, unlimited}, [2]int{350, unlimited}, 2, 30, "1", 10},
	{122880, 3686400, [2]int{1500, unlimited}, [2]int{1500, unlimited}, 2, 60, "2", 20},
	{245760, 7372800, [2]int{3000, unlimited}, [2]int{3000, unlimited}, 2, 63, "2.1", 21},
	{552960, 16588800, [2]int{6000, unlimited}, [2]int{6000, unlimited}, 2, 90, "3", 30},
	{983040, 33177600, [2]int{10000, unlimited}, [2]int{10000, unlimited}, 2, 93, "3.1", 31},
	{2228224, 66846720, [2]int{12000, 30000}, [2]int{12000, 30000}, 4, 120, "4", 40},
	{2228224, 133693440, [2]int{20000, 50000}, [2]int{20000, 50000}, 4, 123, "4.1", 41},
	{8912896, 267386880, [2]int{25000, 100000}, [2]int{25000, 100000}, 6, 150, "5", 50},
	{8912896, 534773760, [2]int{40000, 160000}, [2]int{40000, 160000}, 8, 153, "5.1", 51},
	{8912896, 1069547520, [2]int{60000, 240000}, [2]int{60000, 240000}, 8, 156, "5.2", 52},
	{35651584, 1069547520, [2]int{60000, 240000}, [2]int{60000, 240000}, 8, 180, "6", 60},
	{35651584, 2139095040, [2]int{120000, 480000}, [2]int{120000, 480000}, 8, 183, "6.1", 61},
	{35651584, 4278190080, [2]int{240000, 800000}, [2]int{240000, 800000}, 6, 186, "6.2", 62},
	{80216064, 4812963840, [2]int{320000, 1600000}, [2]int{240000, 1600000}, 6, 189, "6.3", 63},
	{142606336, 4812963840, [2]int{320000, 1600000}, [2]int{240000, 1600000}, 6, 210, "7", 70},
	{142606336, 8556380160, [2]int{480000, 3200000}, [2]int{480000, 3200000}, 6, 213, "7.1", 71},
	{142606336, 17112760320, [2]int{960000, 6400000}, [2]int{960000, 6400000}, 6, 216, "7.2", 72},
	{unlimited, math.MaxUint64, [2]int{unlimited, unlimited}, [2]int{unlimited, unlimited}, 1, level85, "8.5", 85},
}

// uhdLevel is the index of the level for the format UHD Blu-ray.
const uhdLevel = 8

// maxBuffering returns the largest number of pictures in the buffer of a decoder.
//
// Parameters:
//   - samples: The number of pixels in a picture.
func (l *levelLimits) maxBuffering(samples int) int {
	const size = 6
	switch {
	case samples <= l.samples>>2:
		return 16
	case samples <= l.samples>>1:
		return 2 * size
	case samples <= 3*l.samples>>2:
		return 4 * size / 3
	}
	return size
}

// fits returns true if a picture is not too wide or too high for the level.
//
// Parameters:
//   - p: The settings.
func (l *levelLimits) fits(p *Parameters) bool {
	side := math.Sqrt(float64(float32(l.samples) * 8))
	return p.Width*p.Height <= l.samples && float64(p.Width) <= side && float64(p.Height) <= side
}

// needsHighTier returns true if a rate is only in the range of the high tier.
//
// Parameters:
//   - v: The rate.
//   - limits: The limits for the two tiers.
func needsHighTier(v int, limits [2]int) bool {
	return limits[1] != unlimited && v > limits[0] && v <= limits[1]
}

// pixelRate returns the number of pixels in each second.
//
// Parameters:
//   - p: The settings.
func pixelRate(p *Parameters) uint64 {
	return uint64(float64(p.Width*p.Height) * (float64(p.FrameRateNum) / float64(p.FrameRateDen)))
}

// selectProfile selects the profile for the settings.
//
// Parameters:
//   - p: The settings.
func (t *profileTierLevel) selectProfile(p *Parameters) {
	t.onePictureOnly = p.TotalFrames == 1
	t.intraConstraint = p.KeyframeMax <= 1 || t.onePictureOnly
	t.bitDepthConstraint, t.chromaFormatConstraint = p.BitDepth, p.ColorSpace
	t.lowerBitRate = true
	switch {
	case p.ColorSpace != chroma420 || p.BitDepth > 10:
		t.profile = profileMainRExt
	case p.BitDepth == 8 && t.onePictureOnly:
		t.profile = profileMainStillPicture
	case t.intraConstraint:
		t.profile = profileMainRExt
	case p.BitDepth == 8:
		t.profile = profileMain
	default:
		t.profile = profileMain10
	}
	t.compatible = [32]bool{}
	t.compatible[t.profile] = true
	switch t.profile {
	case profileMain:
		t.compatible[profileMain10] = true
	case profileMainStillPicture:
		t.compatible[profileMain], t.compatible[profileMain10] = true, true
	}
}

// selectLevel selects the smallest level that a decoder must have for the stream.
//
// Parameters:
//   - p: The settings.
func (v *videoParameterSet) selectLevel(p *Parameters) {
	t := &v.profile
	t.selectProfile(p)
	v.layers = max(1, p.TemporalLayers)
	var found *levelLimits
	switch {
	case p.Lossless:
		found = &levels[len(levels)-1]
		t.highTier = false
	case p.UHDBluray:
		found = &levels[uhdLevel]
		t.highTier = true
	default:
		for i := range levels {
			if l := &levels[i]; v.isLevelEnough(l, p) {
				found = l
				break
			}
		}
	}
	if found == nil {
		return
	}
	if !p.Lossless && !p.UHDBluray {
		problem := ""
		switch {
		case found.number >= 150 && p.MaxCUSize < 32:
			problem = "CTU size 16"
		case p.References+v.reorder[v.layers-1] > 10:
			problem = "NumPocTotalCurr (total references)"
		}
		if problem != "" {
			p.log(LogWarning, "level %s detected, but %s is non-compliant", found.name, problem)
			t.profile, t.level, t.highTier = profileNone, levelNone, false
			p.log(LogInfo, "NONE profile, Level-NONE (Main tier)")
			return
		}
	}
	t.level, t.minCompression, t.maxLumaRate = found.number, found.minCompression, found.samplesRate
	tier := "Main"
	if t.highTier {
		tier = "High"
	}
	p.log(LogInfo, "%s profile, Level-%s (%s tier)", t.name(), found.name, tier)
}

// isLevelEnough returns true if a level has sufficient limits for the settings. It also selects the tier.
//
// Parameters:
//   - l: The level.
//   - p: The settings.
func (v *videoParameterSet) isLevelEnough(l *levelLimits, p *Parameters) bool {
	bitrate := p.Rate.Bitrate
	if p.Rate.VBVMaxBitrate != 0 {
		bitrate = p.Rate.VBVMaxBitrate
	}
	switch {
	case !l.fits(p), pixelRate(p) > l.samplesRate, bitrate > l.bitrate[1],
		bitrate > l.bitrate[0] && l.bitrate[1] == unlimited,
		p.Level != 0 && p.Level != l.option,
		v.maxBuffering[v.layers-1] > l.maxBuffering(p.Width*p.Height):
		return false
	case l.number >= 150 && p.MaxCUSize < 32 || p.References+v.reorder[v.layers-1] > 10:
		return true // The caller finds these problems. The search must stop.
	}
	v.profile.highTier = needsHighTier(bitrate, l.bitrate) || needsHighTier(p.Rate.VBVBufferSize, l.bufferSize)
	return !v.profile.highTier || p.HighTier
}

// name returns the name of the profile.
func (t *profileTierLevel) name() string {
	switch t.profile {
	case profileMain:
		return "Main"
	case profileMain10:
		return "Main 10"
	case profileMainStillPicture:
		return "Main Still Picture"
	}
	name := "Main"
	if t.chromaFormatConstraint == chroma422 {
		name += " 4:2:2"
	} else if t.chromaFormatConstraint == chroma444 {
		name += " 4:4:4"
	}
	if t.chromaFormatConstraint == chroma400 {
		name = "Unknown"
	} else if depth := t.bitDepthConstraint; depth > 8 || t.chromaFormatConstraint == chroma422 {
		name += fmt.Sprint(" ", max(depth, 10))
	}
	switch {
	case t.onePictureOnly && t.chromaFormatConstraint == chroma444 && t.bitDepthConstraint == 8:
		name += " Still Picture"
	case t.intraConstraint:
		name += " Intra"
	}
	return name
}

// enforceLevel decreases settings until a decoder of the level can play the stream.
//
// Parameters:
//   - p: The settings.
func (v *videoParameterSet) enforceLevel(p *Parameters) error {
	v.setBuffering(p)
	if p.Level <= 0 {
		return nil
	}
	var l *levelLimits
	for i := range levels {
		if levels[i].option == p.Level {
			l = &levels[i]
		}
	}
	switch {
	case l == nil:
		return fmt.Errorf("x265: specified level %d does not exist", p.Level)
	case !l.fits(p):
		return fmt.Errorf("x265: picture dimensions are out of range for specified level")
	case pixelRate(p) > l.samplesRate:
		return fmt.Errorf("x265: frame rate is out of range for specified level")
	}
	tier := toInt(l.bitrate[1] != unlimited && p.HighTier)
	bitrate, bufferSize, rate := l.bitrate[tier], l.bufferSize[tier], &p.Rate
	if rate.VBVMaxBitrate > bitrate {
		rate.VBVMaxBitrate = bitrate
		p.log(LogWarning, "lowering VBV max bitrate to %dKbps", bitrate)
	}
	if rate.VBVBufferSize > bufferSize {
		rate.VBVBufferSize = bufferSize
		p.log(LogWarning, "lowering VBV buffer size to %dKb", bufferSize)
	}
	switch rate.Method {
	case rateABR:
		if rate.Bitrate > bitrate {
			rate.Bitrate = bitrate
			p.log(LogWarning, "lowering target bitrate to High tier limit of %dKbps", bitrate)
		}
	case rateCQP:
		return fmt.Errorf("x265: Constant QP is inconsistent with specifying a decoder level, no bitrate guarantee is possible")
	case rateCRF:
		if rate.VBVBufferSize != 0 && rate.VBVMaxBitrate != 0 {
			break
		}
		if rate.VBVMaxBitrate == 0 {
			rate.VBVMaxBitrate = bitrate
		}
		if rate.VBVBufferSize == 0 {
			rate.VBVBufferSize = bufferSize
		}
		p.log(LogWarning, "Specifying a decoder level with constant rate factor rate-control requires")
		p.log(LogWarning, "enabling VBV with vbv-bufsize=%dkb vbv-maxrate=%dkbps. VBV outputs are non-deterministic!",
			rate.VBVBufferSize, rate.VBVMaxBitrate)
	}
	v.limitReferences(l, p)
	return nil
}

// setBuffering calculates the number of pictures that a decoder must keep.
//
// Parameters:
//   - p: The settings.
func (v *videoParameterSet) setBuffering(p *Parameters) {
	v.layers = max(1, p.TemporalLayers)
	for i := range v.layers {
		switch {
		case i != 0:
			v.reorder[i] = i
		case p.BPyramid && p.BFrames > 1:
			v.reorder[i] = 2
		default:
			v.reorder[i] = toInt(p.BFrames != 0)
		}
		v.maxBuffering[i] = min(maxReferences, max(v.reorder[i]+2, p.References)+1)
	}
	if p.TemporalLayers == 0 {
		return
	}
	// A higher layer cannot have lower numbers than the layer below it.
	for i := range maxLayers {
		if i > 0 {
			v.reorder[i] = max(v.reorder[i], v.reorder[i-1])
			v.maxBuffering[i] = max(v.maxBuffering[i], v.maxBuffering[i-1])
		}
		v.maxBuffering[i] = max(v.maxBuffering[i], v.reorder[i]+1)
	}
}

// limitReferences decreases the number of references to the limit of a level.
//
// Parameters:
//   - l: The level.
//   - p: The settings.
func (v *videoParameterSet) limitReferences(l *levelLimits, p *Parameters) {
	limit, references, last := 6, p.References, v.layers-1
	if !p.UHDBluray {
		limit = l.maxBuffering(p.Width * p.Height)
	}
	for v.maxBuffering[last] > limit && p.References > 1 {
		p.References--
		v.maxBuffering[last] = min(maxReferences, max(v.reorder[last]+1, p.References)+1)
	}
	if p.References != references {
		p.log(LogWarning, "Lowering max references to %d to meet level requirement", p.References)
	}
	if p.Level >= 50 && p.MaxCUSize < 32 {
		p.MaxCUSize = 32
		p.log(LogWarning, "Levels 5.0 and above require a maximum CTU size of at least 32, using --ctu 32")
	}
	if b := toInt(p.BFrames != 0); p.References+b > 8 {
		p.References = 8 - b
		p.log(LogWarning, "Lowering max references to %d to meet numPocTotalCurr requirement", p.References)
	}
}

// The profiles with each format of the color planes. ProfileNames returns these names.
var (
	profiles420 = []string{"main", "main-intra", "mainstillpicture", "msp", "main10", "main10-intra", "main12", "main12-intra"}
	profiles422 = []string{"main422-10", "main422-10-intra", "main422-12", "main422-12-intra"}
	profiles444 = []string{"main444-8", "main444-intra", "main444-stillpicture", "main444-10", "main444-10-intra",
		"main444-12", "main444-12-intra", "main444-16-intra", "main444-16-stillpicture"}
)

// ProfileNames returns the names of the profiles for ApplyProfile.
func ProfileNames() []string {
	return append(append(append([]string(nil), profiles420...), profiles422...), profiles444...)
}

// profileDepth returns the largest number of bits of a pixel in a profile.
//
// Parameters:
//   - name: The name of the profile.
func profileDepth(name string) int {
	for _, depth := range []int{10, 12, 16} {
		if strings.Contains(strings.TrimPrefix(name, "main4"), fmt.Sprint(depth)) {
			return depth
		}
	}
	return 8
}

// ApplyProfile makes sure that the settings agree with a profile.
//
// Parameters:
//   - name: The name of the profile. An empty text makes no change.
func (p *Parameters) ApplyProfile(name string) error {
	if name == "" {
		return nil
	}
	has := func(names []string) bool {
		for _, n := range names {
			if n == name {
				return true
			}
		}
		return false
	}
	format := chroma444
	switch {
	case has(profiles420):
		format = chroma420
	case has(profiles422):
		format = chroma422
	case !has(profiles444):
		return fmt.Errorf("x265: unknown profile <%s>", name)
	}
	if depth := profileDepth(name); p.BitDepth > depth {
		return fmt.Errorf("x265: %s profile not supported, internal bit depth %d", name, p.BitDepth)
	}
	if strings.HasSuffix(name, "-intra") || name == "mainstillpicture" || name == "msp" {
		p.KeyframeMax = 1
	}
	if c := p.ColorSpace; format == chroma420 && c != chroma420 || format == chroma422 && c != chroma420 && c != chroma422 {
		return fmt.Errorf("x265: %s profile not compatible with %s input chroma subsampling", name,
			[]string{"i400", "i420", "i422", "i444"}[c])
	}
	return nil
}
