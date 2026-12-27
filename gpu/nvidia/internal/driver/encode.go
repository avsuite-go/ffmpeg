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

package driver

import "unsafe"

// GUID is a number that names a codec, a profile or a preset.
type GUID struct {
	A    uint32
	B, C uint16
	D    [8]byte
}

// These are the codecs of the encoder.
var (
	EncodeH264 = GUID{0x6bc82762, 0x4e63, 0x4ca4, [8]byte{0xaa, 0x85, 0x1e, 0x50, 0xf3, 0x21, 0xf6, 0xbf}}
	EncodeHEVC = GUID{0x790cdc88, 0x4522, 0x4d7b, [8]byte{0x94, 0x25, 0xbd, 0xa9, 0x97, 0x5f, 0x76, 0x03}}
	EncodeAV1  = GUID{0x0a352289, 0x0aa7, 0x4759, [8]byte{0x86, 0x2d, 0x5d, 0x15, 0xcd, 0x16, 0xd2, 0x54}}
)

// These are the profiles.
var (
	H264Baseline = GUID{0x0727bcaa, 0x78c4, 0x4c83, [8]byte{0x8c, 0x2f, 0xef, 0x3d, 0xff, 0x26, 0x7c, 0x6a}}
	H264Main     = GUID{0x60b5c1d4, 0x67fe, 0x4790, [8]byte{0x94, 0xd5, 0xc4, 0x72, 0x6d, 0x7b, 0x6e, 0x6d}}
	H264High     = GUID{0xe7cbc309, 0x4f7a, 0x4b89, [8]byte{0xaf, 0x2a, 0xd5, 0x37, 0xc9, 0x2b, 0xe3, 0x10}}
	H264High10   = GUID{0x8f0c337e, 0x186c, 0x48e9, [8]byte{0xa6, 0x9d, 0x7a, 0x83, 0x34, 0x08, 0x97, 0x58}}
	H264High422  = GUID{0xff3242e9, 0x613c, 0x4295, [8]byte{0xa1, 0xe8, 0x2a, 0x7f, 0xe9, 0x4d, 0x81, 0x33}}
	H264High444  = GUID{0x7ac663cb, 0xa598, 0x4960, [8]byte{0xb8, 0x44, 0x33, 0x9b, 0x26, 0x1a, 0x7d, 0x52}}
	HEVCMain     = GUID{0xb514c39a, 0xb55b, 0x40fa, [8]byte{0x87, 0x8f, 0xf1, 0x25, 0x3b, 0x4d, 0xfd, 0xec}}
	HEVCMain10   = GUID{0xfa4d2b6c, 0x3a5b, 0x411a, [8]byte{0x80, 0x18, 0x0a, 0x3f, 0x5e, 0x3c, 0x9b, 0xe5}}
	HEVCRange    = GUID{0x51ec32b5, 0x1b4c, 0x453c, [8]byte{0x9c, 0xbd, 0xb6, 0x16, 0xbd, 0x62, 0x13, 0x41}}
	AV1Main      = GUID{0x5f2a39f5, 0xf14e, 0x4f95, [8]byte{0x9a, 0x9e, 0xb7, 0x6d, 0x56, 0x8f, 0xcf, 0x97}}
)

// Presets has the presets of the driver, from the fastest to the best.
var Presets = [7]GUID{
	{0xfc0a8d3e, 0x45f8, 0x4cf8, [8]byte{0x80, 0xc7, 0x29, 0x88, 0x71, 0x59, 0x0e, 0xbf}},
	{0xf581cfb8, 0x88d6, 0x4381, [8]byte{0x93, 0xf0, 0xdf, 0x13, 0xf9, 0xc2, 0x7d, 0xab}},
	{0x36850110, 0x3a07, 0x441f, [8]byte{0x94, 0xd5, 0x36, 0x70, 0x63, 0x1f, 0x91, 0xf6}},
	{0x90a7b826, 0xdf06, 0x4862, [8]byte{0xb9, 0xd2, 0xcd, 0x6d, 0x73, 0xa0, 0x86, 0x81}},
	{0x21c6e6b4, 0x297a, 0x4cba, [8]byte{0x99, 0x8f, 0xb6, 0xcb, 0xde, 0x72, 0xad, 0xe3}},
	{0x8e75c279, 0x6299, 0x4ab6, [8]byte{0x83, 0x02, 0x0b, 0x21, 0x5a, 0x33, 0x5c, 0xf5}},
	{0x84848c12, 0x6f71, 0x4c13, [8]byte{0x93, 0x1b, 0x53, 0xe2, 0x83, 0xf5, 0x79, 0x74}},
}

