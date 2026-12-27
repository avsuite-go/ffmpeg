// The parts of the encoders that depend on the codec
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

// Ported to Go from libavcodec/nvenc.c in FFmpeg 9.1.

package nvenc

import (
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// format describes a codec.
type format struct {
	name, longName string
	id             avcodec.ID
	guid           driver.GUID
	options        []string // The options that not all codecs have.
	limits         *limits
	inOrder        bool // The packets have the order of the presentation times.
}

// codec has the functions that are different for each codec.
type codec interface {
	format() *format
	// displaySize returns the two numbers that tell the shape of the picture.
	//
	// Parameters:
	//   - p: the format of the frames.
	displaySize(p *avcodec.Parameters) (width, height int)
	// restrictDisc changes the options so that the stream is correct for a disc.
	//
	// Parameters:
	//   - o: the options.
	restrictDisc(o *options)
	// configureCodec makes the settings for the syntax of the codec.
	//
	// Parameters:
	//   - e: the encoder.
	configureCodec(e *encoder) error
	// describe adds the information of a frame to the description of a picture.
	//
	// Parameters:
	//   - e: the encoder.
	//   - frame: the frame.
	//   - s: the description to complete.
	//   - m: the metadata for the stream.
	describe(e *encoder, frame *avutil.Frame, s *driver.Source, m *metadata)
}

// profile is a profile of a codec.
type profile struct {
	guid  driver.GUID
	grade int // The number in the standard.
}

// setProfile selects a profile.
//
// Parameters:
//   - p: the profile.
func (e *encoder) setProfile(p profile) {
	e.config.Profile, e.parameters.Profile = p.guid, avcodec.KnownGrade(p.grade)
}

// unitCodec has the functions that H.264 and HEVC share.
type unitCodec struct{}

func (unitCodec) displaySize(p *avcodec.Parameters) (width, height int) { return ratioSize(p) }

// h264 is the codec H.264.
type h264 struct{ unitCodec }

// These are the numbers of the profiles in the option "profile" of h264_nvenc.
const (
	h264Baseline = iota
	h264Main
	h264High
	h264High10
	h264High422
	h264High444
)

var h264Profiles = [...]profile{
	{driver.H264Baseline, 66}, {driver.H264Main, 77}, {driver.H264High, 100},
	{driver.H264High10, 110}, {driver.H264High422, 122}, {driver.H264High444, 244},
}

var h264Format = &format{
	name: "h264", longName: "H.264", id: avcodec.H264, guid: driver.EncodeH264, options: slices.Concat(unitOptions, []string{"coder"}),
	limits: &limits{
		quantizer: 51, quality: 51, tuning: driver.TuneLossless, profile: h264High, highestLevel: 62,
		profiles: map[string]int{"baseline": h264Baseline, "main": h264Main, "high": h264High, "high10": h264High10,
			"high422": h264High422, "high444p": h264High444},
		levels: h264Levels(),
	},
}

// h264Levels makes the names of the levels of H.264.
func h264Levels() map[string]int {
	const level1b = 9
	levels := levelNames(0, "1 1.1 1.2 1.3 2 2.1 2.2 3 3.1 3.2 4 4.1 4.2 5 5.1 5.2 6 6.1 6.2",
		func(major, minor int) int { return major*10 + minor })
	levels["1b"], levels["1.0b"] = level1b, level1b
	return levels
}

func (h264) format() *format { return h264Format }

func (h264) restrictDisc(*options) {} // The largest level depends on the size of the picture.

func (h264) configureCodec(e *encoder) error {
	o, c := &e.options, e.config.H264()
	number := o.profile
	if number == h264Baseline && !o.lossless() && e.config.Interval > 1 {
		e.warnings("B-frames are not supported by H.264 Baseline profile, disabling.")
		e.config.Interval = 1
	}
	switch {
	case e.picture.chroma == 3:
		number = h264High444
	case e.picture.chroma == 2:
		number = h264High422
	case e.outputDepth() > 8:
		number = h264High10
	case o.lossless():
		number = -1 // The driver selects the profile.
	}
	if number >= 0 {
		e.setProfile(h264Profiles[number])
	}

	e.usability(&c.Usability)
	c.Slices = o.division()
	refresh := e.intraRefresh(&c.Refresh, driver.H264IntraRefresh|driver.H264RecoveryPoint|flag(o.singleSlice, driver.H264SingleSlice))
	isGlobal := o.flags.Has(avcodec.FlagGlobalHeader)
	known := uint32(driver.H264NoHeaders | driver.H264RepeatHeaders | driver.H264Delimiter)
	on := refresh | flag(o.constrained, driver.H264Constrained) | flag(isGlobal, driver.H264NoHeaders) |
		flag(!isGlobal, driver.H264RepeatHeaders) | flag(o.delimiter, driver.H264Delimiter) | driver.H264PictureTiming |
		flag(o.lossless(), driver.H264Lossless) | flag(o.timeCodes, driver.H264TimeCode)
	if e.config.Rate.Mode == driver.RateConstant {
		known |= driver.H264BufferingPeriod | driver.H264Filler
		on |= flag(o.padding, driver.H264BufferingPeriod|driver.H264Filler)
	}
	setFlags(&c.Flags, known, on)
	c.KeyPeriod, c.MaxReferences = e.config.GOPLength, uint32(o.pictures)
	c.Usability.HasRestrictions = flag(e.config.GOPLength != 1 || number >= 0 && number < h264High, 1)
	c.Level, c.ChromaFormat, c.Depths, c.References = uint32(o.level), uint32(e.picture.chroma), e.depths(), o.directions()
	replace(&c.EntropyCoder, o.coder)
	replace(&c.BReferences, o.bReferences)
	replace(&c.TemporalFilter, o.filter)
	return nil
}

func (h264) describe(e *encoder, frame *avutil.Frame, s *driver.Source, m *metadata) {
	p := s.H264()
	p.Slices = e.config.H264().Slices
	p.Messages, p.MessageCount = m.messages()
	if e.options.timeCodes {
		p.TimeCode = e.timeCode(frame)
	}
}

// timeCode returns the times of a frame for the driver.
//
// Parameters:
//   - frame: the frame.
func (e *encoder) timeCode(frame *avutil.Frame) (t driver.TimeCode) {
	codes, found := avutil.FindFrameData[avcodec.FrameTimecodes](frame.SideData)
	if !found || codes.Count == 0 {
		return driver.TimeCode{Structure: driver.ShowFrame, Skip: 1}
	}
	t.Structure = [...]uint32{1: driver.ShowFrame, driver.ShowDouble, driver.ShowTriple}[codes.Count]
	for i, c := range codes.Codes[:codes.Count] {
		t.Clocks[i] = driver.NewClock(c.Time(e.parameters.FrameRate))
	}
	return t
}

// hevc is the codec HEVC.
type hevc struct{ unitCodec }

// These are the numbers of the profiles in the option "profile" of hevc_nvenc.
const (
	hevcMain = iota
	hevcMain10
	hevcRange
)

var hevcProfiles = [...]profile{{driver.HEVCMain, 1}, {driver.HEVCMain10, 2}, {driver.HEVCRange, 4}}

var hevcFormat = &format{
	name: "hevc", longName: "hevc", id: avcodec.HEVC, guid: driver.EncodeHEVC,
	options: slices.Concat(unitOptions, splitOptions, []string{"unidir_b"}),
	limits: &limits{
		quantizer: 51, quality: 51, tuning: driver.TuneUltraHighQuality, highestLevel: hevcLevel(6, 2),
		profile: hevcMain, profiles: map[string]int{"main": hevcMain, "main10": hevcMain10, "rext": hevcRange},
		levels: levelNames(0, "1 2 2.1 3 3.1 4 4.1 5 5.1 5.2 6 6.1 6.2", hevcLevel), tiers: map[string]int{"main": 0, "high": 1},
	},
}

// hevcLevel returns the number of a level of HEVC.
//
// Parameters:
//   - major, minor: the two parts of the level.
func hevcLevel(major, minor int) int { return major*30 + minor*3 }

func (hevc) format() *format { return hevcFormat }

func (hevc) restrictDisc(o *options) { o.level, o.tier = hevcLevel(5, 1), 1 }

func (hevc) configureCodec(e *encoder) error {
	o, c := &e.options, e.config.HEVC()
	if o.split != splitDisabled && o.weighted {
		e.warnings("Split encoding not supported with weighted prediction enabled.")
	}
	number := o.profile
	if e.picture.chroma != 1 {
		number = hevcRange
	} else if e.outputDepth() > 8 {
		number = hevcMain10
	}
	e.setProfile(hevcProfiles[number])

	e.usability(&c.Usability)
	c.Slices = o.division()
	refresh := e.intraRefresh(&c.Refresh, driver.HEVCIntraRefresh|driver.HEVCRecoveryPoint|flag(o.singleSlice, driver.HEVCSingleSlice))
	isGlobal := o.flags.Has(avcodec.FlagGlobalHeader)
	known := uint32(driver.HEVCNoHeaders | driver.HEVCRepeatHeaders | driver.HEVCDelimiter | driver.HEVCChromaMask |
		driver.HEVCMastering | driver.HEVCLightLevel)
	on := refresh | flag(o.constrained, driver.HEVCConstrained) | flag(isGlobal, driver.HEVCNoHeaders) |
		flag(!isGlobal, driver.HEVCRepeatHeaders) | flag(o.delimiter, driver.HEVCDelimiter) | driver.HEVCPictureTiming |
		uint32(e.picture.chroma)<<driver.HEVCChromaShift |
		e.displayFlags(driver.HEVCMastering, driver.HEVCLightLevel)
	if e.config.Rate.Mode == driver.RateConstant {
		known |= driver.HEVCBufferingPeriod | driver.HEVCFiller
		on |= flag(o.padding, driver.HEVCBufferingPeriod|driver.HEVCFiller)
	}
	setFlags(&c.Flags, known, on)
	c.KeyPeriod, c.MaxReferences = e.config.GOPLength, uint32(o.pictures)
	c.Level, c.Tier, c.Depths, c.References = uint32(o.level), uint32(o.tier), e.depths(), o.directions()
	replace(&c.BReferences, o.bReferences)
	replace(&c.TemporalFilter, o.filter)
	return nil
}

func (hevc) describe(e *encoder, frame *avutil.Frame, s *driver.Source, m *metadata) {
	p := s.HEVC()
	p.Slices = e.config.HEVC().Slices
	p.Messages, p.MessageCount = m.messages()
	p.Mastering, p.LightLevel = m.display(frame, displayScale{chroma: 50000, most: 10000, least: 10000})
}

// av1 is the codec AV1.
type av1 struct{}

var av1Format = &format{
	name: "av1", longName: "av1", id: avcodec.AV1, guid: driver.EncodeAV1, inOrder: true,
	options: slices.Concat(splitOptions, []string{"tile-rows", "tile-columns", "timing-info"}),
	limits: &limits{
		quantizer: 255, quality: 63, tuning: driver.TuneUltraHighQuality, level: av1AnyLevel, highestLevel: av1AnyLevel,
		levels: levelNames(av1AnyLevel, "2 2.1 2.2 2.3 3 3.1 3.2 3.3 4 4.1 4.2 4.3 5 5.1 5.2 5.3 6 6.1 6.2 6.3 7 7.1 7.2 7.3",
			func(major, minor int) int { return (major-2)*4 + minor }),
		tiers: map[string]int{"0": 0, "1": 1},
	},
}

// av1AnyLevel lets the driver select the level.
const av1AnyLevel = 24

func (av1) format() *format { return av1Format }

func (av1) restrictDisc(*options) {}

func (av1) displaySize(p *avcodec.Parameters) (width, height int) { return renderSize(p) }

func (av1) configureCodec(e *encoder) error {
	o, c := &e.options, e.config.AV1()
	if e.picture.chroma == 3 {
		return errNoHighProfile
	}
	if o.chroma[0] != o.chroma[1] {
		e.warnings("av1_nvenc: qp_cr_offset is currently ignored by the NVENC driver; only qp_cb_offset takes effect.")
	}
	e.setProfile(profile{driver.AV1Main, 0})

	properties := e.colors()
	c.Primaries, c.Transfer, c.Matrix, c.FullRange = properties.primaries, properties.transfer, properties.matrix, properties.fullRange
	refresh := e.intraRefresh(&c.Refresh, driver.AV1IntraRefresh)
	known := uint32(driver.AV1NoHeader | driver.AV1TimingInfo | driver.AV1ChromaMask | driver.AV1Mastering | driver.AV1LightLevel)
	// The MP4 format needs a sequence header with each key frame.
	on := refresh | driver.AV1RepeatHeader | flag(o.timing, driver.AV1TimingInfo) | 1<<driver.AV1ChromaShift |
		e.displayFlags(driver.AV1Mastering, driver.AV1LightLevel)
	if e.config.Rate.Mode == driver.RateConstant {
		known |= driver.AV1Padding
		on |= flag(o.padding, driver.AV1Padding)
	}
	setFlags(&c.Flags, known, on)
	c.KeyPeriod, c.MaxReferences = e.config.GOPLength, uint32(o.pictures)
	c.Level, c.Tier, c.Depths, c.References = uint32(o.level), uint32(o.tier), e.depths(), o.directions()
	replace(&c.TileColumns, o.tileColumns)
	replace(&c.TileRows, o.tileRows)
	replace(&c.BReferences, o.bReferences)
	replace(&c.TemporalFilter, o.filter)
	return nil
}

func (av1) describe(e *encoder, frame *avutil.Frame, s *driver.Source, m *metadata) {
	p, c := s.AV1(), e.config.AV1()
	p.TileColumns, p.TileRows = c.TileColumns, c.TileRows
	p.Messages, p.MessageCount = m.messages()
	p.Mastering, p.LightLevel = m.display(frame, displayScale{chroma: 1 << 16, most: 1 << 8, least: 1 << 14})
}
