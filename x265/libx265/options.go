// Options of the H.265 encoder
// Copyright (c) 2013-2014 Derek Buitenhuis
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

// Ported to Go from libavcodec/libx265.c in FFmpeg 9.1.

package libx265

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/x265"
)

// optionNames has the names of all options.
var optionNames = strings.Fields("crf qp forced-idr preset tune profile x265-stats udu_sei a53cc x265-params dolbyvision " +
	"flags strict stats b bufsize maxrate bf g i_qfactor b_qfactor qmin qmax qdiff qblur qcomp refs keyint_min threads " +
	"rc_init_occupancy sar bitexact")

// options has the options that the encoder needs after its start.
type options struct {
	*avutil.Options

	flags              avcodec.Flags
	compliance         avutil.Compliance
	bitRate            int
	bufferStart        int  // The initial contents of the rate buffer in bits.
	vision             int  // Refer to [dovi.ConfigureEncoder].
	forcedIDR          bool // An I-picture that the program selects is always the start of a group.
	captions, userData bool // Write this information of the frames.
}

// readOptions reads the options that the encoder needs after its start.
//
// Parameters:
//   - o: the options of the user.
func readOptions(o *avutil.Options) options {
	v := options{
		Options: o, flags: avcodec.ReadFlags(o), compliance: o.Compliance(),
		bitRate: o.Int("b", 0, 0, math.MaxInt), vision: o.AutoBool("dolbyvision"),
		forcedIDR: o.Bool("forced-idr", false), captions: o.Bool("a53cc", false), userData: o.Bool("udu_sei", false),
	}
	o.String("sar", "") // The frames have the correct value.
	o.Bool("bitexact", false)
	return v
}

// configure makes the settings of x265 from the options and from the format of the frames. The sequence is important, because some
// options change several settings.
func (e *encoder) configure() (*x265.Parameters, error) {
	o := &e.options
	preset, tune, depth := o.String("preset", "medium"), o.String("tune", ""), e.format.Component[0].Depth
	p, err := x265.Preset(depth, preset, tune)
	if err != nil {
		return nil, fmt.Errorf("Error setting preset/tune %s/%s. Possible presets: %s. Possible tunes: %s", preset, tune,
			strings.Join(x265.PresetNames(), " "), strings.Join(x265.TuneNames(), " "))
	}
	p.LogLevel = x265.LogWarning
	p.FrameThreads = o.NamedInt("threads", 0, 0, math.MaxInt32, map[string]int{"auto": 0})
	p.PSNR, p.OpenGOP = o.flags.Has(avcodec.FlagPSNR), !o.flags.Has(avcodec.FlagClosedGroup)
	for _, change := range []func(*x265.Parameters) error{
		e.describe, e.describeLight, o.setRates, o.setStructure, o.setOwn, o.setPasses,
	} {
		if err := change(p); err != nil {
			return nil, err
		}
	}
	if profile := o.String("profile", ""); profile != "" {
		if err := p.ApplyProfile(profile); err != nil {
			return nil, fmt.Errorf("Invalid or incompatible profile set: %s. Possible profiles: %s", profile,
				strings.Join(x265.ProfileNames(), " "))
		}
	}
	return p, o.Err()
}

