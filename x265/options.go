// The options of the x265 encoder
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
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// These are the errors of [Parameters.Parse].
var (
	ErrOptionName        = errors.New("x265: unknown option")
	ErrOptionValue       = errors.New("x265: invalid value")
	ErrOptionUnsupported = errors.New("x265: this version does not support the option")
)

// These are the names of the values of some options.
var (
	levelNames       = []string{"none", "error", "warning", "info", "debug", "full"}
	searchNames      = []string{"dia", "hex", "umh", "star", "sea", "full"}
	colorSpaceNames  = []string{"i400", "i420", "i422", "i444", "nv12", "nv16"}
	videoFormatNames = []string{"component", "pal", "ntsc", "secam", "mac", "unknown"}
	rangeNames       = []string{"limited", "full"}
	interlaceNames   = []string{"prog", "tff", "bff"}
	aspectNames      = []string{"unknown", "1:1", "12:11", "10:11", "16:11", "40:33", "24:11", "20:11", "32:11", "80:33", "18:11",
		"15:11", "64:33", "160:99", "4:3", "3:2", "2:1"}
	primariesNames = []string{"reserved", "bt709", "unknown", "reserved", "bt470m", "bt470bg", "smpte170m", "smpte240m", "film",
		"bt2020", "smpte428", "smpte431", "smpte432"}
	transferNames = []string{"reserved", "bt709", "unknown", "reserved", "bt470m", "bt470bg", "smpte170m", "smpte240m", "linear",
		"log100", "log316", "iec61966-2-4", "bt1361e", "iec61966-2-1", "bt2020-10", "bt2020-12", "smpte2084", "smpte428",
		"arib-std-b67"}
	matrixNames = []string{"gbr", "bt709", "unknown", "", "fcc", "bt470bg", "smpte170m", "smpte240m", "ycgco", "bt2020nc",
		"bt2020c", "smpte2085", "chroma-derived-nc", "chroma-derived-c", "ictcp", "ipt-pq-c2"}
)

// extendedAspect tells a decoder that the aspect ratio of a pixel has two free values.
const extendedAspect = 255

// option changes a setting.
type option struct {
	flag bool // The option does not need a value.
	set  func(p *Parameters, value string) error
}

// parseInteger reads a number. The prefix 0x is for base 16, and the prefix 0 is for base 8. When the text has more
// characters after the number, the result is the number with an error.
//
// Parameters:
//   - text: The number.
func parseInteger(text string) (int, error) {
	text = strings.TrimLeft(text, " \t\n\v\f\r")
	for end := len(text); end > 0; end-- {
		if strings.ContainsAny(text[:end], "_oObB") && !strings.ContainsAny(text[:end], "xX") {
			continue
		}
		if v, err := strconv.ParseInt(text[:end], 0, 64); err == nil {
			if end < len(text) {
				err = ErrOptionValue
			}
			return int(int32(v)), err
		}
	}
	return 0, ErrOptionValue
}

// parseFloat reads a number with a fraction.
//
// Parameters:
//   - text: The number.
func parseFloat(text string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, ErrOptionValue
	}
	return v, nil
}

// parseBool reads a condition.
//
// Parameters:
//   - text: The condition.
func parseBool(text string) (bool, error) {
	switch text {
	case "1", "true", "yes":
		return true, nil
	case "0", "false", "no":
		return false, nil
	}
	return false, ErrOptionValue
}

// parseName finds a name in a list. It returns the index. The text can also be the index.
//
// Parameters:
//   - text: The name.
//   - names: The list.
func parseName(text string, names []string) (int, error) {
	for i, name := range names {
		if name == text {
			return i, nil
		}
	}
	return parseInteger(text)
}

// scanExact reads values from a text with fmt.Sscanf. It returns an error if a value is missing.
//
// Parameters:
//   - text: The text.
//   - format: The format of the text.
//   - values: They get the values.
func scanExact(text, format string, values ...any) error {
	if n, _ := fmt.Sscanf(text, format, values...); n != len(values) {
		return ErrOptionValue
	}
	return nil
}

