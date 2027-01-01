// The checks of the settings of the x265 encoder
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

// Ported to Go from common/param.cpp and encoder/encoder.cpp in x265 4.2, commit e444744c.

package x265

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

// ErrParameters is the error for settings that an encoder cannot use. The messages have the details.
var ErrParameters = errors.New("x265: the settings are not valid")

// maxChromaQPOffset is the largest change of the quantizer for the color planes.
const maxChromaQPOffset = 12

// maxSliceCount is the largest number of slices in a picture.
const maxSliceCount = 15

// checker collects the errors in the settings.
type checker struct {
	params *Parameters
	failed bool
}

// reject sends a message if a condition for an error is true.
//
// Parameters:
//   - wrong: The condition.
//   - message: The message.
func (c *checker) reject(wrong bool, message string) {
	if wrong {
		c.params.log(LogError, "%s", message)
		c.failed = true
	}
}

// inRange sends a message if a value is out of its range.
//
// Parameters:
//   - v: The value.
//   - low, high: The limits.
//   - message: The message.
func inRange[T int | float32 | float64](c *checker, v, low, high T, message string) {
	c.reject(v < low || v > high, message)
}

// validate finds the settings that the encoder cannot use. It also corrects some settings that have no effect.
func (p *Parameters) validate() error {
	c := &checker{params: p}
	c.reject(p.Width*p.Height > 142606336 && !p.AllowNonConformance,
		"Input video resolution exceeds the maximum supported luma samples 142,606,336 (16384x8704) of Level 7.2.")
	c.reject(p.UHDBluray && (p.BitDepth != 10 || p.ColorSpace != chroma420 || p.Interlace != 0),
		"uhd-bd: bit depth, chroma subsample, source picture type must be 10, 4:2:0, progressive")
	c.reject(p.MaxCUSize != 64 && p.MaxCUSize != 32 && p.MaxCUSize != 16, "max cu size must be 16, 32, or 64")
	c.reject(p.BitDepth != 8 && p.BitDepth != 10 && p.BitDepth != 12, "the bit depth must be 8, 10 or 12")
	if c.failed {
		return ErrParameters
	}
	c.checkInput()
	c.checkTools()
	c.checkGroups()
	c.checkRate()
	c.checkDisplay()
	c.checkDolbyVision()
	p.HDR10 = p.HDR10 || p.MasteringDisplay != "" || p.MaxFALL != 0 || p.MaxCLL != 0
	if p.SingleSEI && !(p.RepeatHeaders || p.HRD || p.Info || p.HDR10 || p.IDRRecovery || p.Interlace != 0 || p.TransferPreferred > 1) {
		p.SingleSEI = false
		p.log(LogWarning, "None of the SEI messages are enabled. Disabling Single SEI NAL")
	}
	if c.failed {
		return ErrParameters
	}
	return nil
}

// checkInput examines the settings of the input and the threads.
func (c *checker) checkInput() {
	p := c.params
	lowest := 6 * (p.BitDepth - 8)
	c.reject(p.Slices > 1 && !p.Wavefront, "Multiple-Slices mode must be enable Wavefront Parallel Processing (--wpp)")
	inRange(c, p.Rate.QP, -lowest, qpMaxSpec, "QP exceeds supported range (-QpBDOffsety to 51)")
	c.reject(p.FrameRateNum <= 0 || p.FrameRateDen <= 0, "Frame rate numerator and denominator must be specified")
	inRange(c, p.Interlace, 0, 2, "Interlace mode must be 0 (progressive) 1 (top-field first) or 2 (bottom field first)")
	inRange(c, p.FrameThreads, 0, maxFrameThreads, "frameNumThreads (--frame-threads) must be [0 .. X265_MAX_FRAME_THREADS)")
	c.reject(p.Width < p.MaxCUSize || p.Height < p.MaxCUSize, "Picture size must be at least one CTU")
	if p.ColorSpace < chroma400 || p.ColorSpace > chroma444 {
		c.reject(true, "chroma subsampling must be i400 (4:0:0 monochrome), i420 (4:2:0 default), i422 (4:2:0), i444 (4:4:4)")
		return
	}
	c.reject(p.Width&chromaShiftX(p.ColorSpace) != 0, "Picture width must be an integer multiple of the specified chroma subsampling")
	c.reject(p.Height&chromaShiftY(p.ColorSpace) != 0, "Picture height must be an integer multiple of the specified chroma subsampling")
	inRange(c, p.LogLevel, LogNone, LogFull, "Valid Logging level -1:none 0:error 1:warning 2:info 3:debug 4:full")
	inRange(c, p.PictureHash, 0, 3, "Invalid hash option. Decoded Picture Hash SEI 0: disabled, 1: MD5, 2: CRC, 3: Checksum")
	inRange(c, p.Log2MaxOrder, 4, 16, "Supported range for log2MaxPocLsb is 4 to 16")
	c.reject(p.ConformanceRight < 0, "Conformance Window Right Offset must be 0 or greater")
	c.reject(p.ConformanceBottom < 0, "Conformance Window Bottom Offset must be 0 or greater")
	c.reject(p.Field && p.Interlace != 0 && p.BAdapt == 0, "Adaptive B-frame decision method should be closed for field feature.")
}