// describe changes the settings that tell the format of the frames.
//
// Parameters:
//   - p: the settings.
func (e *encoder) describe(p *x265.Parameters) error {
	f, d := &e.parameters, &p.Display
	p.Width, p.Height = f.Width, f.Height
	p.FrameRateNum, p.FrameRateDen = f.TimeBase.Den, f.TimeBase.Num
	if f.FrameRate.Num > 0 && f.FrameRate.Den > 0 {
		p.FrameRateNum, p.FrameRateDen = f.FrameRate.Num, f.FrameRate.Den
	}
	// The largest block must not be larger than the picture.
	switch smaller := min(f.Width, f.Height); {
	case smaller < 16:
		return fmt.Errorf("Image size is too small (%dx%d).", f.Width, f.Height)
	case smaller < 32:
		p.MaxCUSize = 16
	case smaller < 64:
		p.MaxCUSize = 32
	}

	d.SignalTypePresent = true
	isRGB := e.format.Flags&avutil.PixelRGB != 0
	if d.FullRange = f.Color.Range == avutil.RangeFull; f.Color.Range == avutil.RangeUnknown {
		d.FullRange = isRGB || e.format.ForcedFullRange()
	}
	c := &f.Color
	if c.Primaries != avutil.PrimariesUnspecified || c.Transfer != avutil.TransferUnspecified || c.Space != avutil.SpaceUnspecified {
		d.ColorPresent = true
		d.Primaries, d.Transfer, d.Matrix = avutil.ColorCode(c.Primaries), avutil.ColorCode(c.Transfer), avutil.ColorCode(c.Space)
		if c.Transfer == avutil.TransferAribStdB67 {
			p.TransferPreferred = d.Transfer
		}
	}
	switch {
	case e.format.Components == 1:
		p.ColorSpace = x265.Chroma400
	case e.format.ChromaShiftX == 0:
		p.ColorSpace = x265.Chroma444
	case e.format.ChromaShiftY == 0:
		p.ColorSpace = x265.Chroma422
	default:
		p.ColorSpace = x265.Chroma420
		if c.Location != avutil.ChromaUnspecified {
			d.ChromaLocationPresent = true
			d.ChromaLocationTop, d.ChromaLocationBottom = int(c.Location)-1, int(c.Location)-1
		}
	}
	if isRGB {
		d.Matrix, d.ColorPresent = 0, true
	}
	if aspect := f.SampleAspect; aspect.Num > 0 && aspect.Den > 0 {
		aspect, _ = avutil.Reduce(int64(aspect.Num), int64(aspect.Den), math.MaxUint16)
		return parse(p, "sar", fmt.Sprintf("%d:%d", aspect.Num, aspect.Den))
	}
	return nil
}

// describeLight copies the properties of the display and the light levels.
//
// Parameters:
//   - p: the settings.
func (e *encoder) describeLight(p *x265.Parameters) error {
	list := e.parameters.SideData
	if light, found := avcodec.UnpackSideData[avcodec.ContentLight](list.Get(avcodec.SideContentLightLevel)); found {
		p.MaxCLL, p.MaxFALL = int(light.Max), int(light.MaxAverage)
	}
	display, found := avcodec.UnpackSideData[avcodec.MasteringDisplay](list.Get(avcodec.SideMasteringDisplay))
	if !found {
		return nil
	}
	// scale converts a value to a number of small units.
	scale := func(v avcodec.SideRational, unit int) int64 {
		return avutil.RescaleTime(1, avutil.Rational{Num: int(v.Num), Den: int(v.Den)}, avutil.Rational{Num: 1, Den: unit})
	}
	var text strings.Builder
	points := append(display.Primaries[:], display.WhitePoint)
	for _, point := range []struct {
		name  string
		index int
	}{{"G", 1}, {"B", 2}, {"R", 0}, {"WP", 3}} {
		fmt.Fprintf(&text, "%s(%d,%d)", point.name, scale(points[point.index][0], 50000), scale(points[point.index][1], 50000))
	}
	fmt.Fprintf(&text, "L(%d,%d)", scale(display.MaxLuminance, 10000), scale(display.MinLuminance, 10000))
	return parse(p, "master-display", text.String())
}

// parse gives an option to the parser of x265.
//
// Parameters:
//   - p: the settings.
//   - name, value: the option.
func parse(p *x265.Parameters, name, value string) error {
	if err := p.Parse(name, value); err != nil && !errors.Is(err, x265.ErrOptionName) {
		return fmt.Errorf("Invalid value %s for param \"%s\": %w", value, name, err)
	}
	return nil
}

// setIntegers gives positive integers to the parser of x265 if the user gave the options.
//
// Parameters:
//   - p: the settings.
//   - pairs: the names of the options here and in x265, and the smallest value.
func (o *options) setIntegers(p *x265.Parameters, pairs ...integerPair) error {
	for _, pair := range pairs {
		if v := o.Int(pair.name, -1, math.MinInt32, math.MaxInt32); v >= pair.least {
			if err := parse(p, pair.own, fmt.Sprint(v)); err != nil {
				return err
			}
		}
	}
	return nil
}

// integerPair connects an option of the program to an option of x265.
type integerPair struct {
	name, own string
	least     int
}