// valueOption returns an option for a setting of any type.
//
// Parameters:
//   - flag: True if the option does not need a value.
//   - parse: Reads the text.
//   - field: Returns the setting.
func valueOption[T any](flag bool, parse func(text string) (T, error), field func(p *Parameters) *T) option {
	return option{flag, func(p *Parameters, value string) (err error) {
		*field(p), err = parse(value)
		return err
	}}
}

// flagOption returns an option for a condition.
//
// Parameters:
//   - field: Returns the setting.
func flagOption(field func(p *Parameters) *bool) option { return valueOption(true, parseBool, field) }

// integerOption returns an option for a number.
//
// Parameters:
//   - field: Returns the setting.
func integerOption(field func(p *Parameters) *int) option {
	return valueOption(false, parseInteger, field)
}

// floatOption returns an option for a number with a fraction.
//
// Parameters:
//   - field: Returns the setting.
func floatOption(field func(p *Parameters) *float64) option {
	return valueOption(false, parseFloat, field)
}

// textOption returns an option for a text.
//
// Parameters:
//   - field: Returns the setting.
func textOption(field func(p *Parameters) *string) option {
	return valueOption(false, func(text string) (string, error) { return text, nil }, field)
}

// nameOption returns an option for a name from a list.
//
// Parameters:
//   - names: The list.
//   - field: Returns the setting.
func nameOption(names []string, field func(p *Parameters) *int) option {
	return valueOption(false, func(text string) (int, error) { return parseName(text, names) }, field)
}

// strengthOption returns an option for a number. The option also accepts a condition. The condition "false" sets the
// number 0.
//
// Parameters:
//   - parse: Reads the number.
//   - field: Returns the setting.
func strengthOption[T int | float64](parse func(text string) (T, error), field func(p *Parameters) *T) option {
	return option{true, func(p *Parameters, value string) (err error) {
		if on, problem := parseBool(value); problem == nil && !on {
			*field(p) = 0
			return nil
		}
		*field(p), err = parse(value)
		return err
	}}
}

// signalOption returns an option for the description of the colors. It also puts the description into the stream.
//
// Parameters:
//   - names: The names of the values.
//   - color: True if the value is a part of the description of the color space.
//   - field: Returns the setting.
func signalOption(names []string, color bool, field func(d *DisplayParameters) *int) option {
	return option{false, func(p *Parameters, value string) (err error) {
		d := &p.Display
		d.SignalTypePresent = true
		d.ColorPresent = d.ColorPresent || color
		*field(d), err = parseName(value, names)
		return err
	}}
}

// unsupportedOption returns an option for a function that this port does not have. It accepts only the values that do not
// start the function.
//
// Parameters:
//   - flag: True if the option does not need a value.
//   - allowed: The values.
func unsupportedOption(flag bool, allowed ...string) option {
	return option{flag, func(p *Parameters, value string) error {
		for _, v := range allowed {
			if v == value {
				return nil
			}
		}
		return ErrOptionUnsupported
	}}
}

// ignoredOption is for an option that does not change the stream.
var ignoredOption = option{true, func(*Parameters, string) error { return nil }}

// options has all options of the encoder.
var options map[string]option

