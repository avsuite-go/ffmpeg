// Settings of the encoders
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
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// lossless tells if the coded pictures must be identical to the frames.
func (o *options) lossless() bool { return o.tuning == driver.TuneLossless }

// checkCard makes sure that the card supports the options of the user.
func (e *encoder) checkCard() error {
	codecs, err := e.session.Codecs()
	if err != nil {
		return err
	}
	guid := e.format().guid
	if !slices.Contains(codecs, guid) {
		return fmt.Errorf("the codec on this graphics card: %w", avutil.ErrUnsupported)
	}
	o, p := &e.options, &e.parameters
	for _, limit := range []struct {
		feature Feature
		value   int
		text    string
	}{
		{driver.MaxWidth, p.Width, "Width"}, {driver.MaxHeight, p.Height, "Height"}, {driver.MaxBFrames, o.bFrames, "Max B-frames"},
	} {
		if most := e.session.Feature(guid, limit.feature); limit.value > most {
			return fmt.Errorf("%s %d exceeds %d", limit.text, limit.value, most)
		}
	}
	bReferences := e.session.Feature(guid, driver.SupportsBReferences)
	for _, need := range []struct {
		isNecessary bool
		feature     Feature
		text        string
	}{
		{e.picture.chroma == 3, driver.Supports444, "YUV444P not supported"},
		{e.picture.chroma == 2, driver.Supports422, "YUV422P not supported"},
		{o.lossless(), driver.SupportsLossless, "Lossless encoding not supported"},
		{o.flags.Has(avcodec.FlagFieldTransform), driver.SupportsFields, "Interlaced encoding is not supported"},
		{e.outputDepth() > 8, driver.Supports10Bit, "10 bit encode not supported"},
		{o.lookahead > 0, driver.SupportsLookahead, "RC lookahead not supported"},
		{o.temporalAQ, driver.SupportsTemporalAQ, "Temporal AQ not supported"},
		{o.weighted, driver.SupportsWeighted, "Weighted Prediction not supported"},
		{o.coder == coderCABAC, driver.SupportsCABAC, "CABAC entropy coding not supported"},
		{o.references != 0, driver.SupportsMultipleRefs, "Multiple reference frames are not supported by the device"},
		{o.singleSlice, driver.SupportsSingleSlice, "Single slice intra refresh not supported by the device"},
		{o.refresh || o.singleSlice, driver.SupportsIntraRefresh, "Intra refresh not supported by the device"},
		{o.constrained, driver.SupportsConstrained, "Constrained encoding not supported by the device"},
		{o.filter > 0, driver.SupportsTemporalFilter, "Temporal filtering not supported by the device"},
		{o.unidirectional, driver.SupportsUnidirectionalB, "Unidirectional B-Frames not supported by the device"},
	} {
		if need.isNecessary && e.session.Feature(guid, need.feature) <= 0 {
			return fmt.Errorf("%s: %w", need.text, avutil.ErrUnsupported)
		}
	}
	if o.bReferences > 0 && bReferences&o.bReferences == 0 {
		return fmt.Errorf("the value of the option b_ref_mode on this graphics card: %w", avutil.ErrUnsupported)
	}
	if o.lookahead > 0 && o.lookaheadLevel > 0 && o.lookaheadLevel != lookaheadAuto {
		if most := e.session.Feature(guid, driver.MaxLookaheadLevel); o.lookaheadLevel > most {
			return fmt.Errorf("Lookahead level not supported. Maximum level: %d", most)
		}
	}
	return nil
}

// Feature is a property of the card.
type Feature = driver.Feature

// outputDepth returns the number of bits of a sample in the stream.
func (e *encoder) outputDepth() int {
	if e.options.highDepth {
		return 10
	}
	return e.picture.depth
}