// checkTools examines the settings of the tools.
func (c *checker) checkTools() {
	p := c.params
	levels := log2(p.MaxCUSize) - 1 // The number of sizes of a transform in a coding tree unit.
	c.reject(p.MinCUSize != 32 && p.MinCUSize != 16 && p.MinCUSize != 8, "minimim CU size must be 8, 16 or 32")
	c.reject(p.MinCUSize > p.MaxCUSize, "min CU size must be less than or equal to max CU size")
	inRange(c, p.Search, 0, searchFull, "Search method is not supported value (0:DIA 1:HEX 2:UMH 3:HM 4:SEA 5:FULL)")
	c.reject(p.Search == searchSEA, "this version does not support the SEA motion search")
	c.reject(p.SearchRange < 0, "Search Range must be more than 0")
	c.reject(p.SearchRange >= 32768, "Search Range must be less than 32768")
	inRange(c, p.Subpel, 0, 7, "subme must be less than or equal to X265_MAX_SUBPEL_LEVEL (7)")
	inRange(c, p.LimitReferences, 0, 3, "limitReferences must be 0, 1, 2 or 3")
	inRange(c, p.CbOffset, -maxChromaQPOffset, maxChromaQPOffset, "Chroma Cb QP Offset must be -12 to 12")
	inRange(c, p.CrOffset, -maxChromaQPOffset, maxChromaQPOffset, "Chroma Cr QP Offset must be -12 to 12")
	inRange(c, p.InterDepth, 1, 4, "QuadtreeTUMaxDepthInter must be greater than 0 and less than 5")
	inRange(c, p.IntraDepth, 1, 4, "QuadtreeTUMaxDepthIntra must be greater 0 and less than 5")
	c.reject(max(p.InterDepth, p.IntraDepth) > levels,
		"QuadtreeTUMaxDepthInter must be less than or equal to the difference between log2(maxCUSize) and QuadtreeTULog2MinSize plus 1")
	c.reject(p.MaxTUSize != 32 && p.MaxTUSize != 16 && p.MaxTUSize != 8 && p.MaxTUSize != 4, "max TU size must be 4, 8, 16, or 32")
	inRange(c, p.LimitTU, 0, 4, "Invalid limit-tu option, limit-TU must be between 0 and 4")
	inRange(c, p.MergeCandidates, 1, 5, "MaxNumMergeCand must be 1 to 5.")
	inRange(c, p.References, 1, maxReferences, "maxNumReferences must be 1 to 16.")
	inRange(c, p.RD, 1, 6, "RD Level is out of range")
	inRange(c, p.RDOQ, 0, 2, "RDOQ Level is out of range")
	inRange(c, p.DynamicRD, 0, 4, "Dynamic RD strength must be between 0 and 4")
	inRange(c, p.RecursionSkip, 0, recursionSkipEdge, "Invalid Recursion skip mode. Valid modes 0,1,2")
	if p.RecursionSkip == recursionSkipEdge {
		inRange(c, p.EdgeThreshold, 0, 1, "Minimum edge density percentage for a CU should be an integer between 0 to 100")
	}
	inRange(c, p.DeblockTC, -6, 6, "deblocking filter tC offset must be in the range of -6 to +6")
	inRange(c, p.DeblockBeta, -6, 6, "deblocking filter Beta offset must be in the range of -6 to +6")
	inRange(c, p.PsyRD, 0, 5, "Psy-rd strength must be between 0 and 5.0")
	inRange(c, p.PsyRDOQ, 0, 50, "Psy-rdoq strength must be between 0 and 50.0")
	inRange(c, p.RDPenalty, 0, 2, "Valid penalty for 32x32 intra TU in non-I slices. 0:disabled 1:RD-penalty 2:maximum")
	inRange(c, p.NoiseIntra, 0, 2000, "Valid noise reduction range 0 - 2000")
	inRange(c, p.NoiseInter, 0, 2000, "Valid noise reduction range 0 - 2000")
	inRange(c, p.SelectiveSAO, 0, 4, "Invalid SAO tune level. Value must be between 0 and 4 (inclusive)")
}