// Tuning tells the driver what the user needs most.
type Tuning uint32

const (
	TuneHighQuality Tuning = iota + 1
	TuneLowLatency
	TuneUltraLowLatency
	TuneLossless
	TuneUltraHighQuality
)

// Feature is a property of the encoder that a program can ask for.
type Feature uint32

const (
	MaxBFrames              Feature = 0
	SupportsFields          Feature = 2
	SupportsCABAC           Feature = 7
	MaxWidth                Feature = 16
	MaxHeight               Feature = 17
	SupportsConstrained     Feature = 24
	SupportsIntraRefresh    Feature = 25
	Supports444             Feature = 33
	SupportsLossless        Feature = 34
	SupportsLookahead       Feature = 37
	SupportsTemporalAQ      Feature = 38
	Supports10Bit           Feature = 39
	SupportsWeighted        Feature = 41
	SupportsBReferences     Feature = 43 // The bits show the supported modes.
	SupportsMultipleRefs    Feature = 47
	SupportsSingleSlice     Feature = 50
	SupportsTemporalFilter  Feature = 55
	MaxLookaheadLevel       Feature = 56
	SupportsUnidirectionalB Feature = 57
	Supports422             Feature = 59
)

// SurfaceFormat is the format of a picture for the encoder.
type SurfaceFormat uint32

const (
	SurfaceNV12   SurfaceFormat = 0x1
	SurfaceYV12   SurfaceFormat = 0x10
	Surface444    SurfaceFormat = 0x1000
	SurfaceP010   SurfaceFormat = 0x10000
	Surface444P10 SurfaceFormat = 0x100000
	SurfaceARGB   SurfaceFormat = 0x01000000
	SurfaceARGB10 SurfaceFormat = 0x02000000
	SurfaceABGR   SurfaceFormat = 0x10000000
	SurfaceABGR10 SurfaceFormat = 0x20000000
	SurfaceNV16   SurfaceFormat = 0x40000001
	SurfaceP210   SurfaceFormat = 0x40000002
)

// The version is a part of each structure of the encoder. All drivers from 570.0 support it.
const (
	apiMajor, apiMinor = 13, 0
	apiVersion         = apiMajor | apiMinor<<24
	versionBase        = apiVersion | 7<<28
	extended           = 1 << 31 // The driver needs this bit for some of the structures.

	versionList       = versionBase | 2<<16
	versionSession    = versionBase | 1<<16
	versionFeature    = versionBase | 1<<16
	versionConfig     = versionBase | 9<<16 | extended
	versionPreset     = versionBase | 5<<16 | extended
	versionSettings   = versionBase | 7<<16 | extended
	versionInput      = versionBase | 2<<16
	versionOutput     = versionBase | 1<<16
	versionLockInput  = versionBase | 1<<16
	versionLockOutput = versionBase | 2<<16 | extended
	versionRegister   = versionBase | 5<<16
	versionMap        = versionBase | 4<<16
	versionSource     = versionBase | 7<<16 | extended
	versionHeader     = versionBase | 1<<16
)

// Quantizers has a quantizer for each type of picture.
type Quantizers struct{ P, B, I uint32 }

// All makes a set with the same value for each type of picture.
//
// Parameters:
//   - value: the quantizer.
func All(value int) Quantizers { return Quantizers{uint32(value), uint32(value), uint32(value)} }

// RateMode tells how the encoder selects the size of the pictures.
type RateMode uint32

const (
	RateConstantQuantizer RateMode = iota
	RateVariable
	RateConstant
)

// These are the bits of [RateControl.Flags].
const (
	RateMinimum       = 1 << 0
	RateMaximum       = 1 << 1
	RateInitial       = 1 << 2
	RateSpatialAQ     = 1 << 3
	RateLookahead     = 1 << 5
	RateNoSceneCut    = 1 << 6
	RateNoBAdapt      = 1 << 7
	RateTemporalAQ    = 1 << 8
	RateZeroDelay     = 1 << 9
	RateNonReferenceP = 1 << 10
	RateStrictGOP     = 1 << 11

	RateStrengthShift = 12 // The strength of the spatial AQ has four bits.
	RateStrengthMask  = 15 << RateStrengthShift
)

