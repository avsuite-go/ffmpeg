// The texts with the settings of the x265 encoder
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

// Ported to Go from common/param.cpp in x265 4.2, commit e444744c.

package x265

import (
	"fmt"
	"math/bits"
	"strings"
)

// These values describe the version of x265 that this port follows. The stream has them in the message with the settings.
const (
	buildNumber = 216
	versionText = "4.2"
)

// describer makes a text with the settings of the encoder.
type describer struct{ strings.Builder }

// add writes a setting with a value.
//
// Parameters:
//   - format, values: The text, as for fmt.Sprintf.
func (d *describer) add(format string, values ...any) { fmt.Fprintf(d, " "+format, values...) }

// flag writes a condition.
//
// Parameters:
//   - v: The condition.
//   - name: The name.
func (d *describer) flag(v bool, name string) {
	if v {
		d.add("%s", name)
	} else {
		d.add("no-%s", name)
	}
}

// flags writes some conditions that are always false, because this port does not have the functions.
//
// Parameters:
//   - names: The names.
func (d *describer) flags(names ...string) {
	for _, name := range names {
		d.flag(false, name)
	}
}

// buildInfo returns a text about the program and the number of bits of a pixel.
func (p *Parameters) buildInfo() string {
	return fmt.Sprintf("[Go][%d bit] %dbit", bits.UintSize, p.BitDepth)
}

// describe returns a text with all settings. The stream and the file with the statistics have it. It has the same order
// and the same format as the text from the C program.
func (p *Parameters) describe() string {
	d := new(describer)
	d.WriteString("cpuid=0")
	p.describeStream(d)
	p.describeGroups(d)
	p.describeTools(d)
	p.describeRate(d)
	p.describeDisplay(d)
	p.describeOthers(d)
	return d.String()
}

// describeStream writes the settings of the input and the stream.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeStream(d *describer) {
	d.add("frame-threads=%d", p.FrameThreads)
	if p.Pools != "" {
		d.add("numa-pools=%s", p.Pools)
	}
	d.flag(p.Wavefront, "wpp")
	d.flags("pmode", "pme")
	d.flag(p.PSNR, "psnr")
	d.flag(p.SSIM, "ssim")
	d.add("log-level=%d bitdepth=%d input-csp=%d", p.LogLevel, p.BitDepth, p.ColorSpace)
	d.add("fps=%d/%d", p.FrameRateNum, p.FrameRateDen)
	d.add("input-res=%dx%d", p.Width-p.conformance.right, p.Height-p.conformance.bottom)
	d.add("interlace=%d total-frames=%d level-idc=%d", p.Interlace, p.TotalFrames, p.Level)
	d.add("high-tier=%d uhd-bd=%d ref=%d", toInt(p.HighTier), toInt(p.UHDBluray), p.References)
	d.flag(p.AllowNonConformance, "allow-non-conformance")
	d.flag(p.RepeatHeaders, "repeat-headers")
	d.flag(p.AnnexB, "annexb")
	d.flag(p.AccessUnitDelimiters, "aud")
	d.flag(p.EndOfBitstream, "eob")
	d.flag(p.EndOfSequence, "eos")
	d.flag(p.HRD, "hrd")
	d.flag(p.Info, "info")
	d.add("hash=%d temporal-layers=%d", p.PictureHash, p.TemporalLayers)
}

// describeGroups writes the settings for the types of the frames.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeGroups(d *describer) {
	d.flag(p.OpenGOP, "open-gop")
	d.add("min-keyint=%d keyint=%d gop-lookahead=%d", p.KeyframeMin, p.KeyframeMax, p.GOPLookahead)
	d.add("bframes=%d b-adapt=%d", p.BFrames, p.BAdapt)
	d.flag(p.BPyramid, "b-pyramid")
	d.add("bframe-bias=%d rc-lookahead=%d", p.BBias, p.Lookahead)
	d.add("lookahead-slices=%d scenecut=%d", p.LookaheadSlices, p.SceneCut)
	d.flags("hist-scenecut")
	d.add("radl=%d", p.RADL)
	d.flag(p.HRDConcatenate, "splice")
	d.flag(p.IntraRefresh, "intra-refresh")
}

