// Options of the encoders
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

// Ported to Go from libavcodec/nvenc_h264.c, nvenc_hevc.c and nvenc_av1.c in FFmpeg 9.1.

package nvenc

import (
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// These options are the same for all codecs, or have the same meaning in FFmpeg.
var (
	commonOptions = strings.Fields("preset tune level rc multipass highbitdepth surfaces gpu rgb_mode delay rc-lookahead cq " +
		"init_qpP init_qpB init_qpI qp qp_cb_offset qp_cr_offset qmin qmax no-scenecut forced-idr b_adapt spatial-aq temporal-aq " +
		"zerolatency nonref_p strict_gop aq-strength weighted_pred b_ref_mode dpb_size ldkfs intra-refresh extra_sei a53cc s12m_tc " +
		"cbr_padding tf_level lookahead_level " +
		"flags strict q global_quality b bufsize maxrate g bf refs slices i_qfactor i_qoffset b_qfactor b_qoffset")
	unitOptions  = strings.Fields("profile aud bluray-compat udu_sei single-slice-intra-refresh max_slice_size constrained-encoding")
	splitOptions = strings.Fields("tier split_encode_mode")
)

// anyCard is the value of the option "gpu" for the first card that can encode the stream.
const anyCard = -1

// The names of the values of some options.
var (
	presetNames = map[string]int{"slow": 0, "medium": 1, "fast": 2, "p1": 3, "p2": 4, "p3": 5, "p4": 6, "p5": 7, "p6": 8, "p7": 9}
	tuneNames   = map[string]int{"hq": int(driver.TuneHighQuality), "uhq": int(driver.TuneUltraHighQuality), "ll": int(driver.TuneLowLatency),
		"ull": int(driver.TuneUltraLowLatency), "lossless": int(driver.TuneLossless)}
	rateNames = map[string]int{"constqp": int(driver.RateConstantQuantizer), "vbr": int(driver.RateVariable), "cbr": int(driver.RateConstant)}
	passNames = map[string]int{"disabled": 0, "qres": 1, "fullres": passesFull}
	rgbNames  = map[string]int{"disabled": rgbDisabled, "yuv420": 1, "yuv444": rgbAs444}
	bRefNames = map[string]int{"disabled": 0, "each": bRefEach, "middle": bRefMiddle}
	splitMode = map[string]int{"auto": 0, "forced": 1, "2": 2, "3": 3, "4": 4, "disabled": splitDisabled}
	coders    = map[string]int{"default": -1, "auto": 0, "cabac": coderCABAC, "ac": coderCABAC, "cavlc": 2, "vlc": 2}
	cardNames = map[string]int{"any": anyCard}
	lookNames = map[string]int{"auto": lookaheadAuto}
)

// These are values of the options.
const (
	passesFull    = 2
	rgbDisabled   = 0
	rgbAs444      = 2
	bRefEach      = 1
	bRefMiddle    = 2
	splitDisabled = 15
	coderCABAC    = 1
	lookaheadAuto = 15
)

// presets has the preset of the driver for each value of the option "preset". The first three are the old names of FFmpeg.
var presets = [...]struct {
	number int
	passes int // The number of the mode for the passes, or -1 if the option "multipass" selects it.
}{{6, passesFull}, {3, 0}, {0, 0}, {0, -1}, {1, -1}, {2, -1}, {3, -1}, {4, -1}, {5, -1}, {6, -1}}

// limits has the parts of the options that are different for each codec.
type limits struct {
	quantizer    int     // The largest quantizer.
	quality      float64 // The largest value of the option "cq".
	tuning       driver.Tuning
	profiles     map[string]int
	profile      int // The usual profile.
	levels       map[string]int
	level        int            // The value that lets the driver select the level.
	highestLevel int            // The largest number for the option "level".
	tiers        map[string]int // It is nil if the codec has no tiers.
}

// levelNames makes the names of the levels.
//
// Parameters:
//   - automatic: the value that lets the driver select the level.
//   - names: the levels. A level without a fraction also gets a name with a zero.
//   - code: calculates the value from the two numbers of a level.
func levelNames(automatic int, names string, code func(major, minor int) int) map[string]int {
	levels := map[string]int{"auto": automatic}
	for name := range strings.FieldsSeq(names) {
		first, second, hasFraction := strings.Cut(name, ".")
		major, _ := strconv.Atoi(first)
		minor, _ := strconv.Atoi(second)
		levels[name] = code(major, minor)
		if !hasFraction {
			levels[name+".0"] = levels[name]
		}
	}
	return levels
}

// options has the values that the user can select. A negative value lets the driver select the value in most cases.
type options struct {
	flags      avcodec.Flags
	preset     int
	tuning     driver.Tuning
	profile    int
	level      int
	tier       int
	mode       int // The rate control.
	passes     int
	highDepth  bool // Encode samples of 8 bits with 10 bits.
	surfaces   int
	card       int
	rgb        int
	delay      int // The number of pictures that the encoder keeps.
	lookahead  int
	quality    float64
	quantizer  int
	initial    [3]int // The first quantizers of the P-pictures, the B-pictures and the I-pictures.
	chroma     [2]int
	qmin, qmax int

	noSceneCut, bAdapt, spatialAQ, temporalAQ, zeroDelay, nonReferenceP, strictGOP bool

	forcedKey          int // 1 if a forced I-picture starts a new group, 0 if it does not, or -1 to ignore the request.
	strength           int
	weighted           bool
	bReferences        int
	pictures           int // The size of the buffer for the references.
	keyFrameScale      int
	refresh            bool
	singleSlice        bool
	messages           bool // Write the information of the frames.
	captions, userData bool
	timeCodes          bool
	padding            bool
	filter             int
	lookaheadLevel     int
	split              int
	unidirectional     bool
	delimiter, bluray  bool
	sliceSize          int
	constrained        bool
	coder              int
	tileRows           int
	tileColumns        int
	timing             bool

	bitRate, maxRate int
	bufferSize       int
	group, bFrames   int
	references       int
	slices           int

	// The quantizers of the I-pictures and of the B-pictures come from the one of the P-pictures with these values.
	iFactor, iOffset, bFactor, bOffset float64
}

// readOptions reads the options of the user.
//
// Parameters:
//   - o: the options.
//   - l: the limits of the codec.
func readOptions(o *avutil.Options, l *limits) (v options, err error) {
	quantizer := func(name string) int { return o.Int(name, -1, -1, l.quantizer) }
	v = options{
		flags: avcodec.ReadFlags(o), preset: o.NamedInt("preset", presetNames["p4"], 0, len(presets)-1, presetNames),
		tuning:  driver.Tuning(o.NamedInt("tune", int(driver.TuneHighQuality), int(driver.TuneHighQuality), int(l.tuning), tuneNames)),
		profile: o.NamedInt("profile", l.profile, 0, max(len(l.profiles)-1, 0), l.profiles),
		level:   o.NamedInt("level", l.level, 0, l.highestLevel, l.levels), tier: o.NamedInt("tier", 0, 0, 1, l.tiers),
		mode: o.NamedInt("rc", -1, -1, int(driver.RateConstant), rateNames), passes: o.NamedInt("multipass", 0, 0, passesFull, passNames),
		highDepth: o.Bool("highbitdepth", false), surfaces: o.Int("surfaces", 0, 0, mostRegistrations),
		card: o.NamedInt("gpu", anyCard, anyCard, math.MaxInt32, cardNames), rgb: o.NamedInt("rgb_mode", 1, 0, rgbAs444, rgbNames),
		delay: o.Int("delay", math.MaxInt32, 0, math.MaxInt32), lookahead: o.Int("rc-lookahead", 0, 0, math.MaxInt32),
		quality: o.Float("cq", 0, 0, l.quality), quantizer: quantizer("qp"),
		initial: [3]int{quantizer("init_qpP"), quantizer("init_qpB"), quantizer("init_qpI")},
		chroma:  [2]int{o.Int("qp_cb_offset", 0, -12, 12), o.Int("qp_cr_offset", 0, -12, 12)},
		qmin:    quantizer("qmin"), qmax: quantizer("qmax"),

		noSceneCut: o.Bool("no-scenecut", false), bAdapt: o.Bool("b_adapt", true), spatialAQ: o.Bool("spatial-aq", false),
		temporalAQ: o.Bool("temporal-aq", false), zeroDelay: o.Bool("zerolatency", false), nonReferenceP: o.Bool("nonref_p", false),
		strictGOP: o.Bool("strict_gop", false), strength: o.Int("aq-strength", 8, 1, 15), weighted: o.Bool("weighted_pred", false),
		bReferences: o.NamedInt("b_ref_mode", -1, -1, bRefMiddle, bRefNames), pictures: o.Int("dpb_size", 0, 0, math.MaxInt32),
		keyFrameScale: o.Int("ldkfs", 0, 0, math.MaxUint8), refresh: o.Bool("intra-refresh", false),
		singleSlice: o.Bool("single-slice-intra-refresh", false),
		messages:    o.Bool("extra_sei", true), captions: o.Bool("a53cc", true), userData: o.Bool("udu_sei", false), timeCodes: o.Bool("s12m_tc", true),
		padding: o.Bool("cbr_padding", false), filter: o.Int("tf_level", -1, -1, math.MaxInt32),
		lookaheadLevel: o.NamedInt("lookahead_level", -1, -1, lookaheadAuto, lookNames),
		split:          o.NamedInt("split_encode_mode", 0, 0, splitDisabled, splitMode), unidirectional: o.Bool("unidir_b", false),
		delimiter: o.Bool("aud", false), bluray: o.Bool("bluray-compat", false), sliceSize: o.Int("max_slice_size", 0, 0, math.MaxInt32),
		constrained: o.Bool("constrained-encoding", false), coder: o.NamedInt("coder", -1, -1, 2, coders),
		tileRows: o.Int("tile-rows", -1, -1, 64), tileColumns: o.Int("tile-columns", -1, -1, 64), timing: o.Bool("timing-info", false),

		bitRate: o.Int("b", 2_000_000, 0, math.MaxUint32), maxRate: o.Int("maxrate", 0, 0, math.MaxUint32),
		bufferSize: o.Int("bufsize", 0, 0, math.MaxInt32), group: o.Int("g", -1, math.MinInt32, math.MaxInt32),
		bFrames: o.Int("bf", -1, -1, math.MaxInt32), references: o.Int("refs", 0, 0, math.MaxInt32), slices: o.Int("slices", 0, 0, math.MaxInt32),
		iFactor: o.Float("i_qfactor", -0.8, -math.MaxFloat32, math.MaxFloat32), iOffset: o.Float("i_qoffset", 0, -math.MaxFloat32, math.MaxFloat32),
		bFactor: o.Float("b_qfactor", 1.25, -math.MaxFloat32, math.MaxFloat32), bOffset: o.Float("b_qoffset", 1.25, -math.MaxFloat32, math.MaxFloat32),
	}
	if o.String("forced-idr", "") != "" {
		v.forcedKey = o.AutoBool("forced-idr")
	}
	if o.Int("global_quality", 0, 0, math.MaxInt32) > 0 || o.Float("q", 0, -math.MaxFloat32, math.MaxFloat32) > 0 {
		return v, errors.New("Using global_quality with nvenc is not supported. Use qp instead.")
	}
	if v.tuning > l.tuning {
		return v, errors.New("the option tune: this codec does not have the value uhq")
	}
	if v.filter > 0 && v.filter != 4 {
		return v, errors.New("Invalid temporal filtering level.")
	}
	if v.lookaheadLevel > 3 && v.lookaheadLevel != lookaheadAuto {
		return v, errors.New("Invalid lookahead level.")
	}
	return v, o.Err()
}
