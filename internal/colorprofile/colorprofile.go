// Copyright (c) 2022 Niklas Haas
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

// Ported to Go from libavcodec/fflcms2.c in FFmpeg 9.1.

// Package colorprofile makes and examines the color profiles of the International Color Consortium.
package colorprofile

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/lcms"
)

// Engine makes and examines color profiles.
type Engine struct {
	context *lcms.Context
	curves  map[avutil.ColorTransfer]*lcms.ToneCurve // The curves that the engine made before.
}

// NewEngine returns an [Engine].
func NewEngine() (*Engine, error) {
	context, err := lcms.NewContext(nil, nil)
	return &Engine{context, map[avutil.ColorTransfer]*lcms.ToneCurve{}}, err
}

// inverse returns 1/v. The division occurs when the program runs, because Go calculates constants with a higher precision than C.
func inverse(v float64) float64 { return 1 / v }

// linearStart returns the parameters of a curve that is a line near black, and then a power function.
//
// Parameters:
//   - exponent: the exponent.
//   - scale: the factor of the power function from light to values.
//   - slope: the factor of the line from light to values.
//   - end: the light at the end of the line.
func linearStart(exponent, scale, slope, end float64) []float64 {
	return []float64{exponent, inverse(scale), 1 - inverse(scale), inverse(slope), slope * end}
}

// curve returns the function from values to light. The error is [avutil.ErrUnsupported] if a profile cannot contain the function.
//
// Parameters:
//   - transfer: the opposite function.
func (e *Engine) curve(transfer avutil.ColorTransfer) (*lcms.ToneCurve, error) {
	const power, powerWithLine, logarithm = 2, 4, 8 // The numbers of the types of curves.
	if c := e.curves[transfer]; c != nil {
		return c, nil
	}
	kind, parameters := int32(powerWithLine), []float64(nil)
	switch transfer {
	case avutil.TransferLinear:
		kind, parameters = 1, []float64{1}
	case avutil.TransferGamma22:
		kind, parameters = 1, []float64{2.2}
	case avutil.TransferGamma28:
		kind, parameters = 1, []float64{2.8}
	case avutil.TransferBT709, avutil.TransferSMPTE170M, avutil.TransferBT202010, avutil.TransferBT202012:
		parameters = linearStart(inverse(0.45), 1.099296826809442, 4.5, 0.018053968510807)
	case avutil.TransferSMPTE240M:
		parameters = linearStart(inverse(0.45), 1.1115, 4, 0.0228)
	case avutil.TransferIEC6196621:
		parameters = linearStart(2.4, 1.055, 12.92, 0.0031308)
	case avutil.TransferLog:
		kind, parameters = logarithm, []float64{1, 10, 2, -1, 0}
	case avutil.TransferLogSqrt:
		kind, parameters = logarithm, []float64{1, 10, 2.5, -1, 0}
	case avutil.TransferSMPTE428:
		kind, parameters = power, []float64{2.6, math.Pow(52.37/48.0, inverse(2.6)), 0}
	default:
		return nil, fmt.Errorf("color profile with the transfer function %v: %w", transfer, avutil.ErrUnsupported)
	}
	c, err := e.context.BuildParametricToneCurve(kind, parameters)
	if err == nil {
		e.curves[transfer] = c
	}
	return c, err
}

// Generate makes the contents of a profile.
//
// Parameters:
//   - primaries, transfer: the color space.
func (e *Engine) Generate(primaries avutil.ColorPrimaries, transfer avutil.ColorTransfer) ([]byte, error) {
	gamut, known := primaries.Gamut()
	if !known {
		return nil, fmt.Errorf("color profile with the primaries %v: %w", primaries, avutil.ErrUnsupported)
	}
	curve, err := e.curve(transfer)
	if err != nil {
		return nil, err
	}
	color := func(c avutil.Chromaticity) lcms.CIExyY { return lcms.CIExyY{X: c.X.Float(), Y: c.Y.Float(), YY: 1} }
	white := color(gamut.White)
	profile, err := e.context.CreateRGBProfile(&white, &lcms.CIExyYTRIPLE{
		Red: color(gamut.Red), Green: color(gamut.Green), Blue: color(gamut.Blue),
	}, []*lcms.ToneCurve{curve, curve, curve})
	if err != nil {
		return nil, err
	}
	defer profile.CloseProfile()
	return profile.SaveProfileToMem()
}

// Detect finds the color space that a profile describes. A property is zero if no known color space is near.
//
// Parameters:
//   - data: the contents of the profile.
func (e *Engine) Detect(data []byte) (primaries avutil.ColorPrimaries, transfer avutil.ColorTransfer, err error) {
	profile, err := e.context.OpenProfileFromMem(data)
	if err != nil {
		return 0, 0, fmt.Errorf("color profile: %w: %w", err, avutil.ErrInvalidData)
	}
	defer profile.CloseProfile()
	if err = correctWhite(profile); err != nil {
		return 0, 0, err
	}
	gamut, err := e.gamut(profile)
	if err != nil {
		return 0, 0, err
	}
	transfer, err = e.transfer(profile)
	return gamut.Primaries(), transfer, err
}