// checkGroups examines the settings for the types of the frames.
func (c *checker) checkGroups() {
	p := c.params
	c.reject(p.BFrames != 0 && p.BFrames >= p.Lookahead && !p.Rate.StatRead,
		"Lookahead depth must be greater than the max consecutive bframe count")
	c.reject(p.BFrames < 0, "bframe count should be greater than zero")
	c.reject(p.BFrames > maxBFrames, "max consecutive bframe count must be 16 or smaller")
	inRange(c, p.Lookahead, 0, maxLookahead, "Lookahead depth must be less than 256")
	inRange(c, p.LookaheadSlices, 0, 16, "Lookahead slices must between 0 and 16")
	inRange(c, p.BAdapt, 0, 2, "Valid adaptive b scheduling values 0 - none, 1 - fast, 2 - full")
	c.reject(p.SceneCut < 0, "scenecutThreshold must be greater than 0")
	inRange(c, p.SceneCutBias, 0, 100, "scenecut-bias must be between 0 and 100")
	inRange(c, p.RADL, 0, p.BFrames, "radl must be between 0 and bframes")
	c.reject(p.KeyframeMax < -1, "Invalid max IDR period in frames. value should be greater than -1")
	c.reject(p.GOPLookahead < -1, "GOP lookahead must be greater than -1")
	c.reject(p.TemporalLayers > 2, "this version does not support more than 2 temporal layers")
}

// checkRate examines the settings of the rate control.
func (c *checker) checkRate() {
	p, r := c.params, &c.params.Rate
	lowest := float64(-6 * (p.BitDepth - 8))
	inRange(c, r.Method, rateABR, rateCRF, "Rate control mode is out of range")
	inRange(c, r.AQMode, aqNone, aqEdge, "Aq-Mode is out of range")
	inRange(c, r.AQStrength, 0, 3, "Aq-Strength is out of range")
	inRange(c, r.AdaptationRange, 1, 6, "qp adaptation range is out of range")
	inRange(c, r.RateFactor, lowest, qpMaxSpec, "Valid quality based range: -qpBDOffsetY to 51")
	inRange(c, r.RateFactorMax, lowest, qpMaxSpec, "Valid quality based range: -qpBDOffsetY to 51")
	inRange(c, r.RateFactorMin, lowest, qpMaxSpec, "Valid quality based range: -qpBDOffsetY to 51")
	c.reject(r.VBVBufferSize < 0, "Size of the vbv buffer can not be less than zero")
	c.reject(r.VBVMaxBitrate < 0, "Maximum local bit rate can not be less than zero")
	c.reject(r.VBVBufferInit < 0, "Valid initial VBV buffer occupancy must be a fraction 0 - 1, or size in kbits")
	c.reject(p.VBVEnd < 0, "Valid final VBV buffer emptiness must be a fraction 0 - 1, or size in kbits")
	c.reject(p.VBVEndAdjust < 0, "Valid vbv-end-fr-adj must be a fraction 0 - 1")
	c.reject(r.Bitrate < 0, "Target bitrate can not be less than zero")
	inRange(c, r.Compress, 0.5, 1, "qCompress must be between 0.5 and 1.0")
	c.reject(r.Method == rateCQP && r.StatRead, "Constant QP is incompatible with 2pass")
	c.reject(r.StrictCBR && (r.Bitrate <= 0 || r.VBVBufferSize <= 0),
		"Strict-cbr cannot be applied without specifying both target bitrate and vbv bufsize")
	inRange(c, r.QPMax, 0, maxQPMax, "qpmax exceeds supported range (0 to 69)")
	inRange(c, r.QPMin, 0, maxQPMax, "qpmin exceeds supported range (0 to 69)")
	inRange(c, p.MaxAccessUnitSize, 0.5, 1, "Supported factor for controlling max AU size is from 0.5 to 1")
	c.reject(p.DecoderMaxRate < 0, "Invalid Decoder Vbv Maxrate. Value can not be less than zero")
	if p.LiveMultiPass {
		c.reject(!r.StatRead, "Live VBV in multi pass option requires rate control 2 pass to be enabled")
		if !p.hasBuffer() {
			p.LiveMultiPass = false
			p.log(LogWarning, "Live VBV enabled without VBV settings.Disabling live VBV in 2 pass")
		}
	}
}