// configure makes the settings for the driver from a preset and from the options.
func (e *encoder) configure() error {
	o, p, f := &e.options, &e.parameters, e.format()
	preset := presets[o.preset]
	if preset.passes >= 0 {
		o.passes = preset.passes
	}
	config, err := e.session.Preset(f.guid, driver.Presets[preset.number], o.tuning)
	if err != nil {
		return err
	}
	width, height := e.displaySize(p)
	rate := p.FrameRate
	if rate.Num <= 0 || rate.Den <= 0 {
		rate = p.TimeBase.Inverse()
	}
	e.config, e.settings = config, &driver.EncodeSettings{
		Codec: f.guid, Preset: driver.Presets[preset.number], Tuning: o.tuning, Config: config, SelectTypes: 1,
		Width: uint32(p.Width), Height: uint32(p.Height), DisplayWidth: uint32(width), DisplayHeight: uint32(height),
		RateNumerator: uint32(rate.Num), RateDenominator: uint32(rate.Den),
		Flags: flag(o.unidirectional, driver.SettingUnidirectionalB) | flag(o.weighted, driver.SettingWeighted) |
			uint32(o.split)<<driver.SettingSplitShift,
	}
	if o.lookahead == 0 && config.Rate.Flags&driver.RateLookahead != 0 {
		o.lookahead = int(config.Rate.LookaheadDepth)
	}
	if o.bluray {
		o.delimiter = true
		o.pictures = min(o.references, 6)
		o.bFrames = min(o.bFrames, 3)
		e.restrictDisc(o)
	}
	if o.group > 0 {
		config.GOPLength = uint32(o.group)
	} else if o.group == 0 {
		config.GOPLength, config.Interval = 1, 0
	}
	if o.bFrames >= 0 && config.GOPLength > 1 {
		config.Interval = int32(o.bFrames) + 1
	}
	o.refresh = o.refresh || o.singleSlice

	e.selectSurfaces()
	e.controlRate()
	config.FieldMode = driver.CodeFrames
	if o.flags.Has(avcodec.FlagFieldTransform) {
		config.FieldMode = driver.CodeFields
	}
	if o.refresh && config.Interval > 1 {
		// The driver does not support this, and FFmpeg permits it. The stream then has incorrect pictures.
		e.warnings("Intra refresh needs a stream without B-frames, disabling B-frames.")
		config.Interval = 1
	}
	if err := e.configureCodec(e); err != nil {
		return err
	}
	if o.filter >= 0 && config.Interval < 5 {
		e.warnings("Temporal filtering needs at least 4 B-Frames (-bf 4).")
	}
	return nil
}

// flag returns some bits if a condition is true, and zero if not.
//
// Parameters:
//   - condition: the condition.
//   - bits: the bits.
func flag(condition bool, bits uint32) uint32 {
	if condition {
		return bits
	}
	return 0
}

// selectSurfaces calculates how many pictures can be in the encoder.
func (e *encoder) selectSurfaces() {
	o, interval := &e.options, int(e.config.Interval)
	// A card can have two encoders, and each of them must not wait for the next group of B-pictures.
	count := max(4, interval*2*2)
	asked := o.surfaces
	if o.lookahead > 0 {
		const reserve = 4 // The program can continue while the encoder examines the pictures.
		o.surfaces = max(count, o.lookahead+interval+1+reserve, asked)
	} else if asked == 0 || interval > 1 {
		o.surfaces = max(count, asked)
	}
	if asked > 0 && o.surfaces > asked {
		e.warnings(fmt.Sprintf("The options need more surfaces, increasing used surfaces %d -> %d", asked, o.surfaces))
	}
	o.surfaces = min(o.surfaces, mostRegistrations)
	o.delay = min(o.delay, o.surfaces-1)
	e.durations = make([]int64, o.surfaces+max(interval-1, 0))
}

// scale calculates the quantizer of a different type of picture.
//
// Parameters:
//   - quantizer: the quantizer of the P-pictures.
//   - factor, offset: the options of the user.
func (l *limits) scale(quantizer int, factor, offset float64) int {
	return min(max(int(float64(float64(quantizer)*math.Abs(factor))+offset+0.5), 0), l.quantizer)
}

// constantQuantizers returns the quantizers for the mode without rate control. The result is false if the user selected none.
func (e *encoder) constantQuantizers() (q driver.Quantizers, found bool) {
	o, p := &e.options, e.options.initial[0]
	if p >= 0 && o.initial[1] >= 0 && o.initial[2] >= 0 {
		return driver.Quantizers{P: uint32(p), B: uint32(o.initial[1]), I: uint32(o.initial[2])}, true
	}
	hasFactors := o.iFactor != 0 && o.bFactor != 0
	if p < 0 {
		p, hasFactors = o.quantizer, true
	}
	if p < 0 {
		return q, false
	}
	q = driver.All(p)
	if hasFactors && o.bFactor != 0 {
		q.B = uint32(e.limits.scale(p, o.bFactor, o.bOffset))
	}
	if hasFactors && o.iFactor != 0 {
		q.I = uint32(e.limits.scale(p, o.iFactor, o.iOffset))
	}
	return q, true
}