// init makes the list of the options and adds the second names.
func init() {
	off := unsupportedOption(true, "0", "false", "no")
	options = map[string]option{
		// The work in parallel and the messages.
		"asm": ignoredOption, "pmode": ignoredOption, "pme": ignoredOption, "cu-stats": ignoredOption, "copy-pic": ignoredOption,
		"frame-rc": ignoredOption, "csv-log-level": ignoredOption, "analysis-reuse-file": ignoredOption,
		"frame-threads":     integerOption(func(p *Parameters) *int { return &p.FrameThreads }),
		"pools":             textOption(func(p *Parameters) *string { return &p.Pools }),
		"wpp":               flagOption(func(p *Parameters) *bool { return &p.Wavefront }),
		"lookahead-threads": integerOption(func(p *Parameters) *int { return &p.LookaheadThreads }),
		"slices":            integerOption(func(p *Parameters) *int { return &p.Slices }),
		"log-level":         {false, parseLogLevel},
		"psnr":              flagOption(func(p *Parameters) *bool { return &p.PSNR }),
		"ssim":              flagOption(func(p *Parameters) *bool { return &p.SSIM }),

		// The functions that the port does not have.
		"analysis-reuse-mode": unsupportedOption(false, "0", "off"), "analysis-reuse-level": unsupportedOption(false, "0"),
		"analysis-save-reuse-level": unsupportedOption(false, "0"), "analysis-load-reuse-level": unsupportedOption(false, "0"),
		"analysis-save": unsupportedOption(false, ""), "analysis-load": unsupportedOption(false, ""),
		"refine-analysis-type": unsupportedOption(false, "off"), "refine-intra": unsupportedOption(false, "0"),
		"refine-inter": unsupportedOption(false, "0"), "refine-mv": unsupportedOption(false, "1"),
		"refine-ctu-distortion": unsupportedOption(false, "0"), "dynamic-refine": off,
		"multi-pass-opt-analysis": off, "multi-pass-opt-distortion": off, "hist-scenecut": off,
		"ctu-info": unsupportedOption(false, "0"), "scale-factor": unsupportedOption(false, "0", "1"),
		"csv": unsupportedOption(false, ""), "nalu-file": unsupportedOption(false, ""),
		"dhdr10-info": unsupportedOption(false, ""), "dhdr10-opt": off,
		"chunk-start": unsupportedOption(false, "0"), "chunk-end": unsupportedOption(false, "0"),
		"scenecut-aware-qp": unsupportedOption(false, "0"), "masking-strength": unsupportedOption(false),
		"frame-dup": off, "dup-threshold": unsupportedOption(false, "70"), "mcstf": off, "sbrc": off, "threaded-me": off,
		"hme": off, "hme-search": unsupportedOption(false), "hme-range": unsupportedOption(false),
		"film-grain": unsupportedOption(false), "aom-film-grain": unsupportedOption(false),

		// The input.
		"fps":          {false, parseFrameRate},
		"input-res":    {false, func(p *Parameters, v string) error { return scanExact(v, "%dx%d", &p.Width, &p.Height) }},
		"input-csp":    nameOption(colorSpaceNames, func(p *Parameters) *int { return &p.ColorSpace }),
		"interlace":    strengthOption(func(v string) (int, error) { return parseName(v, interlaceNames) }, func(p *Parameters) *int { return &p.Interlace }),
		"field":        flagOption(func(p *Parameters) *bool { return &p.Field }),
		"total-frames": integerOption(func(p *Parameters) *int { return &p.TotalFrames }),

		// The stream.
		"level-idc":                {false, func(p *Parameters, v string) (err error) { p.Level, err = parseLevel(v); return err }},
		"high-tier":                flagOption(func(p *Parameters) *bool { return &p.HighTier }),
		"uhd-bd":                   flagOption(func(p *Parameters) *bool { return &p.UHDBluray }),
		"ref":                      integerOption(func(p *Parameters) *int { return &p.References }),
		"allow-non-conformance":    flagOption(func(p *Parameters) *bool { return &p.AllowNonConformance }),
		"repeat-headers":           flagOption(func(p *Parameters) *bool { return &p.RepeatHeaders }),
		"annexb":                   flagOption(func(p *Parameters) *bool { return &p.AnnexB }),
		"aud":                      flagOption(func(p *Parameters) *bool { return &p.AccessUnitDelimiters }),
		"eob":                      flagOption(func(p *Parameters) *bool { return &p.EndOfBitstream }),
		"eos":                      flagOption(func(p *Parameters) *bool { return &p.EndOfSequence }),
		"hrd":                      flagOption(func(p *Parameters) *bool { return &p.HRD }),
		"hrd-concat":               flagOption(func(p *Parameters) *bool { return &p.HRDConcatenate }),
		"info":                     flagOption(func(p *Parameters) *bool { return &p.Info }),
		"hash":                     integerOption(func(p *Parameters) *int { return &p.PictureHash }),
		"temporal-layers":          integerOption(func(p *Parameters) *int { return &p.TemporalLayers }),
		"single-sei":               flagOption(func(p *Parameters) *bool { return &p.SingleSEI }),
		"hdr10":                    flagOption(func(p *Parameters) *bool { return &p.HDR10 }),
		"hdr10-opt":                flagOption(func(p *Parameters) *bool { return &p.HDR10Optimize }),
		"master-display":           textOption(func(p *Parameters) *string { return &p.MasteringDisplay }),
		"max-cll":                  {false, func(p *Parameters, v string) error { return scanExact(v, "%d,%d", &p.MaxCLL, &p.MaxFALL) }},
		"cll":                      flagOption(func(p *Parameters) *bool { return &p.EmitCLL }),
		"min-luma":                 integerOption(func(p *Parameters) *int { return &p.MinLuma }),
		"max-luma":                 integerOption(func(p *Parameters) *int { return &p.MaxLuma }),
		"dolby-vision-profile":     {false, func(p *Parameters, v string) (err error) { p.DolbyProfile, err = parseLevel(v); return err }},
		"atc-sei":                  integerOption(func(p *Parameters) *int { return &p.TransferPreferred }),
		"pic-struct":               integerOption(func(p *Parameters) *int { return &p.PictureStructure }),
		"idr-recovery-sei":         flagOption(func(p *Parameters) *bool { return &p.IDRRecovery }),
		"log2-max-poc-lsb":         integerOption(func(p *Parameters) *int { return &p.Log2MaxOrder }),
		"vui-timing-info":          flagOption(func(p *Parameters) *bool { return &p.TimingInfo }),
		"vui-hrd-info":             flagOption(func(p *Parameters) *bool { return &p.HRDInfo }),
		"opt-qp-pps":               flagOption(func(p *Parameters) *bool { return &p.OptimizeQP }),
		"opt-ref-list-length-pps":  flagOption(func(p *Parameters) *bool { return &p.OptimizeReferences }),
		"multi-pass-opt-rps":       flagOption(func(p *Parameters) *bool { return &p.MultiPassReferenceSet }),
		"video-signal-type-preset": textOption(func(p *Parameters) *string { return &p.SignalTypePreset }),

		// The description of the picture for a decoder.
		"sar":         {false, parseAspect},
		"overscan":    {false, parseOverscan},
		"videoformat": signalOption(videoFormatNames, false, func(d *DisplayParameters) *int { return &d.VideoFormat }),
		"range": {false, func(p *Parameters, v string) error {
			n, err := parseName(v, rangeNames)
			p.Display.SignalTypePresent, p.Display.FullRange = true, n != 0
			return err
		}},
		"colorprim":   signalOption(primariesNames, true, func(d *DisplayParameters) *int { return &d.Primaries }),
		"transfer":    signalOption(transferNames, true, func(d *DisplayParameters) *int { return &d.Transfer }),
		"colormatrix": signalOption(matrixNames, true, func(d *DisplayParameters) *int { return &d.Matrix }),
		"chromaloc": {false, func(p *Parameters, v string) error {
			n, err := parseInteger(v)
			p.Display.ChromaLocationPresent, p.Display.ChromaLocationTop, p.Display.ChromaLocationBottom = true, n, n
			return err
		}},
		"display-window": {false, func(p *Parameters, v string) error {
			d := &p.Display
			d.DisplayWindow = true
			return scanExact(v, "%d,%d,%d,%d", &d.Left, &d.Top, &d.Right, &d.Bottom)
		}},

		// The structure of the groups of pictures.
		"open-gop":         flagOption(func(p *Parameters) *bool { return &p.OpenGOP }),
		"cra-nal":          flagOption(func(p *Parameters) *bool { return &p.CRA }),
		"keyint":           integerOption(func(p *Parameters) *int { return &p.KeyframeMax }),
		"min-keyint":       integerOption(func(p *Parameters) *int { return &p.KeyframeMin }),
		"gop-lookahead":    integerOption(func(p *Parameters) *int { return &p.GOPLookahead }),
		"bframes":          integerOption(func(p *Parameters) *int { return &p.BFrames }),
		"b-adapt":          strengthOption(parseInteger, func(p *Parameters) *int { return &p.BAdapt }),
		"b-pyramid":        flagOption(func(p *Parameters) *bool { return &p.BPyramid }),
		"bframe-bias":      integerOption(func(p *Parameters) *int { return &p.BBias }),
		"radl":             integerOption(func(p *Parameters) *int { return &p.RADL }),
		"rc-lookahead":     integerOption(func(p *Parameters) *int { return &p.Lookahead }),
		"lookahead-slices": integerOption(func(p *Parameters) *int { return &p.LookaheadSlices }),
		"scenecut":         strengthOption(parseInteger, func(p *Parameters) *int { return &p.SceneCut }),
		"scenecut-bias":    floatOption(func(p *Parameters) *float64 { return &p.SceneCutBias }),
		"intra-refresh":    flagOption(func(p *Parameters) *bool { return &p.IntraRefresh }),
		"fades":            flagOption(func(p *Parameters) *bool { return &p.Fades }),
		"force-flush":      integerOption(func(p *Parameters) *int { return &p.ForceFlush }),

		// The tools.
		"ctu":                    integerOption(func(p *Parameters) *int { return &p.MaxCUSize }),
		"min-cu-size":            integerOption(func(p *Parameters) *int { return &p.MinCUSize }),
		"rect":                   flagOption(func(p *Parameters) *bool { return &p.Rectangular }),
		"amp":                    flagOption(func(p *Parameters) *bool { return &p.Asymmetric }),
		"max-tu-size":            integerOption(func(p *Parameters) *int { return &p.MaxTUSize }),
		"tu-inter-depth":         integerOption(func(p *Parameters) *int { return &p.InterDepth }),
		"tu-intra-depth":         integerOption(func(p *Parameters) *int { return &p.IntraDepth }),
		"limit-tu":               integerOption(func(p *Parameters) *int { return &p.LimitTU }),
		"rdoq-level":             strengthOption(parseInteger, func(p *Parameters) *int { return &p.RDOQ }),
		"signhide":               flagOption(func(p *Parameters) *bool { return &p.SignHiding }),
		"tskip":                  flagOption(func(p *Parameters) *bool { return &p.TransformSkip }),
		"tskip-fast":             flagOption(func(p *Parameters) *bool { return &p.TransformSkipFast }),
		"nr-intra":               integerOption(func(p *Parameters) *int { return &p.NoiseIntra }),
		"nr-inter":               integerOption(func(p *Parameters) *int { return &p.NoiseInter }),
		"scaling-list":           textOption(func(p *Parameters) *string { return &p.ScalingLists }),
		"constrained-intra":      flagOption(func(p *Parameters) *bool { return &p.ConstrainedIntra }),
		"strong-intra-smoothing": flagOption(func(p *Parameters) *bool { return &p.StrongIntraSmoothing }),
		"max-merge":              integerOption(func(p *Parameters) *int { return &p.MergeCandidates }),
		"limit-refs":             integerOption(func(p *Parameters) *int { return &p.LimitReferences }),
		"limit-modes":            flagOption(func(p *Parameters) *bool { return &p.LimitModes }),
		"me":                     nameOption(searchNames, func(p *Parameters) *int { return &p.Search }),
		"subme":                  integerOption(func(p *Parameters) *int { return &p.Subpel }),
		"merange":                integerOption(func(p *Parameters) *int { return &p.SearchRange }),
		"temporal-mvp":           flagOption(func(p *Parameters) *bool { return &p.TemporalPrediction }),
		"weightp":                flagOption(func(p *Parameters) *bool { return &p.WeightedP }),
		"weightb":                flagOption(func(p *Parameters) *bool { return &p.WeightedB }),
		"analyze-src-pics":       flagOption(func(p *Parameters) *bool { return &p.SearchInSource }),
		"lft":                    flagOption(func(p *Parameters) *bool { return &p.Deblock }),
		"deblock":                {true, parseDeblock},
		"sao":                    flagOption(func(p *Parameters) *bool { return &p.SAO }),
		"sao-non-deblock":        flagOption(func(p *Parameters) *bool { return &p.SAONonDeblocked }),
		"selective-sao":          integerOption(func(p *Parameters) *int { return &p.SelectiveSAO }),
		"limit-sao":              flagOption(func(p *Parameters) *bool { return &p.LimitSAO }),
		"rd":                     integerOption(func(p *Parameters) *int { return &p.RD }),
		"early-skip":             flagOption(func(p *Parameters) *bool { return &p.EarlySkip }),
		"rskip":                  integerOption(func(p *Parameters) *int { return &p.RecursionSkip }),
		"rskip-edge-threshold": {false, func(p *Parameters, v string) error {
			n, err := parseInteger(v)
			p.EdgeThreshold = float32(n) / 100
			return err
		}},
		"splitrd-skip": flagOption(func(p *Parameters) *bool { return &p.SplitSkip }),
		"fast-intra":   flagOption(func(p *Parameters) *bool { return &p.FastIntra }),
		"cu-lossless":  flagOption(func(p *Parameters) *bool { return &p.CULossless }),
		"b-intra":      flagOption(func(p *Parameters) *bool { return &p.IntraInB }),
		"rdpenalty":    integerOption(func(p *Parameters) *int { return &p.RDPenalty }),
		"psy-rd":       strengthOption(parseFloat, func(p *Parameters) *float64 { return &p.PsyRD }),
		"psy-rdoq":     strengthOption(parseFloat, func(p *Parameters) *float64 { return &p.PsyRDOQ }),
		"rd-refine":    flagOption(func(p *Parameters) *bool { return &p.RDRefine }),
		"ssim-rd": {true, func(p *Parameters, v string) error {
			on, err := parseBool(v)
			if on || err != nil {
				p.PsyRD, p.SSIMRD = 0, on
			}
			return err
		}},
		"dynamic-rd":      floatOption(func(p *Parameters) *float64 { return &p.DynamicRD }),
		"lossless":        flagOption(func(p *Parameters) *bool { return &p.Lossless }),
		"cbqpoffs":        integerOption(func(p *Parameters) *int { return &p.CbOffset }),
		"crqpoffs":        integerOption(func(p *Parameters) *int { return &p.CrOffset }),
		"opt-cu-delta-qp": flagOption(func(p *Parameters) *bool { return &p.OptimizeDeltaQP }),
		"aq-motion":       flagOption(func(p *Parameters) *bool { return &p.AQMotion }),
		"lowpass-dct":     flagOption(func(p *Parameters) *bool { return &p.LowPassDCT }),

		// The rate control.
		"crf": {false, func(p *Parameters, v string) (err error) {
			p.Rate.Method = rateCRF
			p.Rate.RateFactor, err = parseFloat(v)
			return err
		}},
		"bitrate": {false, func(p *Parameters, v string) (err error) {
			p.Rate.Method = rateABR
			p.Rate.Bitrate, err = parseInteger(v)
			return err
		}},
		"qp": {false, func(p *Parameters, v string) (err error) {
			p.Rate.Method = rateCQP
			p.Rate.QP, err = parseInteger(v)
			return err
		}},
		"ipratio":             floatOption(func(p *Parameters) *float64 { return &p.Rate.IPFactor }),
		"pbratio":             floatOption(func(p *Parameters) *float64 { return &p.Rate.PBFactor }),
		"qcomp":               floatOption(func(p *Parameters) *float64 { return &p.Rate.Compress }),
		"qpstep":              integerOption(func(p *Parameters) *int { return &p.Rate.QPStep }),
		"qpmin":               integerOption(func(p *Parameters) *int { return &p.Rate.QPMin }),
		"qpmax":               integerOption(func(p *Parameters) *int { return &p.Rate.QPMax }),
		"cplxblur":            floatOption(func(p *Parameters) *float64 { return &p.Rate.ComplexityBlur }),
		"qblur":               floatOption(func(p *Parameters) *float64 { return &p.Rate.QBlur }),
		"aq-mode":             integerOption(func(p *Parameters) *int { return &p.Rate.AQMode }),
		"aq-strength":         floatOption(func(p *Parameters) *float64 { return &p.Rate.AQStrength }),
		"hevc-aq":             flagOption(func(p *Parameters) *bool { return &p.Rate.HEVCAQ }),
		"qp-adaptation-range": floatOption(func(p *Parameters) *float64 { return &p.Rate.AdaptationRange }),
		"qg-size":             integerOption(func(p *Parameters) *int { return &p.Rate.QuantGroupSize }),
		"cutree":              flagOption(func(p *Parameters) *bool { return &p.Rate.CUTree }),
		"crf-max":             floatOption(func(p *Parameters) *float64 { return &p.Rate.RateFactorMax }),
		"crf-min":             floatOption(func(p *Parameters) *float64 { return &p.Rate.RateFactorMin }),
		"rc-grain":            flagOption(func(p *Parameters) *bool { return &p.Rate.Grain }),
		"const-vbv":           flagOption(func(p *Parameters) *bool { return &p.Rate.ConstVBV }),
		"zones":               {false, parseZones},
		"lambda-file":         textOption(func(p *Parameters) *string { return &p.Rate.LambdaFile }),
		"strict-cbr": {true, func(p *Parameters, v string) (err error) {
			p.Rate.PBFactor = 1
			p.Rate.StrictCBR, err = parseBool(v)
			return err
		}},
		"vbv-maxrate":         integerOption(func(p *Parameters) *int { return &p.Rate.VBVMaxBitrate }),
		"vbv-bufsize":         integerOption(func(p *Parameters) *int { return &p.Rate.VBVBufferSize }),
		"vbv-init":            floatOption(func(p *Parameters) *float64 { return &p.Rate.VBVBufferInit }),
		"vbv-end":             floatOption(func(p *Parameters) *float64 { return &p.VBVEnd }),
		"vbv-end-fr-adj":      floatOption(func(p *Parameters) *float64 { return &p.VBVEndAdjust }),
		"min-vbv-fullness":    floatOption(func(p *Parameters) *float64 { return &p.MinVBVFullness }),
		"max-vbv-fullness":    floatOption(func(p *Parameters) *float64 { return &p.MaxVBVFullness }),
		"vbv-live-multi-pass": flagOption(func(p *Parameters) *bool { return &p.LiveMultiPass }),
		"max-ausize-factor":   floatOption(func(p *Parameters) *float64 { return &p.MaxAccessUnitSize }),

		// The statistics for more than one pass.
		"pass": {false, func(p *Parameters, v string) error {
			n, err := parseInteger(v)
			n = clip3(0, 3, n)
			p.Rate.StatWrite, p.Rate.StatRead = n&1 != 0, n&2 != 0
			return err
		}},
		"stats":          textOption(func(p *Parameters) *string { return &p.Rate.StatFile }),
		"slow-firstpass": flagOption(func(p *Parameters) *bool { return &p.Rate.SlowFirstPass }),
	}
	for second, name := range map[string]string{
		"level": "level-idc", "log": "log-level", "cip": "constrained-intra", "rdoq": "rdoq-level", "ip-factor": "ipratio",
		"pb-factor": "pbratio", "crop-rect": "display-window", "numa-pools": "pools", "hdr": "hdr10", "hdr-opt": "hdr10-opt",
	} {
		options[second] = options[name]
	}
}