// RateControl is a part of [EncodeConfig]. It is NV_ENC_RC_PARAMS in the driver.
type RateControl struct {
	version            uint32
	Mode               RateMode
	Constant           Quantizers
	Average, Maximum   uint32 // The bit rates.
	BufferSize         uint32
	bufferDelay        uint32
	Flags              uint32
	Min, Max, Initial  Quantizers
	layerMask          uint32
	layers             [8]uint8
	Quality            [2]uint8 // A quality with 8 bits for the integer and 8 bits for the fraction.
	LookaheadDepth     uint16
	KeyFrameScale      uint8
	dcOffsets          [3]int8
	mapMode            uint32
	Passes             uint32
	alphaRatio         uint32
	CbOffset, CrOffset int8
	_                  uint16
	LookaheadLevel     uint32
	viewRatios         [7]uint8
	_                  uint8
	_                  uint32
}

// Usability describes the colors in the stream. It is NV_ENC_CONFIG_H264_VUI_PARAMETERS in the driver.
type Usability struct {
	overscan                    [2]uint32
	HasSignal                   uint32
	VideoFormat                 uint32
	FullRange                   uint32
	HasColors                   uint32
	Primaries, Transfer, Matrix uint32
	chromaLocation              [3]uint32
	HasRestrictions             uint32
	hasTiming, tickUnits, scale uint32
	_                           [12]uint32
}

// Refresh is the part of a configuration for the periodic refresh with intra blocks.
type Refresh struct{ Period, Count uint32 }

// Slices is the part of a configuration and of a picture that divides a picture into slices.
type Slices struct{ Mode, Data uint32 }

// These are the values of [Slices.Mode].
const (
	SliceBytes = 1 // The data is the largest number of bytes of a slice.
	SliceCount = 3 // The data is the number of slices.
)

// Depths has the number of bits of the samples.
type Depths struct{ Output, Input uint32 }

// References has the number of reference pictures for each direction. Zero lets the driver select it.
type References struct{ Forward, Backward uint32 }

// These are the bits of [H264Config.Flags].
const (
	H264BufferingPeriod = 1 << 4
	H264PictureTiming   = 1 << 5
	H264Delimiter       = 1 << 6
	H264NoHeaders       = 1 << 7
	H264RecoveryPoint   = 1 << 9
	H264IntraRefresh    = 1 << 10
	H264Constrained     = 1 << 11
	H264RepeatHeaders   = 1 << 12
	H264Lossless        = 1 << 15
	H264Filler          = 1 << 17
	H264SingleSlice     = 1 << 20
	H264TimeCode        = 1 << 21
)

// H264Config has the settings for H.264. It is NV_ENC_CONFIG_H264 in the driver.
type H264Config struct {
	Flags          uint32
	Level          uint32
	KeyPeriod      uint32
	separatePlanes uint32
	deblocking     uint32
	layers         uint32
	sets           [2]uint32
	transform      uint32
	order          uint32
	direct         uint32
	EntropyCoder   uint32
	stereo         uint32
	Refresh        Refresh
	MaxReferences  uint32
	Slices         Slices
	Usability      Usability
	longTerm       [2]uint32
	ChromaFormat   uint32
	maxLayers      uint32
	BReferences    uint32
	References     References
	Depths         Depths
	TemporalFilter uint32
	_              [264]uint32
	_              [64]uintptr
}

// These are the bits of [HEVCConfig.Flags].
const (
	HEVCBufferingPeriod = 1 << 2
	HEVCPictureTiming   = 1 << 3
	HEVCDelimiter       = 1 << 4
	HEVCNoHeaders       = 1 << 6
	HEVCRepeatHeaders   = 1 << 7
	HEVCIntraRefresh    = 1 << 8
	HEVCFiller          = 1 << 14
	HEVCConstrained     = 1 << 15
	HEVCSingleSlice     = 1 << 17
	HEVCRecoveryPoint   = 1 << 18
	HEVCLightLevel      = 1 << 23
	HEVCMastering       = 1 << 24

	HEVCChromaShift = 9 // The chroma format has two bits.
	HEVCChromaMask  = 3 << HEVCChromaShift
)