// limitQuantizers sets the limits and the first quantizers for a variable bit rate.
//
// Parameters:
//   - r: the settings to change.
func (e *encoder) limitQuantizers(r *driver.RateControl) {
	o := &e.options
	first := 26
	if o.qmin >= 0 {
		first = o.qmin
		r.Flags |= driver.RateMinimum
		r.Min = driver.All(o.qmin)
		if o.qmax >= 0 {
			first = (o.qmax + 3*o.qmin) / 4
			r.Flags |= driver.RateMaximum
			r.Max = driver.All(o.qmax)
		}
	}
	if o.initial[0] >= 0 {
		first = o.initial[0]
	}
	b, i := first, first
	if o.iFactor != 0 && o.bFactor != 0 {
		b, i = e.limits.scale(first, o.bFactor, o.bOffset), e.limits.scale(first, o.iFactor, o.iOffset)
	}
	if o.initial[1] >= 0 {
		b = o.initial[1]
	}
	if o.initial[2] >= 0 {
		i = o.initial[2]
	}
	r.Flags |= driver.RateInitial
	r.Initial = driver.Quantizers{P: uint32(first), B: uint32(b), I: uint32(i)}
}

// controlRate makes the settings that control the size of the pictures.
func (e *encoder) controlRate() {
	o, r := &e.options, &e.config.Rate
	if o.bitRate > 0 {
		r.Average = uint32(o.bitRate)
	} else if r.Average > 0 {
		r.Maximum = r.Average
	}
	if o.maxRate > 0 {
		r.Maximum = uint32(o.maxRate)
	}
	r.Passes = uint32(o.passes)
	r.CbOffset, r.CrOffset = int8(o.chroma[0]), int8(o.chroma[1])
	if o.keyFrameScale > 0 {
		r.KeyFrameScale = uint8(o.keyFrameScale)
	}

	mode := driver.RateMode(max(o.mode, 0))
	if o.mode < 0 && o.quantizer < 0 {
		mode = driver.RateVariable
	}
	if o.lossless() {
		mode = driver.RateConstantQuantizer
		r.Constant = driver.Quantizers{}
	} else if mode == driver.RateConstantQuantizer {
		if q, found := e.constantQuantizers(); found {
			r.Constant = q
		}
	} else if mode == driver.RateVariable {
		e.limitQuantizers(r)
	}
	r.Mode = mode

	if o.bufferSize > 0 {
		r.BufferSize = uint32(o.bufferSize)
	} else if r.Average > 0 {
		r.BufferSize = 2 * r.Average
	}
	if o.spatialAQ {
		r.Flags = r.Flags&^driver.RateStrengthMask | driver.RateSpatialAQ | uint32(o.strength)<<driver.RateStrengthShift
	}
	r.Flags |= flag(o.temporalAQ, driver.RateTemporalAQ) | flag(o.strictGOP, driver.RateStrictGOP) |
		flag(o.nonReferenceP, driver.RateNonReferenceP) | flag(o.zeroDelay, driver.RateZeroDelay)
	if o.lookahead > 0 {
		e.lookAhead(r)
	}
	if o.quality > 0 {
		quality := int(o.quality * 256)
		r.Quality = [2]uint8{uint8(quality >> 8), uint8(quality)}
		// Only the largest bit rate has an effect in this mode.
		r.Average, r.BufferSize, r.Maximum = 0, 0, uint32(o.maxRate)
	}
}

// lookAhead makes the settings for the analysis of the pictures that follow.
//
// Parameters:
//   - r: the settings to change.
func (e *encoder) lookAhead(r *driver.RateControl) {
	o := &e.options
	most := o.delay - int(e.config.Interval) - 4
	r.Flags &^= driver.RateLookahead
	if most < 0 {
		e.warnings("Lookahead not enabled. Increase buffer delay (-delay).")
		return
	}
	r.LookaheadDepth = uint16(min(o.lookahead, most))
	r.Flags &^= driver.RateNoSceneCut | driver.RateNoBAdapt
	r.Flags |= driver.RateLookahead | flag(o.noSceneCut, driver.RateNoSceneCut) | flag(!o.bAdapt, driver.RateNoBAdapt)
	if o.lookahead > most {
		e.warnings(fmt.Sprintf("Clipping lookahead depth to %d (from %d) due to lack of surfaces/delay", most, o.lookahead))
	}
	if o.lookaheadLevel >= 0 {
		r.LookaheadLevel = uint32(o.lookaheadLevel)
	}
}

// colors has the color properties of a stream as codes of ITU-T H.273.
type colors struct{ primaries, transfer, matrix, fullRange uint32 }