// checkDisplay examines the settings that tell a decoder how to show the pictures.
func (c *checker) checkDisplay() {
	d := &c.params.Display
	c.reject((d.AspectRatio < 0 || d.AspectRatio > 16) && d.AspectRatio != extendedAspect, "Sample Aspect Ratio must be 0-16 or 255")
	c.reject(d.AspectRatio == extendedAspect && d.SampleWidth <= 0, "Sample Aspect Ratio width must be greater than 0")
	c.reject(d.AspectRatio == extendedAspect && d.SampleHeight <= 0, "Sample Aspect Ratio height must be greater than 0")
	inRange(c, d.VideoFormat, 0, 5, "Video Format must be component, pal, ntsc, secam, mac or unknown")
	c.reject(d.Primaries < 0 || d.Primaries > 12 || d.Primaries == 3, "Color Primaries must be unknown, bt709, bt470m,"+
		" bt470bg, smpte170m, smpte240m, film, bt2020, smpte-st-428, smpte-rp-431 or smpte-eg-432")
	c.reject(d.Transfer < 0 || d.Transfer > 18 || d.Transfer == 3, "Transfer Characteristics must be unknown, bt709, bt470m, bt470bg,"+
		" smpte170m, smpte240m, linear, log100, log316, iec61966-2-4, bt1361e,"+
		" iec61966-2-1, bt2020-10, bt2020-12, smpte-st-2084, smpte-st-428 or arib-std-b67")
	c.reject(d.Matrix < 0 || d.Matrix > 15 || d.Matrix == 3, "Matrix Coefficients must be unknown, bt709, fcc, bt470bg, smpte170m,"+
		" smpte240m, gbr, ycgco, bt2020nc, bt2020c, smpte-st-2085, chroma-nc, chroma-c, ictcp or ipt-pq-c2")
	inRange(c, d.ChromaLocationTop, 0, 5, "Chroma Sample Location Type Top Field must be 0-5")
	inRange(c, d.ChromaLocationBottom, 0, 5, "Chroma Sample Location Type Bottom Field must be 0-5")
	c.reject(min(d.Left, d.Right, d.Top, d.Bottom) < 0, "Default Display Window Offsets must be 0 or greater")
}

// checkDolbyVision examines the settings that the profiles of Dolby Vision need.
func (c *checker) checkDolbyVision() {
	p := c.params
	if p.DolbyProfile == 0 {
		return
	}
	_, known := dolbyProfiles[p.DolbyProfile]
	c.reject(!known, "Unsupported Dolby Vision profile, only profile 5, profile 8.1, profile 8.2 and profile 8.4 enabled")
	c.reject(!p.hasBuffer(), "Dolby Vision requires VBV settings to enable HRD.")
	c.reject(p.BitDepth != 10, "Dolby Vision profile - 5, profile - 8.1, profile - 8.2 and profile - 8.4 are Main10 only")
	c.reject(p.ColorSpace != chroma420,
		"Dolby Vision profile - 5, profile - 8.1, profile - 8.2 and profile - 8.4 requires YCbCr 4:2:0 color space")
	c.reject(p.DolbyProfile == 81 && p.MasteringDisplay == "",
		"Dolby Vision profile - 8.1 requires Mastering display color volume information")
}

// hasBuffer returns true if the rate control must obey the limits of a buffer.
func (p *Parameters) hasBuffer() bool { return p.Rate.VBVBufferSize > 0 && p.Rate.VBVMaxBitrate > 0 }

// configure selects values that depend on other settings, and switches off the tools that cannot operate with the other
// settings. The order of the steps is important.
func (p *Parameters) configure() error {
	p.configureGroups()
	p.configureTools()
	p.configureQuantizer()
	p.configureRefresh()
	p.configureMeasurements()
	if err := p.configureSize(&p.Width, p.ConformanceRight, &p.conformance.right, "right", "width"); err != nil {
		return err
	}
	p.configureDependent()
	if p.UHDBluray {
		p.configureBluray()
	}
	if err := p.configureSize(&p.Height, p.ConformanceBottom, &p.conformance.bottom, "bottom", "height"); err != nil {
		return err
	}
	return p.configureStream()
}

// configureGroups selects the limits for the types of the frames.
func (p *Parameters) configureGroups() {
	if p.KeyframeMax < 0 {
		// The stream has only one key frame.
		p.KeyframeMax, p.SceneCut = infinite, 0
	} else if p.KeyframeMax <= 1 {
		p.KeyframeMax = 1
		p.BAdapt, p.BFrames, p.Lookahead, p.SceneCut, p.References = 0, 0, 0, 0, 1
		p.OpenGOP, p.RepeatHeaders, p.Rate.CUTree, p.IntraRefresh = false, true, false, false
		p.WeightedP, p.WeightedB = false, false
	}
	if p.KeyframeMin == 0 {
		p.KeyframeMin = min(int(float64(p.FrameRateNum)/float64(p.FrameRateDen)), p.KeyframeMax/10)
	}
	p.KeyframeMin = max(1, p.KeyframeMin)
	p.BPyramid = p.BPyramid && p.BFrames != 0
}