// describeTools writes the settings of the tools.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeTools(d *describer) {
	d.add("ctu=%d min-cu-size=%d", p.MaxCUSize, p.MinCUSize)
	d.flag(p.Rectangular, "rect")
	d.flag(p.Asymmetric, "amp")
	d.add("max-tu-size=%d tu-inter-depth=%d tu-intra-depth=%d", p.MaxTUSize, p.InterDepth, p.IntraDepth)
	d.add("limit-tu=%d rdoq-level=%d dynamic-rd=%.2f", p.LimitTU, p.RDOQ, p.DynamicRD)
	d.flag(p.SSIMRD, "ssim-rd")
	d.flag(p.SignHiding, "signhide")
	d.flag(p.TransformSkip, "tskip")
	d.add("nr-intra=%d nr-inter=%d", p.NoiseIntra, p.NoiseInter)
	d.flag(p.ConstrainedIntra, "constrained-intra")
	d.flag(p.StrongIntraSmoothing, "strong-intra-smoothing")
	d.add("max-merge=%d limit-refs=%d", p.MergeCandidates, p.LimitReferences)
	d.flag(p.LimitModes, "limit-modes")
	d.add("me=%d subme=%d merange=%d", p.Search, p.Subpel, p.SearchRange)
	d.flag(p.TemporalPrediction, "temporal-mvp")
	d.flags("frame-dup", "hme")
	d.flag(p.WeightedP, "weightp")
	d.flag(p.WeightedB, "weightb")
	d.flag(p.SearchInSource, "analyze-src-pics")
	d.flag(p.Deblock, "deblock")
	if p.Deblock {
		fmt.Fprintf(d, "=%d:%d", p.DeblockTC, p.DeblockBeta)
	}
	d.flag(p.SAO, "sao")
	d.flag(p.SAONonDeblocked, "sao-non-deblock")
	d.add("rd=%d selective-sao=%d", p.RD, p.SelectiveSAO)
	d.flag(p.EarlySkip, "early-skip")
	d.flag(p.RecursionSkip != 0, "rskip")
	if p.RecursionSkip == recursionSkipEdge {
		d.add("rskip-edge-threshold=%f", p.EdgeThreshold)
	}
	d.flag(p.FastIntra, "fast-intra")
	d.flag(p.TransformSkipFast, "tskip-fast")
	d.flag(p.CULossless, "cu-lossless")
	d.flag(p.IntraInB, "b-intra")
	d.flag(p.SplitSkip, "splitrd-skip")
	d.add("rdpenalty=%d psy-rd=%.2f psy-rdoq=%.2f", p.RDPenalty, p.PsyRD, p.PsyRDOQ)
	d.flag(p.RDRefine, "rd-refine")
	d.flag(p.Lossless, "lossless")
	d.add("cbqpoffs=%d crqpoffs=%d", p.CbOffset, p.CrOffset)
}