// chromaticity removes the brightness from a color.
//
// Parameters:
//   - c: the color.
func chromaticity(c lcms.CIEXYZ) avutil.Chromaticity {
	const precision = 100000
	k := 1 / (c.X + c.Y + c.Z)
	return avutil.Chromaticity{X: avutil.FromFloat(k*c.X, precision), Y: avutil.FromFloat(k*c.Y, precision)}
}

// correctWhite replaces an incorrect white point. A profile with version 4 must contain the white point D50 if its intent is
// colorimetric, but many profiles have a different one.
//
// Parameters:
//   - profile: the profile.
func correctWhite(profile *lcms.Profile) error {
	const version4, x, y, largestError = 0x4000000, 0.3457, 0.3585, 0.001
	intent := profile.GetHeaderRenderingIntent()
	if profile.GetEncodedICCversion() < version4 || intent != lcms.IntentRelativeColorimetric && intent != lcms.IntentAbsoluteColorimetric {
		return nil
	}
	tag, _ := profile.ReadTag(lcms.SigMediaWhitePointTag)
	white, isColor := tag.(*lcms.CIEXYZ)
	if !isColor || white == nil {
		return fmt.Errorf("white point of the color profile: %w", avutil.ErrInvalidData)
	}
	c := chromaticity(*white)
	if math.Abs(c.X.Float()-x)+math.Abs(c.Y.Float()-y) <= largestError {
		return nil
	}
	return profile.WriteTag(lcms.SigMediaWhitePointTag, &lcms.CIEXYZ{X: x / y * white.Y, Y: white.Y, Z: (1 - x - y) / y * white.Y})
}

// convert returns the numbers that a transform makes from pixels.
//
// Parameters:
//   - transform: the transform from 8-bit RGB to 64-bit numbers. The function deletes it.
//   - pixels: the pixels.
//   - components: the number of results for each pixel.
func convert(transform *lcms.Transform, pixels []byte, components int) []float64 {
	const channels, size = 3, 8
	defer transform.DeleteTransform()
	count := len(pixels) / channels
	buffer := make([]byte, size*components*count)
	transform.DoTransform(pixels, buffer, uint32(count))
	result := make([]float64, components*count)
	for i := range result {
		result[i] = math.Float64frombits(binary.NativeEndian.Uint64(buffer[size*i:]))
	}
	return result
}

// gamut returns the colors of red, green, blue and white in a profile.
//
// Parameters:
//   - profile: the profile.
func (e *Engine) gamut(profile *lcms.Profile) (avutil.Gamut, error) {
	const full = math.MaxUint8
	xyz, err := e.context.CreateXYZProfile()
	if err != nil {
		return avutil.Gamut{}, err
	}
	defer xyz.CloseProfile()
	// The eye must not adapt to the white of the profile, because the colors must not change.
	previous := e.context.SetAdaptationState(0)
	transform, err := e.context.CreateTransform(profile, lcms.TypeRGB8, xyz, lcms.TypeXYZDbl, lcms.IntentAbsoluteColorimetric,
		lcms.FlagsNoCache|lcms.FlagsNoOptimize)
	e.context.SetAdaptationState(previous)
	if err != nil {
		return avutil.Gamut{}, fmt.Errorf("color profile that is not for RGB: %w: %w", err, avutil.ErrInvalidData)
	}
	v := convert(transform, []byte{full, 0, 0, 0, full, 0, 0, 0, full, full, full, full}, 3)
	color := func(i int) avutil.Chromaticity { return chromaticity(lcms.CIEXYZ{X: v[3*i], Y: v[3*i+1], Z: v[3*i+2]}) }
	return avutil.Gamut{Red: color(0), Green: color(1), Blue: color(2), White: color(3)}, nil
}

// transfer returns the first transfer function that is near the one in a profile, or zero.
//
// Parameters:
//   - profile: the profile.
func (e *Engine) transfer(profile *lcms.Profile) (avutil.ColorTransfer, error) {
	const largestError = 0.01
	// These are shades of gray. The first one is not black, because some functions are not defined for black. The value 2 is
	// the same as in FFmpeg.
	shades := [...]byte{1, 17, 34, 51, 68, 85, 2, 119, 136, 153, 170, 187, 204, 221, 238, 255}
	var pixels []byte
	for _, v := range shades {
		pixels = append(pixels, v, v, v)
	}
	white := lcms.D50xyY()
	for transfer := avutil.TransferBT709; transfer <= avutil.TransferAribStdB67; transfer++ {
		curve, err := e.curve(transfer)
		if err != nil {
			continue
		}
		reference, err := e.context.CreateGrayProfile(&white, curve)
		if err != nil {
			return 0, err
		}
		transform, err := e.context.CreateTransform(profile, lcms.TypeRGB8, reference, lcms.TypeGrayDbl, lcms.IntentRelativeColorimetric,
			lcms.FlagsNoCache|lcms.FlagsNoOptimize)
		if err != nil {
			reference.CloseProfile()
			return 0, fmt.Errorf("color profile that is not for RGB: %w: %w", err, avutil.ErrInvalidData)
		}
		sum := 0.0
		for i, v := range convert(transform, pixels, 1) {
			sum += math.Abs(float64(shades[i])/math.MaxUint8 - v)
		}
		reference.CloseProfile()
		if sum < largestError {
			return transfer, nil
		}
	}
	return avutil.TransferUnspecified, nil
}