// configureTools switches off the tools that the selected quality of the analysis does not have.
func (p *Parameters) configureTools() {
	if p.RDOQ == 0 {
		p.PsyRDOQ = 0
	}
	if p.RD < 3 {
		if p.CULossless {
			p.log(LogWarning, "--cu-lossless disabled, requires --rdlevel 3 or higher")
		}
		if p.TransformSkip {
			p.log(LogWarning, "--tskip disabled, requires --rdlevel 3 or higher")
		}
		p.CULossless, p.TransformSkip = false, false
	}
	if p.RD < 2 {
		if p.Rectangular {
			p.log(LogWarning, "--rect disabled, requires --rdlevel 2 or higher")
		}
		p.PsyRD, p.Rectangular = 0, false
	}
	p.Asymmetric = p.Asymmetric && p.Rectangular
	// With full color planes, a lower quality of the color keeps the balance.
	if p.ColorSpace == chroma444 && p.PsyRD != 0 && p.CbOffset == 0 && p.CrOffset == 0 {
		p.CbOffset, p.CrOffset = maxChromaQPOffset/2, maxChromaQPOffset/2
		p.log(LogWarning, "halving the quality when psy-rd is enabled for 444 input."+
			" Setting cbQpOffset = %d and crQpOffset = %d", p.CbOffset, p.CrOffset)
	}
}

// configureQuantizer selects the settings for the changes of the quantizer in a frame.
func (p *Parameters) configureQuantizer() {
	r := &p.Rate
	if p.Lossless {
		// The quantizer 4 gives better factors for the decisions than the quantizer 0.
		r.Method, r.QP = rateCQP, 4
		p.SSIM, p.PSNR = false, false
	}
	if r.Method == rateCQP {
		r.AQMode, r.AQStrength, r.HEVCAQ, r.Bitrate, r.CUTree, p.AQMotion = aqNone, 0, false, 0, false, false
	}
	if r.AQMode == aqNone && r.CUTree {
		r.AQMode, r.AQStrength = aqVariance, 0
	}
	if p.Lookahead == 0 && r.CUTree && !r.StatRead {
		p.log(LogWarning, "cuTree disabled, requires lookahead to be enabled")
		r.CUTree = false
	}
	if p.MaxTUSize > p.MaxCUSize {
		p.log(LogWarning, "Max TU size should be less than or equal to max CU size, setting max TU size = %d", p.MaxCUSize)
		p.MaxTUSize = p.MaxCUSize
	}
	if r.AQStrength == 0 && !r.CUTree {
		r.AQMode, r.HEVCAQ = aqNone, false
	}
	if r.AQMode == aqNone && !r.CUTree {
		r.AQStrength = 0
	}
	if r.HEVCAQ && r.AQMode != aqNone {
		p.log(LogWarning, "hevc-aq enabled, disabling other aq-modes")
	}
	if p.TotalFrames != 0 && r.StrictCBR && float32(p.TotalFrames) <= 2*float32(p.FrameRateNum)/float32(p.FrameRateDen) {
		p.Lookahead = p.TotalFrames
	}
}

// configureRefresh selects the settings for a periodic refresh, and the settings of the loop filter.
func (p *Parameters) configureRefresh() {
	if p.IntraRefresh {
		if p.References > 1 {
			p.log(LogWarning, "Max References > 1 + intra-refresh is not supported , setting max num references = 1")
			p.References = 1
		}
		if p.BPyramid && p.BFrames != 0 {
			p.log(LogWarning, "B pyramid cannot be enabled when max references is 1, Disabling B pyramid")
		}
		p.BPyramid = false
		if p.OpenGOP {
			p.log(LogWarning, "Open Gop disabled, Intra Refresh is not compatible with openGop")
			p.OpenGOP = false
		}
		p.log(LogWarning, "Scenecut is disabled when Intra Refresh is enabled")
		if columns := (p.Width + p.MaxCUSize - 1) / p.MaxCUSize; columns-1 > p.KeyframeMax {
			p.log(LogWarning, "Keyint value is very low.It leads to frequent intra refreshes, can be almost every frame."+
				"Prefered use case would be high keyint value or an API call to refresh when necessary")
		}
	}
	if p.SelectiveSAO != 0 && !p.SAO {
		p.SAO = true
		p.log(LogWarning, "SAO turned ON when selective-sao is ON")
	}
	if p.SelectiveSAO == 0 && p.SAO {
		p.SelectiveSAO = 4
	}
	if p.Interlace != 0 {
		p.log(LogWarning, "Support for interlaced video is experimental")
	}
	if p.Rate.RateFactorMin > p.Rate.RateFactor {
		p.log(LogWarning, "CRF min must be less than CRF")
		p.Rate.RateFactorMin = 0
	}
	if p.TemporalLayers == 1 {
		p.TemporalLayers = 0
		p.log(LogWarning, "No support for temporal sublayers less than 2; Disabling temporal layers")
	}
}

