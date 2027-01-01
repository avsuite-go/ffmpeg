// The settings of the x265 encoder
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

// Ported to Go from common/param.cpp and x265.h in x265 4.2, commit e444744c.

package x265

import (
	"fmt"
	"math"
	"strconv"
)

// infinite is the value for no limit, for example for no fixed distance between two key frames.
const infinite = math.MaxInt32

// These are the levels of the messages.
const (
	LogNone = iota - 1
	LogError
	LogWarning
	LogInfo
	LogDebug
	LogFull
)

// These are the values of Parameters.ColorSpace.
const (
	Chroma400 = chroma400
	Chroma420 = chroma420
	Chroma422 = chroma422
	Chroma444 = chroma444
)

// These are the values of Parameters.Rate.Method.
const (
	RateABR = rateABR // An average bit rate.
	RateCQP = rateCQP // A constant quantizer.
	RateCRF = rateCRF // A constant quality.
)

// Zone changes the rate control for a range of frames.
type Zone struct {
	Start, End    int     // The first and the last frame.
	ForceQP       bool    // Use the quantizer below. If not, use the factor.
	QP            int     // The quantizer.
	BitrateFactor float32 // The factor for the bit rate.
}

// RateParameters has the settings of the rate control.
type RateParameters struct {
	Method          int // Refer to RateABR, RateCQP and RateCRF.
	QP              int
	Bitrate         int     // Thousands of bits each second.
	Compress        float64 // The strength of the change of the quantizer with the content.
	IPFactor        float64
	PBFactor        float64
	RateFactor      float64 // The quality for RateCRF.
	RateFactorMax   float64
	RateFactorMin   float64
	QPStep          int // The largest change of the quantizer between two frames.
	QPMin           int
	QPMax           int
	AQMode          int
	AQStrength      float64
	HEVCAQ          bool
	AdaptationRange float64
	QuantGroupSize  int // The smallest block that can have its own quantizer.
	CUTree          bool
	VBVMaxBitrate   int
	VBVBufferSize   int
	VBVBufferInit   float64
	StatWrite       bool // Write the statistics for a subsequent pass.
	StatRead        bool // Use the statistics of an earlier pass.
	StatFile        string
	QBlur           float64
	ComplexityBlur  float64
	SlowFirstPass   bool
	Zones           []Zone
	LambdaFile      string
	StrictCBR       bool
	Grain           bool
	ConstVBV        bool
}

// DisplayParameters tells a decoder how to show the pictures.
type DisplayParameters struct {
	AspectRatio           int // A number from the H.265 specification. For 255, use the two values below.
	SampleWidth           int
	SampleHeight          int
	OverscanInfoPresent   bool
	OverscanAppropriate   bool
	SignalTypePresent     bool
	VideoFormat           int
	FullRange             bool
	ColorPresent          bool
	Primaries             int
	Transfer              int
	Matrix                int
	ChromaLocationPresent bool
	ChromaLocationTop     int
	ChromaLocationBottom  int
	DisplayWindow         bool
	Left, Right           int
	Top, Bottom           int
}