// Parse sets an option from its name and its value.
//
// Parameters:
//   - name: The name of the option. The prefix "no-" gives the opposite of a condition.
//   - value: The value. For a condition, an empty text is the value "true".
func (p *Parameters) Parse(name, value string) error {
	name = strings.ReplaceAll(strings.TrimPrefix(name, "--"), "_", "-")
	missing := value == ""
	opposite := strings.HasPrefix(name, "no")
	name = strings.TrimPrefix(strings.TrimPrefix(name, "no-"), "no")
	o, found := options[name]
	if !found {
		return ErrOptionName
	}
	switch {
	case missing && !o.flag:
		return ErrOptionValue
	case opposite:
		on, err := parseBool(value)
		if err != nil && !missing {
			return err
		}
		value = strconv.FormatBool(!on && !missing)
	case missing:
		value = "true"
	default:
		value = strings.TrimPrefix(value, "=")
	}
	return o.set(p, value)
}

// parseLogLevel sets the level of the messages from its number or its name.
//
// Parameters:
//   - p: It gets the level.
//   - value: The number or the name.
func parseLogLevel(p *Parameters, value string) (err error) {
	if p.LogLevel, err = parseInteger(value); err != nil {
		p.LogLevel, err = parseName(value, levelNames)
		p.LogLevel--
	}
	return err
}