// configureMeasurements selects the scales of some settings and examines the settings of the measurements.
func (p *Parameters) configureMeasurements() {
	p.BBias = clip3(-90, 100, p.BBias)
	p.SceneCutBias /= 100
	if p.LogLevel < LogInfo {
		p.PSNR, p.SSIM = false, false
	}
	if p.PSNR || p.SSIM {
		name := ""
		switch {
		case p.PsyRD != 0 || p.PsyRDOQ != 0:
			name = "ssim"
			if p.PSNR {
				name = "psnr"
			}
			p.log(LogWarning, "--%s used with psy on: results will be invalid!", name)
		case p.Rate.AQMode == aqNone && p.SSIM:
			name = "ssim"
			p.log(LogWarning, "--ssim used with AQ off: results will be invalid!")
		case p.Rate.AQStrength > 0 && p.PSNR:
			name = "psnr"
			p.log(LogWarning, "--psnr used with AQ on: results will be invalid!")
		}
		if name != "" {
			p.log(LogWarning, "--tune %s should be used if attempting to benchmark %s!", name, name)
		}
	}
	p.SAONonDeblocked = p.SAONonDeblocked && p.SAO
	p.TransformSkipFast = p.TransformSkipFast && p.TransformSkip
	p.LimitSAO = p.LimitSAO && p.SAO
}

// configureSize makes a side of the picture a multiple of the smallest coding unit.
//
// Parameters:
//   - size: The size of the side.
//   - wanted: The number of pixels that the caller wants to hide, or 0.
//   - hidden: It gets the number of pixels that a decoder must hide.
//   - name, side: The names for the message.
func (p *Parameters) configureSize(size *int, wanted int, hidden *int, name, side string) error {
	rest := *size & (p.MinCUSize - 1)
	switch {
	case wanted != 0 && (*size+wanted)&(p.MinCUSize-1) != 0:
		return fmt.Errorf("x265: Incompatible conformance window %s offset."+
			" This when added to the source %s should be a multiple of minCUSize", name, side)
	case wanted != 0:
		*hidden = wanted
	case rest != 0:
		*hidden = p.MinCUSize - rest
	default:
		return nil
	}
	*size += *hidden
	p.conformance.enabled = true
	return nil
}

// configureDependent switches off the tools that need other tools, and limits the size of the groups for the quantizer.
func (p *Parameters) configureDependent() {
	r := &p.Rate
	if p.RDRefine && (p.RD < 5 || r.AQMode == aqNone) {
		p.RDRefine = false
		p.log(LogWarning, "--rd-refine disabled, requires RD level > 4 and adaptive quant")
	}
	if p.OptimizeDeltaQP && p.RD < 5 {
		p.OptimizeDeltaQP = false
		p.log(LogWarning, "--opt-cu-delta-qp disabled, requires RD level > 4")
	}
	if p.LimitTU != 0 && p.InterDepth < 2 {
		p.LimitTU = 0
		p.log(LogWarning, "limit-tu disabled, requires tu-inter-depth > 1")
	}
	if p.Lossless || r.AQMode == aqNone && !p.hasBuffer() && !p.AQMotion {
		r.QuantGroupSize = p.MaxCUSize
	} else {
		if lowest := max(8, p.MinCUSize); r.QuantGroupSize < lowest {
			r.QuantGroupSize = lowest
			p.log(LogWarning, "QGSize should be greater than or equal to 8 and minCUSize, setting QGSize = %d", lowest)
		}
		if r.QuantGroupSize > p.MaxCUSize {
			r.QuantGroupSize = p.MaxCUSize
			p.log(LogWarning, "QGSize should be less than or equal to maxCUSize, setting QGSize = %d", p.MaxCUSize)
		}
	}
	if p.DynamicRD != 0 && (!p.hasBuffer() || r.AQMode == aqNone || p.RD > 4) {
		p.DynamicRD = 0
		p.log(LogWarning, "Dynamic-rd disabled, requires RD <= 4, VBV and aq-mode enabled")
	}
}