// colors selects the color properties of the stream.
func (e *encoder) colors() colors {
	c := e.parameters.Color
	if e.picture.packedRGB {
		// The encoder converts the pixels to this matrix with the limited range.
		c.Space, c.Range = avutil.SpaceBT470BG, avutil.RangeLimited
	} else if e.picture.pixels.Descriptor().Flags&avutil.PixelRGB != 0 {
		c.Space = avutil.SpaceRGB
	}
	return colors{
		primaries: uint32(avutil.ColorCode(c.Primaries)), transfer: uint32(avutil.ColorCode(c.Transfer)),
		matrix: uint32(avutil.ColorCode(c.Space)), fullRange: flag(c.Range == avutil.RangeFull, 1),
	}
}

// usability writes the color properties of the stream for H.264 and HEVC.
//
// Parameters:
//   - u: the part of the settings to change.
func (e *encoder) usability(u *driver.Usability) {
	const unknownColor, unknownFormat = 2, 5
	c := e.colors()
	u.Primaries, u.Transfer, u.Matrix, u.FullRange = c.primaries, c.transfer, c.matrix, c.fullRange
	u.HasColors = flag(c.primaries != unknownColor || c.transfer != unknownColor || c.matrix != unknownColor, 1)
	u.HasSignal = u.HasColors | flag(u.VideoFormat != unknownFormat, 1) | u.FullRange
}

// intraRefresh replaces the key frames by a periodic refresh if the user selected it.
//
// Parameters:
//   - r: the part of the settings to change.
//   - bits: the flags that turn the refresh on.
//
// It returns the flags for the settings.
func (e *encoder) intraRefresh(r *driver.Refresh, bits uint32) uint32 {
	if !e.options.refresh {
		return 0
	}
	r.Period, r.Count = e.config.GOPLength, e.config.GOPLength-1
	e.config.GOPLength = driver.InfiniteGOP
	return bits
}

// division returns how to divide a picture into slices.
func (o *options) division() driver.Slices {
	if o.sliceSize > 0 {
		return driver.Slices{Mode: driver.SliceBytes, Data: uint32(o.sliceSize)}
	}
	return driver.Slices{Mode: driver.SliceCount, Data: uint32(max(o.slices, 1))}
}

// depths returns the number of bits of the samples.
func (e *encoder) depths() driver.Depths {
	return driver.Depths{Output: uint32(e.outputDepth()), Input: uint32(e.picture.depth)}
}

// directions returns the number of references that the user selected.
func (o *options) directions() driver.References {
	return driver.References{Forward: uint32(o.references), Backward: uint32(o.references)}
}

// replace changes a setting if the user selected a value.
//
// Parameters:
//   - setting: the setting.
//   - value: the value of the option. A negative value keeps the setting.
func replace(setting *uint32, value int) {
	if value >= 0 {
		*setting = uint32(value)
	}
}

// setFlags changes some flags in a set.
//
// Parameters:
//   - set: the set.
//   - known: the flags that the options control.
//   - on: the flags from the set known that are on.
func setFlags(set *uint32, known, on uint32) { *set = *set&^known | on }

// errNoHighProfile is the error for pictures with 4:4:4 in AV1.
var errNoHighProfile = errors.New("AV1 High Profile not supported, required for 4:4:4 encoding")

// ratioSize returns the ratio of the picture with the shape of its pixels, as H.264 and HEVC need it.
//
// Parameters:
//   - p: the format of the frames.
func ratioSize(p *avcodec.Parameters) (width, height int) {
	width, height = p.Width, p.Height
	if a := p.SampleAspect; a.Num > 0 && a.Den > 0 {
		width, height = width*a.Num, height*a.Den
	}
	ratio, _ := avutil.Reduce(int64(width), int64(height), 1024*1024)
	return ratio.Num, ratio.Den
}

// renderSize returns the size of the picture with square pixels, as AV1 needs it.
//
// Parameters:
//   - p: the format of the frames.
func renderSize(p *avcodec.Parameters) (width, height int) {
	width, height = p.Width, p.Height
	a := p.SampleAspect
	if a.Num <= 0 || a.Den <= 0 {
		return width, height
	}
	switch cmp.Compare(a.Num, a.Den) {
	case 1:
		width = int(avutil.Rescale(int64(width), int64(a.Num), int64(a.Den), avutil.RoundNearest))
	case -1:
		height = int(avutil.Rescale(int64(height), int64(a.Den), int64(a.Num), avutil.RoundNearest))
	}
	return width, height
}