// HEVCConfig has the settings for HEVC. It is NV_ENC_CONFIG_HEVC in the driver.
type HEVCConfig struct {
	Level, Tier    uint32
	unitSizes      [2]uint32
	Flags          uint32
	KeyPeriod      uint32
	Refresh        Refresh
	MaxReferences  uint32
	longTerm       uint32
	sets           [3]uint32
	Slices         Slices
	layers         uint32
	Usability      Usability
	longTermTrust  uint32
	BReferences    uint32
	References     References
	TemporalFilter uint32
	deblocking     uint32
	Depths         Depths
	layerCount     uint32
	views          uint32
	_              [208]uint32
	_              [64]uintptr
}

// These are the bits of [AV1Config.Flags].
const (
	AV1TimingInfo   = 1 << 1
	AV1NoHeader     = 1 << 4
	AV1RepeatHeader = 1 << 5
	AV1IntraRefresh = 1 << 6
	AV1Padding      = 1 << 9
	AV1LightLevel   = 1 << 14
	AV1Mastering    = 1 << 15

	AV1ChromaShift = 7 // The chroma format has two bits.
	AV1ChromaMask  = 3 << AV1ChromaShift
)

// AV1Config has the settings for AV1. It is NV_ENC_CONFIG_AV1 in the driver.
type AV1Config struct {
	Level, Tier                 uint32
	partSizes                   [2]uint32
	Flags                       uint32
	KeyPeriod                   uint32
	Refresh                     Refresh
	MaxReferences               uint32
	TileColumns, TileRows       uint32
	_                           uint32
	tileSizes                   [2]uintptr
	layers                      uint32
	Primaries, Transfer, Matrix uint32
	FullRange                   uint32
	chromaLocation              uint32
	BReferences                 uint32
	filmGrain                   uintptr
	References                  References
	Depths                      Depths
	longTerm                    uint32
	layerCount                  uint32
	TemporalFilter              uint32
	_                           [230]uint32
	_                           [62]uintptr
}

// InfiniteGOP is the value of [EncodeConfig.GOPLength] for a stream with only one key frame.
const InfiniteGOP = 0xFFFFFFFF

// These are the values of [EncodeConfig.FieldMode].
const (
	CodeFrames = 1
	CodeFields = 2
)

// EncodeConfig has the settings for the quality and for the syntax of the stream. It is NV_ENC_CONFIG in the driver.
type EncodeConfig struct {
	version    uint32
	Profile    GUID
	GOPLength  uint32
	Interval   int32 // The distance between two P-pictures. Zero makes only I-pictures.
	monochrome uint32
	FieldMode  uint32
	motion     uint32
	Rate       RateControl
	codec      [224]uint64 // One of the three structures for the codecs.
	_          [278]uint32
	_          [64]uintptr
}

// H264 returns the settings for an H.264 encoder.
func (c *EncodeConfig) H264() *H264Config { return (*H264Config)(unsafe.Pointer(&c.codec)) }

// HEVC returns the settings for an HEVC encoder.
func (c *EncodeConfig) HEVC() *HEVCConfig { return (*HEVCConfig)(unsafe.Pointer(&c.codec)) }

// AV1 returns the settings for an AV1 encoder.
func (c *EncodeConfig) AV1() *AV1Config { return (*AV1Config)(unsafe.Pointer(&c.codec)) }

// These are the bits of [EncodeSettings.Flags].
const (
	SettingWeighted        = 1 << 4
	SettingUnidirectionalB = 1 << 12

	SettingSplitShift = 5 // The mode for the division between encoders has four bits.
)

// EncodeSettings has the settings for a new encoder. It is NV_ENC_INITIALIZE_PARAMS in the driver.
type EncodeSettings struct {
	version                     uint32
	Codec, Preset               GUID
	Width, Height               uint32
	DisplayWidth, DisplayHeight uint32 // The ratio of the picture. AV1 uses the size.
	RateNumerator               uint32
	RateDenominator             uint32
	asynchronous                uint32
	SelectTypes                 uint32 // One if the driver selects the types of the pictures.
	Flags                       uint32
	privateSize                 uint32
	_                           uint32
	private                     uintptr
	Config                      *EncodeConfig
	maxWidth, maxHeight         uint32
	hints                       [2][4]uint32
	Tuning                      Tuning
	surfaceFormat               uint32
	stateBuffers                uint32
	statistics                  uint32
	_                           [284]uint32
	_                           [64]uintptr
}