// configureBluray selects the settings that a disc with ultra high definition needs.
func (p *Parameters) configureBluray() {
	d := &p.Display
	p.AccessUnitDelimiters, d.AspectRatio, p.HRD = true, 1, true
	if p.Level != 0 && p.Level != 51 {
		p.log(LogWarning, "uhd-bd: Wrong level specified, UHD Bluray mandates Level 5.1")
	}
	p.Level = 51
	for _, rule := range []struct {
		setting *bool
		value   bool
		message string
	}{
		{&p.HighTier, true, "Turning on high tier"},
		{&p.RepeatHeaders, true, "Turning on repeat-headers"},
		{&p.OpenGOP, false, "Turning off open GOP"},
		{&p.IntraRefresh, false, "turning off intra-refresh"},
	} {
		if *rule.setting != rule.value {
			p.log(LogWarning, "uhd-bd: %s", rule.message)
			*rule.setting = rule.value
		}
	}
	if p.KeyframeMin != 1 {
		p.log(LogWarning, "uhd-bd: keyframeMin is always 1")
		p.KeyframeMin = 1
	}
	if rate := (p.FrameRateNum + p.FrameRateDen - 1) / p.FrameRateDen; p.KeyframeMax > rate {
		p.log(LogWarning, "uhd-bd: reducing keyframeMax to %d", rate)
		p.KeyframeMax = rate
	}
	if p.References > 6 {
		p.log(LogWarning, "uhd-bd: reducing references to 6")
		p.References = 6
	}
	if p.TemporalLayers != 0 {
		p.log(LogWarning, "uhd-bd: Turning off temporal layering")
		p.TemporalLayers = 0
	}
	c := &checker{params: p}
	c.reject(d.Primaries != 1 && d.Primaries != 9, "uhd-bd: colour primaries should be either BT.709 or BT.2020")
	if d.Primaries == 9 {
		d.ChromaLocationPresent, d.ChromaLocationTop, d.ChromaLocationBottom = true, 2, 2
	}
	c.reject(d.Transfer != 1 && d.Transfer != 14 && d.Transfer != 16,
		"uhd-bd: transfer characteristics supported are BT.709, BT.2020-10 or SMPTE ST.2084")
	c.reject(d.Matrix != 1 && d.Matrix != 9, "uhd-bd: matrix coeffs supported are either BT.709 or BT.2020")
	c.reject(p.Width != 1920 && p.Width != 3840 || p.Height != 1080 && p.Height != 2160,
		"uhd-bd: Supported resolutions are 1920x1080 and 3840x2160")
	if c.failed {
		p.UHDBluray = false
		p.log(LogError, "uhd-bd: Disabled")
	}
}

// configureStream selects the number of slices, the description of the colors, and the values that come from the sizes.
func (p *Parameters) configureStream() error {
	if p.Slices < 1 {
		p.log(LogWarning, "maxSlices can not be less than 1, force set to 1")
		p.Slices = 1
	}
	if limit := min((p.Height+p.MaxCUSize-1)/p.MaxCUSize, maxSliceCount); p.Slices > limit {
		p.log(LogWarning, "maxSlices can not be more than min(rows, MAX_NAL_UNITS-1), force set to %d", limit)
		p.Slices = limit
	}
	d := &p.Display
	if p.HDR10Optimize && (p.ColorSpace != chroma420 || p.BitDepth != 10 || d.Primaries != 9 || d.Transfer != 16 || d.Matrix != 9) {
		p.log(LogError, "Recommended Settings for HDR10-opt: colour primaries should be BT.2020, transfer characteristics"+
			" should be SMPTE ST.2084, matrix coeffs should be BT.2020, the input video should be 10 bit 4:2:0. Disabling hdr10-opt.")
		p.HDR10Optimize = false
	}
	if p.SignalTypePreset != "" {
		if err := p.applySignalPreset(); err != nil {
			return err
		}
	}
	if (p.HDR10Optimize || p.HDR10) && !p.RepeatHeaders {
		p.RepeatHeaders = true
		p.log(LogWarning, "Turning on repeat-headers for HDR compatibility")
	}
	if p.RADL != 0 && p.OpenGOP {
		p.RADL = 0
		p.log(LogWarning, "Radl requires closed gop structure. Disabling radl.")
	}
	if p.CRA && p.KeyframeMax > 1 {
		return fmt.Errorf("x265: --cra-nal works only with keyint 1, but given keyint = %d", p.KeyframeMax)
	}
	if p.DolbyProfile != 0 {
		p.applyDolbyVision()
	}
	return nil
}

// selectSizes calculates the values that come from the sizes of the blocks.
func (p *Parameters) selectSizes() {
	p.log2CUSize = log2(p.MaxCUSize)
	p.cuDepth, p.unitDepth = p.log2CUSize-log2(p.MinCUSize), p.log2CUSize-log2UnitSize
	p.partitions = 1 << (2 * p.unitDepth)
}

// signalPreset is the description of the colors for a standard.
type signalPreset struct {
	primaries, transfer, matrix int
	full                        bool
	location                    int // The position of the color samples, or -1.
	volumes                     bool
}