// Parameters has the settings of an encoder. Use Default or Preset to get a correct start value.
type Parameters struct {
	// The work in parallel.
	FrameThreads     int    // The number of frames that the encoder codes at the same time. For 0, the encoder selects it.
	Pools            string // The number of threads.
	Wavefront        bool   // Code the rows of one frame in parallel.
	LookaheadThreads int
	Slices           int

	// The messages and the measurements.
	LogLevel int
	Log      func(level int, message string) // This function gets each message. It can be nil.
	PSNR     bool
	SSIM     bool

	// The input.
	BitDepth       int
	ColorSpace     int
	FrameRateNum   int
	FrameRateDen   int
	Width          int
	Height         int
	Interlace      int // 0 is progressive, 1 is top field first, and 2 is bottom field first.
	Field          bool
	TotalFrames    int
	sourceBitDepth int

	// The stream.
	Level                 int // For 0, the encoder selects the level.
	HighTier              bool
	UHDBluray             bool
	References            int
	AllowNonConformance   bool
	RepeatHeaders         bool
	AnnexB                bool // Put a start code before each unit. If not, put its size.
	AccessUnitDelimiters  bool
	EndOfBitstream        bool
	EndOfSequence         bool
	HRD                   bool
	HRDConcatenate        bool
	Info                  bool // Put the settings into the stream.
	PictureHash           int  // 0 is off, 1 is MD5, 2 is CRC, and 3 is a checksum.
	TemporalLayers        int
	SingleSEI             bool
	HDR10                 bool
	HDR10Optimize         bool
	MasteringDisplay      string
	MaxCLL                int
	MaxFALL               int
	EmitCLL               bool
	MinLuma               int
	MaxLuma               int
	DolbyProfile          int
	TransferPreferred     int
	PictureStructure      int
	IDRRecovery           bool
	Log2MaxOrder          int
	TimingInfo            bool
	HRDInfo               bool
	OptimizeQP            bool
	OptimizeReferences    bool
	MultiPassReferenceSet bool
	SignalTypePreset      string
	ConformanceRight      int
	ConformanceBottom     int
	Display               DisplayParameters

	// The structure of the groups of pictures.
	OpenGOP         bool
	CRA             bool
	KeyframeMin     int
	KeyframeMax     int
	GOPLookahead    int
	BFrames         int
	BAdapt          int
	BPyramid        bool
	BBias           int
	RADL            int
	Lookahead       int
	LookaheadSlices int
	SceneCut        int
	SceneCutBias    float64
	IntraRefresh    bool
	Fades           bool
	ForceFlush      int

	// The tools.
	MaxCUSize            int
	MinCUSize            int
	Rectangular          bool
	Asymmetric           bool
	MaxTUSize            int
	InterDepth           int
	IntraDepth           int
	LimitTU              int
	RDOQ                 int
	SignHiding           bool
	TransformSkip        bool
	TransformSkipFast    bool
	NoiseIntra           int
	NoiseInter           int
	ScalingLists         string
	ConstrainedIntra     bool
	StrongIntraSmoothing bool
	MergeCandidates      int
	LimitReferences      int
	LimitModes           bool
	Search               int
	Subpel               int
	SearchRange          int
	TemporalPrediction   bool
	WeightedP            bool
	WeightedB            bool
	SearchInSource       bool // Search in the source pictures, not in the coded pictures.
	Deblock              bool
	DeblockTC            int
	DeblockBeta          int
	SAO                  bool
	SAONonDeblocked      bool
	SelectiveSAO         int
	LimitSAO             bool
	RD                   int
	EarlySkip            bool
	RecursionSkip        int
	EdgeThreshold        float32
	SplitSkip            bool
	FastIntra            bool
	CULossless           bool
	IntraInB             bool
	RDPenalty            int
	PsyRD                float64
	PsyRDOQ              float64
	RDRefine             bool
	SSIMRD               bool
	DynamicRD            float64
	Lossless             bool
	CbOffset             int
	CrOffset             int
	OptimizeDeltaQP      bool
	AQMotion             bool
	LowPassDCT           bool
	Rate                 RateParameters

	// The limits of the rate buffer.
	VBVEnd            float64
	VBVEndAdjust      float64
	MinVBVFullness    float64
	MaxVBVFullness    float64
	DecoderMaxRate    int
	LiveMultiPass     bool
	MaxAccessUnitSize float64

	// These values come from the sizes above.
	log2CUSize  int
	cuDepth     int // The number of times that the encoder can divide a coding tree unit.
	unitDepth   int // The number of times that a coding tree unit can be divided to units of 4x4 pixels.
	partitions  int // The number of units of 4x4 pixels in a coding tree unit.
	costs       *costTables
	conformance window // The pixels that the encoder adds to the picture, because the size must be a multiple of a block.
}