// presetConfig is NV_ENC_PRESET_CONFIG in the driver.
type presetConfig struct {
	version uint32
	_       uint32
	config  EncodeConfig
	_       [256]uint32
	_       [64]uintptr
}

// Message is a message for the stream: an SEI message, or a metadata unit of AV1.
type Message struct {
	Size, Type uint32
	Data       unsafe.Pointer
}

// Clock is one time in a [TimeCode].
type Clock struct{ Bits, offset uint32 }

// NewClock makes a clock.
//
// Parameters:
//   - dropped: the time code has gaps.
//   - hours, minutes, seconds, frames: the time.
func NewClock(dropped bool, hours, minutes, seconds, frames int) Clock {
	bits := uint32(frames&0xFF)<<3 | uint32(seconds&0x3F)<<11 | uint32(minutes&0x3F)<<17 | uint32(hours&0x1F)<<23
	if dropped {
		bits |= 1 << 2
	}
	return Clock{Bits: bits}
}

// TimeCode is a time for an H.264 picture. It is NV_ENC_TIME_CODE in the driver.
type TimeCode struct {
	Structure uint32
	Clocks    [3]Clock
	Skip      uint32 // One if there is no time.
}

// These are the values of [TimeCode.Structure].
const (
	ShowFrame  = 0
	ShowDouble = 3
	ShowTriple = 4
)

// Chromaticity is a color.
type Chromaticity struct{ X, Y uint16 }

// Mastering describes the display of the maker of a video.
type Mastering struct {
	Green, Blue, Red, White    Chromaticity
	MaxLuminance, MinLuminance uint32
}

// LightLevel has the largest light level and the largest average light level of a picture.
type LightLevel struct{ Content, Average uint16 }

// H264Source has the data of a picture for H.264. The fields with an address must contain pinned memory. It is
// NV_ENC_PIC_PARAMS_H264 in the driver.
type H264Source struct {
	orderSyntax  uint32
	_            uint32
	reference    uint32
	plane        uint32
	refresh      uint32
	flags        uint32
	sliceTypes   uintptr
	sliceCount   uint32
	MessageCount uint32
	Messages     uintptr // The address of the first Message.
	Slices       Slices
	longTerm     [3]uint32
	intraCount   uint32
	intraSlices  uintptr
	views        [16]uint64
	TimeCode     TimeCode
	_            [202]uint32
	_            [61]uintptr
}

// HEVCSource has the data of a picture for HEVC. The fields with an address must contain pinned memory. It is
// NV_ENC_PIC_PARAMS_HEVC in the driver.
type HEVCSource struct {
	orderSyntax  uint32
	reference    uint32
	layer        uint32
	refresh      uint32
	flags        uint32
	_            uint32
	sliceTypes   uintptr
	sliceCount   uint32
	Slices       Slices
	longTerm     [3]uint32
	MessageCount uint32
	_            uint32
	Messages     uintptr // The address of the first Message.
	timeCode     TimeCode
	layers       uint32
	view         uint32
	displays     uintptr
	LightLevel   uintptr // The address of a LightLevel, or zero.
	Mastering    uintptr // The address of a Mastering, or zero.
	_            [234]uint32
	_            [58]uintptr
}

// AV1Source has the data of a picture for AV1. The fields with an address must contain pinned memory. It is
// NV_ENC_PIC_PARAMS_AV1 in the driver.
type AV1Source struct {
	orderSyntax           uint32
	reference             uint32
	layer                 uint32
	refresh               uint32
	flags                 uint32
	TileColumns, TileRows uint32
	_                     uint32
	tileSizes             [2]uintptr
	MessageCount          uint32
	_                     uint32
	Messages              uintptr // The address of the first Message.
	filmGrain             uintptr
	longTerm              [2]uint32
	layers                uint32
	_                     uint32
	LightLevel            uintptr // The address of a LightLevel, or zero.
	Mastering             uintptr // The address of a Mastering, or zero.
	_                     [242]uint32
	_                     [59]uintptr
}