// signalPresets has the names of the standards.
var signalPresets = map[string]signalPreset{
	"BT601_525":       {6, 6, 6, false, 0, false},
	"BT601_626":       {5, 6, 5, false, 0, false},
	"BT709_YCC":       {1, 1, 1, false, 0, false},
	"BT709_RGB":       {1, 1, 0, false, -1, false},
	"BT2020_YCC_NCL":  {9, 14, 1, false, 2, false},
	"BT2020_RGB":      {9, 16, 9, false, -1, false},
	"BT2100_PQ_YCC":   {9, 16, 9, false, 2, true},
	"BT2100_PQ_ICTCP": {9, 16, 14, false, 2, true},
	"BT2100_PQ_RGB":   {9, 16, 0, false, -1, true},
	"BT2100_HLG_YCC":  {9, 18, 9, false, 2, false},
	"BT2100_HLG_RGB":  {9, 18, 0, false, -1, false},
	"FR709_RGB":       {1, 1, 0, true, -1, false},
	"FR2020_RGB":      {9, 14, 0, true, -1, false},
	"FRP3D65_YCC":     {12, 1, 6, true, 1, false},
}

// colorVolumes has the descriptions of standard displays.
var colorVolumes = map[string]string{
	"P3D65x1000n0005": "G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(10000000,5)",
	"P3D65x4000n005":  "G(13250,34500)B(7500,3000)R(34000,16000)WP(15635,16450)L(40000000,50)",
	"BT2100x108n0005": "G(8500,39850)B(6550,2300)R(34000,146000)WP(15635,16450)L(10000000,1)",
}

// applySignalPreset sets the description of the colors from the name of a standard.
func (p *Parameters) applySignalPreset() error {
	name, volume, _ := strings.Cut(p.SignalTypePreset, ":")
	preset, found := signalPresets[name]
	if !found {
		return errors.New("x265: Incorrect system-id, aborting")
	}
	d := &p.Display
	d.SignalTypePresent, d.ColorPresent, d.ChromaLocationPresent = true, true, preset.location >= 0
	d.Primaries, d.Transfer, d.Matrix, d.FullRange = preset.primaries, preset.transfer, preset.matrix, preset.full
	d.ChromaLocationTop, d.ChromaLocationBottom = max(0, preset.location), max(0, preset.location)
	if volume == "" {
		return nil
	}
	if !preset.volumes {
		return errors.New("x265: Color-volume is not supported with the given system-id, aborting")
	}
	p.HDR10 = true
	if p.MasteringDisplay, found = colorVolumes[volume]; !found {
		return errors.New("x265: Incorrect color-volume, aborting")
	}
	return nil
}

// dolbyProfiles has the description of the colors for the profiles of Dolby Vision.
var dolbyProfiles = map[int]signalPreset{
	50: {9, 16, 15, true, 0, false},
	81: {9, 16, 9, false, 0, false},
	82: {1, 1, 1, false, 0, false},
	84: {9, 18, 9, false, 0, false},
}

// applyDolbyVision sets the values that a profile of Dolby Vision needs.
func (p *Parameters) applyDolbyVision() {
	preset, d := dolbyProfiles[p.DolbyProfile], &p.Display
	p.HRD, p.AccessUnitDelimiters, p.AnnexB = true, true, true
	d.SignalTypePresent, d.ColorPresent, d.VideoFormat = true, true, 5
	d.FullRange, d.Primaries, d.Transfer, d.Matrix = preset.full, preset.primaries, preset.transfer, preset.matrix
	switch p.DolbyProfile {
	case 81:
		p.HDR10, p.EmitCLL = true, true
	case 50:
		p.CrOffset = 3
	}
}

// loadFactors selects the factors for the decisions of the encoder. A file can replace the standard factors.
func (p *Parameters) loadFactors() error {
	p.costs = standardCosts[(p.BitDepth-8)/2]
	if p.Rate.LambdaFile == "" {
		return nil
	}
	file, err := os.Open(p.Rate.LambdaFile)
	if err != nil {
		return err
	}
	defer file.Close()
	var values []float64
	lines := bufio.NewScanner(file)
	for lines.Scan() {
		text, _, _ := strings.Cut(lines.Text(), "#")
		for _, field := range strings.FieldsFunc(text, func(r rune) bool { return r == ' ' || r == ',' }) {
			var v float64
			if scanExact(field, "%g", &v) == nil {
				values = append(values, v)
			}
		}
	}
	if err := lines.Err(); err != nil {
		return err
	}
	costs := new(costTables)
	first := len(costs.lambda)
	switch count := first + len(costs.lambda2); {
	case len(values) < count:
		return errors.New("x265: lambda file is incomplete")
	case len(values) > count:
		return errors.New("x265: lambda file contains too many values")
	}
	copy(costs.lambda[:], values[:first])
	copy(costs.lambda2[:], values[first:])
	p.costs = costs
	return nil
}