// parseFrameRate sets the frame rate from a ratio or a number.
//
// Parameters:
//   - p: It gets the frame rate.
//   - value: The frame rate, for example 30000/1001 or 29.97.
func parseFrameRate(p *Parameters, value string) error {
	if scanExact(value, "%d/%d", &p.FrameRateNum, &p.FrameRateDen) == nil {
		return nil
	}
	v, err := parseFloat(value)
	if rate := float32(v); rate > 0 && rate <= infinite/1000 {
		p.FrameRateNum, p.FrameRateDen = int(float64(rate*1000)+0.5), 1000
		return err
	}
	p.FrameRateNum, err = parseInteger(value)
	p.FrameRateDen = 1
	return err
}

// parseLevel reads the number of a level or a profile, for example 5.1 or 51. The result is 51 for the two texts.
//
// Parameters:
//   - value: The number.
func parseLevel(value string) (int, error) {
	v, err := parseFloat(value)
	if err != nil {
		return 0, err
	}
	if v < 10 {
		return int(float64(10*v) + 0.5), nil
	}
	n, err := parseInteger(value)
	if n >= 100 {
		return 0, ErrOptionValue
	}
	return n, err
}

// parseAspect sets the aspect ratio of the pixels.
//
// Parameters:
//   - p: It gets the ratio.
//   - value: The ratio, for example 4:3, or its number in the H.265 specification.
func parseAspect(p *Parameters, value string) (err error) {
	d := &p.Display
	if d.AspectRatio, err = parseName(value, aspectNames); err != nil {
		d.AspectRatio = extendedAspect
		err = scanExact(value, "%d:%d", &d.SampleWidth, &d.SampleHeight)
	}
	return err
}