// These are the bits of [Source.Flags].
const (
	SourceForceIntra = 1 << 0
	SourceForceKey   = 1 << 1
	SourceEnd        = 1 << 3 // There are no more pictures.
)

// These are the values of [Source.Structure].
const (
	SourceFrame       = 1
	SourceTopFirst    = 2
	SourceBottomFirst = 3
)

// Input is a picture in the memory of an encoder.
type Input uintptr

// Output is the memory for a coded picture.
type Output uintptr

// Registration is a picture in the memory of the card that an encoder knows.
type Registration uintptr

// Source describes a picture for the encoder. It is NV_ENC_PIC_PARAMS in the driver.
type Source struct {
	version       uint32
	Width, Height uint32
	Pitch         uint32
	Flags         uint32
	Number        uint32
	Time          int64
	Tag           uint64 // The encoder returns this number with the coded picture.
	Input         Input
	Output        Output
	event         uintptr
	Format        SurfaceFormat
	Structure     uint32
	pictureType   uint32
	codec         [193]uint64 // One of the three structures for the codecs.
	hintCounts    [2][4]uint32
	hints         uintptr
	_             [7]uint32
	_             [2]uintptr
	quantizerMap  uintptr
	mapSize       uint32
	_             uint32
	hintDistances [2]uint16
	_             uint32
	alpha         uintptr
	blockHints    uintptr
	hintCount     uint32
	stateBuffer   uint32
	reconstructed uintptr
	_             [284]uint32
	_             [57]uintptr
}

// H264 returns the data for an H.264 encoder.
func (s *Source) H264() *H264Source { return (*H264Source)(unsafe.Pointer(&s.codec)) }

// HEVC returns the data for an HEVC encoder.
func (s *Source) HEVC() *HEVCSource { return (*HEVCSource)(unsafe.Pointer(&s.codec)) }

// AV1 returns the data for an AV1 encoder.
func (s *Source) AV1() *AV1Source { return (*AV1Source)(unsafe.Pointer(&s.codec)) }

// CodedType is the type of a coded picture.
type CodedType uint32

const (
	CodedP   CodedType = 0
	CodedB   CodedType = 1
	CodedI   CodedType = 2
	CodedKey CodedType = 3
	CodedBI  CodedType = 4
)

// Coded describes a coded picture. It is NV_ENC_LOCK_BITSTREAM in the driver.
type Coded struct {
	version       uint32
	flags         uint32
	output        Output
	sliceOffsets  uintptr
	number        uint32
	status        uint32
	slices        uint32
	size          uint32
	Time          int64
	Tag           uint64 // The number from the field Source.Tag.
	data          unsafe.Pointer
	Type          CodedType
	structure     uint32
	Quantizer     uint32 // The average of the picture.
	distortion    uint32
	longTerm      [2]uint32
	layer         uint32
	blocks        [2]uint32
	motion        [2]int32
	alphaSize     uint32
	statisticSize uint32
	_             uint32
	statistics    uintptr
	displayNumber uint32
	_             [219]uint32
	_             [63]uintptr
	_             [8]uint32
}

// newInput is NV_ENC_CREATE_INPUT_BUFFER in the driver.
type newInput struct {
	version       uint32
	width, height uint32
	heap          uint32
	format        SurfaceFormat
	_             uint32
	input         Input
	memory        uintptr
	_             [58]uint32
	_             [63]uintptr
}

// newOutput is NV_ENC_CREATE_BITSTREAM_BUFFER in the driver.
type newOutput struct {
	version uint32
	size    uint32
	heap    uint32
	_       uint32
	output  Output
	memory  uintptr
	_       [58]uint32
	_       [64]uintptr
}

// lockedInput is NV_ENC_LOCK_INPUT_BUFFER in the driver.
type lockedInput struct {
	version uint32
	flags   uint32
	input   Input
	data    unsafe.Pointer
	pitch   uint32
	_       [251]uint32
	_       [64]uintptr
}

// mappedInput is NV_ENC_MAP_INPUT_RESOURCE in the driver.
type mappedInput struct {
	version      uint32
	index        uint32
	resource     uintptr
	registration Registration
	input        Input
	format       SurfaceFormat
	_            [251]uint32
	_            [63]uintptr
}