// describeRate writes the settings of the rate control.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeRate(d *describer) {
	r := &p.Rate
	switch {
	case r.Method == rateCRF:
		d.add("rc=crf crf=%.1f", r.RateFactor)
	case r.Method == rateCQP:
		d.add("rc=cqp qp=%d", r.QP)
	case r.Bitrate == r.VBVMaxBitrate:
		d.add("rc=cbr bitrate=%d", r.Bitrate)
	default:
		d.add("rc=abr bitrate=%d", r.Bitrate)
	}
	if r.Method != rateCQP {
		d.add("qcomp=%.2f qpstep=%d", r.Compress, r.QPStep)
		d.add("stats-write=%d stats-read=%d", toInt(r.StatWrite), toInt(r.StatRead))
		if r.StatRead {
			d.add("cplxblur=%.1f qblur=%.1f", r.ComplexityBlur, r.QBlur)
		} else if r.StatWrite {
			d.flag(r.SlowFirstPass, "slow-firstpass")
		}
	}
	if r.Method != rateCQP && r.VBVBufferSize != 0 {
		d.add("vbv-maxrate=%d vbv-bufsize=%d vbv-init=%.1f", r.VBVMaxBitrate, r.VBVBufferSize, r.VBVBufferInit)
		d.add("min-vbv-fullness=%.1f max-vbv-fullness=%.1f", p.MinVBVFullness, p.MaxVBVFullness)
		if p.VBVEnd != 0 {
			d.add("vbv-end=%.1f vbv-end-fr-adj=%.1f", p.VBVEnd, p.VBVEndAdjust)
		}
		if r.Method == rateCRF {
			d.add("crf-max=%.1f crf-min=%.1f", r.RateFactorMax, r.RateFactorMin)
		}
	}
	if r.Method != rateCQP || r.QP != 0 {
		d.add("ipratio=%.2f", r.IPFactor)
		if p.BFrames != 0 {
			d.add("pbratio=%.2f", r.PBFactor)
		}
	}
	d.add("aq-mode=%d aq-strength=%.2f", r.AQMode, r.AQStrength)
	d.flag(r.CUTree, "cutree")
	d.add("zone-count=%d", len(r.Zones))
	for _, z := range r.Zones {
		d.add("zones: start-frame=%d end-frame=%d", z.Start, z.End)
		if z.ForceQP {
			d.add("qp=%d", z.QP)
		} else {
			d.add("bitrate-factor=%f", z.BitrateFactor)
		}
	}
	d.flag(r.StrictCBR, "strict-cbr")
	d.add("qg-size=%d", r.QuantGroupSize)
	d.flag(r.Grain, "rc-grain")
	d.add("qpmax=%d qpmin=%d", r.QPMax, r.QPMin)
	d.flag(r.ConstVBV, "const-vbv")
}

// describeDisplay writes the settings that tell a decoder how to show the pictures.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeDisplay(d *describer) {
	v := &p.Display
	d.add("sar=%d", v.AspectRatio)
	if v.AspectRatio == extendedAspect {
		d.add("sar-width : sar-height=%d:%d", v.SampleWidth, v.SampleHeight)
	}
	d.add("overscan=%d", toInt(v.OverscanInfoPresent))
	if v.OverscanInfoPresent {
		d.add("overscan-crop=%d", toInt(v.OverscanAppropriate))
	}
	d.add("videoformat=%d range=%d", v.VideoFormat, toInt(v.FullRange))
	d.add("colorprim=%d transfer=%d colormatrix=%d", v.Primaries, v.Transfer, v.Matrix)
	d.add("chromaloc=%d", toInt(v.ChromaLocationPresent))
	if v.ChromaLocationPresent {
		d.add("chromaloc-top=%d chromaloc-bottom=%d", v.ChromaLocationTop, v.ChromaLocationBottom)
	}
	d.add("display-window=%d", toInt(v.DisplayWindow))
	if v.DisplayWindow {
		d.add("left=%d top=%d right=%d bottom=%d", v.Left, v.Top, v.Right, v.Bottom)
	}
	if p.MasteringDisplay != "" {
		d.add("master-display=%s", p.MasteringDisplay)
	}
	if p.EmitCLL {
		d.add("cll=%d,%d", p.MaxCLL, p.MaxFALL)
	}
	d.add("min-luma=%d max-luma=%d", p.MinLuma, p.MaxLuma)
}