// SetAspectRatio sets the aspect ratio of the pixels.
//
// Parameters:
//   - width, height: The ratio.
func (p *Parameters) SetAspectRatio(width, height int) {
	p.Display.SampleWidth, p.Display.SampleHeight = width, height
	p.Display.AspectRatio = extendedAspect
	for i, name := range aspectNames[1:] {
		if name == fmt.Sprintf("%d:%d", width, height) {
			p.Display.AspectRatio = i + 1
		}
	}
}

// parseOverscan tells a decoder if it can show the full picture.
//
// Parameters:
//   - p: It gets the setting.
//   - value: It is "show", "crop" or "unknown".
func parseOverscan(p *Parameters, value string) error {
	d := &p.Display
	switch value {
	case "show":
		d.OverscanInfoPresent = true
	case "crop":
		d.OverscanInfoPresent, d.OverscanAppropriate = true, true
	case "unknown":
		d.OverscanInfoPresent = false
	default:
		return ErrOptionValue
	}
	return nil
}

// parseDeblock sets the strength of the deblocking filter.
//
// Parameters:
//   - p: It gets the strength.
//   - value: One number, two numbers, or a condition.
func parseDeblock(p *Parameters, value string) (err error) {
	for _, format := range []string{"%d:%d", "%d,%d"} {
		if scanExact(value, format, &p.DeblockTC, &p.DeblockBeta) == nil {
			p.Deblock = true
			return nil
		}
	}
	if scanExact(value, "%d", &p.DeblockTC) == nil {
		p.Deblock, p.DeblockBeta = true, p.DeblockTC
		return nil
	}
	p.Deblock, err = parseBool(value)
	return err
}

// parseZones sets the ranges of frames with a different rate control.
//
// Parameters:
//   - p: It gets the ranges.
//   - value: The ranges, with the character "/" between them. An example is 0,100,q=20/200,300,b=1.5.
func parseZones(p *Parameters, value string) error {
	p.Rate.Zones = nil
	for _, text := range strings.Split(value, "/") {
		z := Zone{ForceQP: true}
		if scanExact(text, "%d,%d,q=%d", &z.Start, &z.End, &z.QP) != nil {
			z = Zone{}
			if err := scanExact(text, "%d,%d,b=%g", &z.Start, &z.End, &z.BitrateFactor); err != nil {
				return err
			}
		}
		p.Rate.Zones = append(p.Rate.Zones, z)
	}
	return nil
}