// registeredInput is NV_ENC_REGISTER_RESOURCE in the driver.
type registeredInput struct {
	version       uint32
	kind          uint32
	width, height uint32
	pitch         uint32
	index         uint32
	address       Pointer
	registration  Registration
	format        SurfaceFormat
	usage         uint32
	fence         uintptr
	chromaOffsets [4]uint32
	_             [244]uint32
	_             [61]uintptr
}

// headerRequest is NV_ENC_SEQUENCE_PARAM_PAYLOAD in the driver.
type headerRequest struct {
	version  uint32
	capacity uint32
	sets     [2]uint32
	data     unsafe.Pointer
	size     *uint32
	_        [250]uint32
	_        [64]uintptr
}

// featureRequest is NV_ENC_CAPS_PARAM in the driver.
type featureRequest struct {
	version uint32
	feature Feature
	_       [62]uint32
}

// sessionRequest is NV_ENC_OPEN_ENCODE_SESSION_EX_PARAMS in the driver.
type sessionRequest struct {
	version    uint32
	deviceType uint32
	context    Context
	_          uintptr
	apiVersion uint32
	_          [253]uint32
	_          [64]uintptr
}

// functionList is NV_ENCODE_API_FUNCTION_LIST in the driver.
type functionList struct {
	version   uint32
	_         uint32
	functions [318]uintptr
}

// Encoding opens the encoders of a graphics card.
type Encoding interface {
	// OpenSession connects to the encoder of a card. The caller must call Session.Close.
	//
	// Parameters:
	//   - c: the connection to the card.
	OpenSession(c Context) (Session, error)
}

// Session is a connection to an encoder. All functions need an active context. A session is not safe for concurrent use.
type Session interface {
	// Codecs lists the codecs that the encoder supports.
	Codecs() ([]GUID, error)
	// Feature returns the value of a property. It is zero if the driver does not know the property.
	//
	// Parameters:
	//   - codec: the codec.
	//   - f: the property.
	Feature(codec GUID, f Feature) int
	// Preset returns the settings of a preset.
	//
	// Parameters:
	//   - codec, preset: the codec and the preset.
	//   - t: what the user needs most.
	Preset(codec, preset GUID, t Tuning) (*EncodeConfig, error)

	// Start starts the encoder. All functions below need this.
	//
	// Parameters:
	//   - s: the settings.
	Start(s *EncodeSettings) error
	// Header returns the parameter sets, or the sequence header of AV1.
	Header() ([]byte, error)

	// NewInput allocates memory for a picture. The encoder releases it when it closes.
	//
	// Parameters:
	//   - width, height: the size of the picture.
	//   - f: the format.
	NewInput(width, height int, f SurfaceFormat) (Input, error)
	// Write gives access to the memory of a picture.
	//
	// Parameters:
	//   - i: the picture.
	//   - fill: writes the picture. Its parameters are the address of the first byte, and the number of bytes from one row
	//     to the next.
	Write(i Input, fill func(data unsafe.Pointer, pitch int) error) error
	// FreeInput releases the memory from NewInput.
	FreeInput(i Input) error

	// Register tells the encoder about a picture in the memory of the card.
	//
	// Parameters:
	//   - address: the first byte.
	//   - width, height: the size of the picture.
	//   - pitch: the number of bytes from one row to the next.
	//   - f: the format.
	Register(address Pointer, width, height, pitch int, f SurfaceFormat) (Registration, error)
	// Unregister is the opposite of Register.
	Unregister(r Registration) error
	// MapInput gives the encoder access to a registered picture.
	MapInput(r Registration) (Input, SurfaceFormat, error)
	// UnmapInput is the opposite of MapInput. All pictures that use the input must be complete.
	UnmapInput(i Input) error

	// NewOutput allocates memory for a coded picture.
	NewOutput() (Output, error)
	// FreeOutput releases the memory from NewOutput.
	FreeOutput(o Output) error

	// Encode sends a picture to the encoder. The result is false if the encoder needs more pictures before its outputs are
	// ready.
	//
	// Parameters:
	//   - s: the picture.
	Encode(s *Source) (ready bool, err error)
	// Read waits for a coded picture.
	//
	// Parameters:
	//   - o: the output of the picture.
	//   - receive: gets the picture. The data is valid until the function returns.
	Read(o Output, receive func(c *Coded, data []byte) error) error

	// Close stops the encoder and releases the connection.
	Close() error
}