// Default returns the settings of the preset "medium".
//
// Parameters:
//   - depth: The number of bits of a pixel. It is 8, 10 or 12.
func Default(depth int) *Parameters {
	return &Parameters{
		Wavefront: true, LogLevel: LogInfo, Slices: 1,
		BitDepth: depth, ColorSpace: chroma420, sourceBitDepth: 8,
		HighTier: true, AnnexB: true, Info: true, EmitCLL: true, MaxLuma: 1<<depth - 1,
		TransferPreferred: -1, PictureStructure: -1, Log2MaxOrder: 8, TimingInfo: true, HRDInfo: true,
		Display:   DisplayParameters{VideoFormat: 5, Primaries: 2, Transfer: 2, Matrix: 2},
		MaxCUSize: 64, MinCUSize: 8, InterDepth: 1, IntraDepth: 1, MaxTUSize: 32,
		KeyframeMax: 250, OpenGOP: true, BFrames: 4, Lookahead: 20, BAdapt: 2, BPyramid: true,
		SceneCut: 40, LookaheadSlices: 8, SceneCutBias: 5,
		StrongIntraSmoothing: true, Search: searchHexagon, Subpel: 2, SearchRange: 57, MergeCandidates: 3,
		LimitReferences: 1, WeightedP: true, EarlySkip: true, RecursionSkip: 1, EdgeThreshold: 0.05,
		RD: 3, SignHiding: true, References: 3, TemporalPrediction: true, Deblock: true, SAO: true,
		PsyRD: 2, IntraInB: true,
		MinVBVFullness: 50, MaxVBVFullness: 80, MaxAccessUnitSize: 1,
		Rate: RateParameters{
			VBVBufferInit: 0.9, RateFactor: 28, Compress: 0.6,
			IPFactor: float64(float32(1.4)), PBFactor: float64(float32(1.3)),
			QPStep: 4, Method: rateCRF, QP: 32, AQMode: aqAutoVariance, QuantGroupSize: 32, AQStrength: 1,
			AdaptationRange: 1, CUTree: true, ComplexityBlur: 20, QBlur: 0.5, SlowFirstPass: true, QPMax: maxQPMax,
		},
	}
}

// presetNames has the names of the presets, from the fastest to the slowest.
var presetNames = []string{"ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow", "placebo"}

// PresetNames returns the names of the presets, from the fastest to the slowest.
func PresetNames() []string { return append([]string(nil), presetNames...) }

// TuneNames returns the names of the types of content.
func TuneNames() []string {
	return []string{"psnr", "ssim", "grain", "zerolatency", "fastdecode", "animation"}
}

// Preset returns the settings for a name of a preset and a name of a tune.
//
// Parameters:
//   - depth: The number of bits of a pixel. It is 8, 10 or 12.
//   - preset: The name or the number of the preset. An empty text is "medium".
//   - tune: The type of the content. It can be empty.
func Preset(depth int, preset, tune string) (*Parameters, error) {
	p := Default(depth)
	if n, err := strconv.Atoi(preset); err == nil && n >= 0 && n < len(presetNames) {
		preset = presetNames[n]
	}
	if !p.applyPreset(preset) {
		return nil, fmt.Errorf("x265: the preset %q is not known", preset)
	}
	if !p.applyTune(tune) {
		return nil, fmt.Errorf("x265: the tune %q is not known", tune)
	}
	return p, nil
}

// applyPreset changes the default settings to the settings of a preset. It returns false if the name is not known.
//
// Parameters:
//   - name: The name of the preset.
func (p *Parameters) applyPreset(name string) bool {
	rate := &p.Rate
	switch name {
	case "", "medium":
	case "ultrafast":
		p.fastPreset(5)
		p.SceneCut, p.Subpel, p.Search = 0, 0, searchDiamond
		p.MaxCUSize, p.MinCUSize, p.BFrames = 32, 16, 3
		p.SAO, p.SignHiding, p.WeightedP = false, false, false
		p.References, p.LimitReferences = 1, 0
		rate.AQStrength, rate.AQMode = 0, aqNone
	case "superfast":
		p.fastPreset(10)
		p.MaxCUSize, p.BFrames, p.Subpel = 32, 3, 1
		p.SAO, p.WeightedP = false, false
		p.References, p.LimitReferences = 1, 0
		rate.AQStrength, rate.AQMode = 0, aqNone
	case "veryfast":
		p.fastPreset(15)
		p.Subpel, p.References = 1, 2
	case "faster":
		p.fastPreset(15)
		p.References = 2
	case "fast":
		p.fastPreset(15)
		p.EarlySkip = false
	case "slow":
		p.LimitReferences, p.EarlySkip, p.IntraInB, p.Rectangular = 3, false, false, true
		p.Lookahead, p.RD, p.RDOQ, p.PsyRDOQ, p.Subpel = 25, 4, 2, 1, 3
		p.Search, p.References, p.LimitModes, p.LookaheadSlices = searchStar, 4, true, 4
	case "slower":
		p.slowPreset(40, 3, 4)
		p.MergeCandidates, p.LimitModes, p.LimitTU = 4, true, 4
	case "veryslow":
		p.slowPreset(40, 3, 4)
		p.MergeCandidates, p.LimitReferences = 5, 0
	case "placebo":
		p.slowPreset(60, 4, 5)
		p.MergeCandidates, p.LimitReferences = 5, 0
		p.SearchRange, p.TransformSkip, p.RecursionSkip = 92, true, 0
	default:
		return false
	}
	return true
}