// describeOthers writes the other settings. Some of them always have the same value, because this port does not have the
// functions.
//
// Parameters:
//   - d: It gets the text.
func (p *Parameters) describeOthers(d *describer) {
	d.add("log2-max-poc-lsb=%d", p.Log2MaxOrder)
	d.flag(p.TimingInfo, "vui-timing-info")
	d.flag(p.HRDInfo, "vui-hrd-info")
	d.add("slices=%d", p.Slices)
	d.flag(p.OptimizeQP, "opt-qp-pps")
	d.flag(p.OptimizeReferences, "opt-ref-list-length-pps")
	d.flag(p.MultiPassReferenceSet, "multi-pass-opt-rps")
	d.add("scenecut-bias=%.2f", p.SceneCutBias)
	d.flag(p.OptimizeDeltaQP, "opt-cu-delta-qp")
	d.flag(p.AQMotion, "aq-motion")
	d.flag(p.HDR10, "hdr10")
	d.flag(p.HDR10Optimize, "hdr10-opt")
	d.flags("dhdr10-opt")
	d.flag(p.IDRRecovery, "idr-recovery-sei")
	d.add("analysis-reuse-level=0 analysis-save-reuse-level=0 analysis-load-reuse-level=0 scale-factor=0")
	d.add("refine-intra=0 refine-inter=0 refine-mv=1 refine-ctu-distortion=0")
	d.flag(p.LimitSAO, "limit-sao")
	d.add("ctu-info=0")
	d.flag(p.LowPassDCT, "lowpass-dct")
	d.add("refine-analysis-type=0 copy-pic=1 max-ausize-factor=%.1f", p.MaxAccessUnitSize)
	d.flags("dynamic-refine")
	d.flag(p.SingleSEI, "single-sei")
	d.flag(p.Rate.HEVCAQ, "hevc-aq")
	d.flags("svt")
	d.flag(p.Field, "field")
	d.add("qp-adaptation-range=%.2f scenecut-aware-qp=0", p.Rate.AdaptationRange)
	// The C program does not write a space before the next name.
	fmt.Fprintf(d, "conformance-window-offsets right=%d bottom=%d", p.ConformanceRight, p.ConformanceBottom)
	d.add("decoder-max-rate=%d", p.DecoderMaxRate)
	d.flag(p.LiveMultiPass, "vbv-live-multi-pass")
	d.flags("mcstf", "sbrc", "frame-rc")
}

// showSettings sends the most important settings as messages.
func (p *Parameters) showSettings() {
	info := func(name, format string, values ...any) {
		p.log(LogInfo, "%-36s: %s", name, fmt.Sprintf(format, values...))
	}
	state := map[bool]string{false: "off", true: "on"}
	r := &p.Rate
	if p.Interlace != 0 {
		info("Interlaced field inputs", "%s", interlaceNames[p.Interlace])
	}
	info("Coding QT: max CU size, min CU size", "%d / %d", p.MaxCUSize, p.MinCUSize)
	info("Residual QT: max TU size, max depth", "%d / %d inter / %d intra", p.MaxTUSize, p.InterDepth, p.IntraDepth)
	info("ME / range / subpel / merge", "%s / %d / %d / %d", searchNames[p.Search], p.SearchRange, p.Subpel, p.MergeCandidates)
	if p.KeyframeMax == infinite {
		info("Keyframe min / max / scenecut", "disabled")
	} else if p.SceneCut != 0 {
		info("Keyframe min / max / scenecut / bias  ", "%d / %d / %d / %.2f ", p.KeyframeMin, p.KeyframeMax, p.SceneCut, p.SceneCutBias*100)
	}
	if p.CbOffset != 0 || p.CrOffset != 0 {
		info("Cb/Cr QP Offset", "%d / %d", p.CbOffset, p.CrOffset)
	}
	if p.RDPenalty != 0 {
		info("Intra 32x32 TU penalty type", "%d", p.RDPenalty)
	}
	info("Lookahead / bframes / badapt", "%d / %d / %d", p.Lookahead, p.BFrames, p.BAdapt)
	info("b-pyramid / weightp / weightb", "%d / %d / %d", toInt(p.BPyramid), toInt(p.WeightedP), toInt(p.WeightedB))
	info("References / ref-limit  cu / depth", "%d / %s / %s", p.References, state[p.LimitReferences&limitReferencesCU != 0],
		state[p.LimitReferences&limitReferencesDepth != 0])
	if r.AQMode != 0 {
		info("AQ: mode / str / qg-size / cu-tree", "%d / %0.1f / %d / %d", r.AQMode, r.AQStrength, r.QuantGroupSize, toInt(r.CUTree))
	}
	switch {
	case p.Lossless:
		info("Rate Control", "Lossless")
	case r.Method == rateABR:
		info("Rate Control / qCompress", "ABR-%d kbps / %0.2f", r.Bitrate, r.Compress)
	case r.Method == rateCQP:
		info("Rate Control", "CQP-%d", r.QP)
	default:
		info("Rate Control / qCompress", "CRF-%0.1f / %0.2f", r.RateFactor, r.Compress)
	}
	if r.VBVBufferSize != 0 {
		info("VBV/HRD buffer / max-rate / init", "%d / %d / %.3f", r.VBVBufferSize, r.VBVMaxBitrate, r.VBVBufferInit)
	}
	p.showTools()
}