// setRates changes the settings of the rate control.
//
// Parameters:
//   - p: the settings.
func (o *options) setRates(p *x265.Parameters) error {
	r := &p.Rate
	quality, quantizer := o.Float("crf", -1, -1, math.MaxFloat32), o.Int("qp", -1, -1, math.MaxInt32)
	switch {
	case quality >= 0:
		text := fmt.Sprintf("%2.2f", float32(quality))
		if err := p.Parse("crf", text[:min(len(text), 5)]); err != nil { // The C program has space for 5 characters.
			return fmt.Errorf("Invalid crf: %2.2f.", quality)
		}
	case o.bitRate > 0:
		r.Bitrate, r.Method = o.bitRate/1000, x265.RateABR
	case quantizer >= 0:
		if err := parse(p, "qp", fmt.Sprint(quantizer)); err != nil {
			return err
		}
	}
	if err := o.setIntegers(p, integerPair{"qmin", "qpmin", 0}, integerPair{"qmax", "qpmax", 0}, integerPair{"qdiff", "qpstep", 0}); err != nil {
		return err
	}
	for _, names := range [][2]string{{"qblur", "qblur"}, {"qcomp", "qcomp"}, {"i_qfactor", "ipratio"}, {"b_qfactor", "pbratio"}} {
		if v := o.Float(names[0], -1, -math.MaxFloat32, math.MaxFloat32); v >= 0 {
			if err := parse(p, names[1], fmt.Sprintf("%2.2f", float32(v))); err != nil {
				return err
			}
		}
	}
	size := o.Int("bufsize", 0, math.MinInt32, math.MaxInt32)
	r.VBVBufferSize = size / 1000
	if o.bufferStart = o.Int("rc_init_occupancy", 0, math.MinInt32, math.MaxInt32); o.bufferStart == 0 {
		o.bufferStart = size * 3 / 4
	}
	r.VBVMaxBitrate = o.Int("maxrate", 0, 0, math.MaxInt) / 1000
	return nil
}

// setStructure changes the settings for the structure of the stream.
//
// Parameters:
//   - p: the settings.
func (o *options) setStructure(p *x265.Parameters) error {
	if !o.flags.Has(avcodec.FlagGlobalHeader) {
		p.RepeatHeaders = true
	}
	return o.setIntegers(p, integerPair{"g", "keyint", 0}, integerPair{"keyint_min", "min-keyint", 1}, integerPair{"bf", "bframes", 0},
		integerPair{"refs", "ref", 0})
}

// setOwn applies the options that have the names of the command x265.
//
// Parameters:
//   - p: the settings.
func (o *options) setOwn(p *x265.Parameters) error {
	pairs, err := avutil.ParsePairs(o.String("x265-params", ""), "=", ":")
	if err != nil {
		return fmt.Errorf("x265-params: %w", err)
	}
	// The dictionary of FFmpeg keeps one value for each name. It puts the last entry at the position of an entry that it removes.
	list := pairs[:0]
	for _, pair := range pairs {
		for i := range list {
			if strings.EqualFold(list[i][0], pair[0]) {
				list[i] = list[len(list)-1]
				list = list[:len(list)-1]
				break
			}
		}
		list = append(list, pair)
	}
	for _, pair := range list {
		name, value := pair[0], pair[1]
		if strings.HasPrefix(name, "alpha") {
			return errors.New("Alpha encoding was requested through an unsupported option when no alpha plane is present")
		}
		switch err := p.Parse(name, value); {
		case errors.Is(err, x265.ErrOptionName):
			o.Warnings = append(o.Warnings, fmt.Sprintf("Unknown option: %s.", name))
		case errors.Is(err, x265.ErrOptionUnsupported):
			o.Warnings = append(o.Warnings, fmt.Sprintf("This version does not support the option %s=%s.", name, value))
		case err != nil:
			o.Warnings = append(o.Warnings, fmt.Sprintf("Invalid value for %s: %s.", name, value))
		}
	}
	return nil
}

// setPasses changes the settings for the statistics of several passes and for the rate buffer.
//
// Parameters:
//   - p: the settings.
func (o *options) setPasses(p *x265.Parameters) error {
	pass := ""
	if o.flags.Has(avcodec.FlagFirstPass) {
		pass = "1"
	} else if o.flags.Has(avcodec.FlagSecondPass) {
		pass = "2"
	}
	// The program gives the path in the option "stats", but the option of this encoder has priority.
	path := o.String("x265-stats", o.String("stats", ""))
	for name, value := range map[string]string{"pass": pass, "stats": path} {
		if value != "" {
			if err := parse(p, name, value); err != nil {
				return err
			}
		}
	}
	if r := &p.Rate; r.VBVBufferSize != 0 && o.bufferStart > 1000 && r.VBVBufferInit == 0.9 {
		r.VBVBufferInit = float64(float32(o.bufferStart) / 1000)
	}
	return nil
}