// fastPreset sets the values that all presets faster than "medium" have.
//
// Parameters:
//   - lookahead: The number of frames in the lookahead.
func (p *Parameters) fastPreset(lookahead int) {
	p.MergeCandidates, p.LimitReferences, p.IntraInB, p.FastIntra = 2, 3, false, true
	p.Lookahead, p.BAdapt, p.RD = lookahead, 0, 2
}

// slowPreset sets the values that all presets slower than "slow" have.
//
// Parameters:
//   - lookahead: The number of frames in the lookahead.
//   - depth: The number of sizes of the transform in a coding unit.
//   - subpel: The quality of the search between the pixels.
func (p *Parameters) slowPreset(lookahead, depth, subpel int) {
	p.EarlySkip, p.WeightedB, p.Asymmetric, p.Rectangular = false, true, true, true
	p.Lookahead, p.BFrames, p.InterDepth, p.IntraDepth = lookahead, 8, depth, depth
	p.RD, p.RDOQ, p.PsyRDOQ, p.Subpel = 6, 2, 1, subpel
	p.Search, p.References, p.LookaheadSlices = searchStar, 5, 0
}

// applyTune changes the settings for a type of content. It returns false if the name is not known.
//
// Parameters:
//   - name: The name of the type. It can be empty.
func (p *Parameters) applyTune(name string) bool {
	rate := &p.Rate
	switch name {
	case "":
	case "psnr":
		rate.AQStrength, p.PsyRD, p.PsyRDOQ = 0, 0, 0
	case "ssim":
		rate.AQMode, p.PsyRD, p.PsyRDOQ = aqAutoVariance, 0, 0
	case "fastdecode", "fast-decode":
		p.Deblock, p.SAO, p.WeightedP, p.WeightedB, p.IntraInB = false, false, false, false, false
	case "zerolatency", "zero-latency":
		p.BAdapt, p.BFrames, p.Lookahead, p.SceneCut, rate.CUTree, p.FrameThreads = 0, 0, 0, 0, false, 1
	case "grain":
		rate.IPFactor, rate.PBFactor, rate.CUTree, rate.AQMode, rate.HEVCAQ = 1.1, 1, false, 0, false
		rate.QPStep, rate.Grain, rate.ConstVBV = 1, true, true
		p.RecursionSkip, p.PsyRD, p.PsyRDOQ, p.SAO = 0, 4, 10, false
	case "animation":
		if p.BFrames+2 < p.Lookahead {
			p.BFrames += 2
		}
		p.PsyRD, rate.AQStrength, p.DeblockBeta, p.DeblockTC = 0.4, 0.4, 1, 1
	case "vmaf": // The C program accepts this name, but it does not change a setting.
	default:
		return false
	}
	return true
}

// ApplyFastFirstPass selects faster tools for a first pass that only writes statistics.
func (p *Parameters) ApplyFastFirstPass() {
	if !p.Rate.StatWrite || p.Rate.StatRead {
		return
	}
	p.References, p.MergeCandidates, p.Rectangular, p.FastIntra, p.Asymmetric = 1, 1, false, true, false
	p.Search, p.Subpel, p.EarlySkip, p.RD = searchDiamond, min(2, p.Subpel), true, min(2, p.RD)
}

// chromaShiftX returns the logarithm of the width of a pixel in the color planes.
//
// Parameters:
//   - format: The format of the color planes.
func chromaShiftX(format int) int { return toInt(format == chroma420 || format == chroma422) }

// chromaShiftY returns the logarithm of the height of a pixel in the color planes.
//
// Parameters:
//   - format: The format of the color planes.
func chromaShiftY(format int) int { return toInt(format == chroma420) }

// log sends a message to the caller.
//
// Parameters:
//   - level: The importance of the message.
//   - format, arguments: The text, as for fmt.Sprintf.
func (p *Parameters) log(level int, format string, arguments ...any) {
	if p.Log != nil && level <= p.LogLevel {
		p.Log(level, fmt.Sprintf(format, arguments...))
	}
}