// showTools sends messages with the names of the tools that are on. A name that makes a line too long starts a new message.
func (p *Parameters) showTools() {
	const limit = 80 - len("x265 [info]: tools: ")
	line := ""
	tool := func(on bool, format string, values ...any) {
		if !on {
			return
		}
		name := fmt.Sprintf(format, values...)
		if len(line)+len(name) >= limit {
			p.log(LogInfo, "tools:%s", line)
			line = ""
		}
		line += " " + name
	}
	tool(p.Rectangular, "rect")
	tool(p.Asymmetric, "amp")
	tool(p.LimitModes, "limit-modes")
	tool(true, "rd=%d", p.RD)
	tool(p.DynamicRD != 0, "dynamic-rd=%.2f", p.DynamicRD)
	tool(p.SSIMRD, "ssim-rd")
	tool(p.PsyRD != 0, "psy-rd=%.2f", p.PsyRD)
	tool(p.RDOQ != 0, "rdoq=%d", p.RDOQ)
	tool(p.PsyRDOQ != 0, "psy-rdoq=%.2f", p.PsyRDOQ)
	tool(p.RDRefine, "rd-refine")
	tool(p.EarlySkip, "early-skip")
	tool(p.RecursionSkip != 0, "rskip mode=%d", p.RecursionSkip)
	tool(p.RecursionSkip == recursionSkipEdge, "rskip-edge-threshold=%.2f", p.EdgeThreshold)
	tool(p.SplitSkip, "splitrd-skip")
	tool(p.NoiseIntra != 0, "nr-intra=%d", p.NoiseIntra)
	tool(p.NoiseInter != 0, "nr-inter=%d", p.NoiseInter)
	tool(p.TransformSkipFast, "tskip-fast")
	tool(!p.TransformSkipFast && p.TransformSkip, "tskip")
	tool(p.LimitTU != 0, "limit-tu=%d", p.LimitTU)
	tool(p.CULossless, "cu-lossless")
	tool(p.SignHiding, "signhide")
	tool(p.TemporalPrediction, "tmvp")
	tool(p.ConstrainedIntra, "cip")
	tool(p.IntraInB, "b-intra")
	tool(p.FastIntra, "fast-intra")
	tool(p.StrongIntraSmoothing, "strong-intra-smoothing")
	tool(p.LookaheadSlices != 0, "lslices=%d", p.LookaheadSlices)
	tool(p.LookaheadThreads != 0, "lthreads=%d", p.LookaheadThreads)
	tool(p.Slices > 1, "slices=%d", p.Slices)
	shifted := p.DeblockBeta != 0 || p.DeblockTC != 0
	tool(p.Deblock && shifted, "deblock(tC=%d:B=%d)", p.DeblockTC, p.DeblockBeta)
	tool(p.Deblock && !shifted, "deblock")
	tool(p.SAONonDeblocked, "sao-non-deblock")
	tool(!p.SAONonDeblocked && p.SAO, "sao")
	tool(p.SelectiveSAO != 0 && p.SelectiveSAO != 4, "selective-sao")
	tool(p.Rate.StatWrite, "stats-write")
	tool(p.Rate.StatRead, "stats-read")
	tool(p.SingleSEI, "single-sei")
	p.log(LogInfo, "tools:%s", line)
}
