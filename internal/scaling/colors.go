// the filters that change the size and the format of pictures
// Copyright (c) 2007 Bobby Bingham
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

// Ported to Go from libavfilter/vf_scale.c and libavfilter/scale_eval.c in FFmpeg 9.1.

package scaling

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/swscale"
)

// Overrides contains the color properties from the user. A property is nil if the user did not set it.
type Overrides struct {
	Space     *avutil.ColorSpace
	Range     *avutil.ColorRange
	Primaries *avutil.ColorPrimaries
	Transfer  *avutil.ColorTransfer
	Location  *avutil.ChromaLocation
}

// Apply changes the color properties of a frame.
//
// Parameters:
//   - c: the properties.
func (v *Overrides) Apply(c *avutil.Color) {
	Replace(&c.Space, v.Space)
	Replace(&c.Range, v.Range)
	Replace(&c.Primaries, v.Primaries)
	Replace(&c.Transfer, v.Transfer)
	Replace(&c.Location, v.Location)
}

// Replace writes a value if it is not nil.
//
// Parameters:
//   - dst: the variable.
//   - value: the new value, or nil.
func Replace[T any](dst, value *T) {
	if value != nil {
		*dst = *value
	}
}

// These tables give the names that the filters have for the color properties. FFmpeg does not use the usual names.
var (
	spaceNames = map[string]avutil.ColorSpace{
		"bt601": avutil.SpaceBT470BG, "bt470": avutil.SpaceBT470BG, "smpte170m": avutil.SpaceBT470BG,
		"bt470bg": avutil.SpaceBT470BG, "bt709": avutil.SpaceBT709, "fcc": avutil.SpaceFCC,
		"smpte240m": avutil.SpaceSMPTE240M, "bt2020": avutil.SpaceBT2020NCL, "bt2020nc": avutil.SpaceBT2020NCL,
	}
	rangeNames = map[string]avutil.ColorRange{
		"full": avutil.RangeFull, "jpeg": avutil.RangeFull, "pc": avutil.RangeFull,
		"limited": avutil.RangeLimited, "mpeg": avutil.RangeLimited, "tv": avutil.RangeLimited,
	}
	locationNames  = map[string]avutil.ChromaLocation{"unknown": avutil.ChromaUnspecified}
	primariesNames = map[string]avutil.ColorPrimaries{"jedec-p22": avutil.PrimariesEBU3213}
	transferNames  = map[string]avutil.ColorTransfer{
		"gamma22": avutil.TransferGamma22, "gamma28": avutil.TransferGamma28,
		"srgb": avutil.TransferIEC6196621, "xvycc": avutil.TransferIEC6196624,
	}
)

// colorOption reads a color property. The result is nil if the option is not set, or if the user wants the automatic
// value.
//
// Parameters:
//   - o: the set of options.
//   - name: the name of the option.
//   - names: the names that are different from the usual names of FFmpeg.
//   - parse: finds the value for a usual name or for a number.
//   - supported: tells if the filter supports a value. It can be nil.
func colorOption[T ~int](o *avutil.Options, name string, names map[string]T, parse func(string) (T, error), supported func(T) bool) *T {
	return avutil.Option(o, name, nil, func(s string) (*T, error) {
		if s == "auto" || s == "-1" {
			return nil, nil
		}
		value, ok := names[s]
		if !ok {
			var err error
			if value, err = parse(s); err != nil {
				return nil, err
			}
		}
		if supported != nil && !supported(value) {
			return nil, fmt.Errorf("the scaler does not support %q", s)
		}
		return &value, nil
	})
}

// NewOverrides reads the color properties for one side of the filter.
//
// Parameters:
//   - o: the set of options.
//   - side: "in_" or "out_".
func NewOverrides(o *avutil.Options, side string) Overrides {
	v := Overrides{
		Space:     colorOption(o, side+"color_matrix", spaceNames, avutil.ParseColorSpace, swscale.SupportsSpace),
		Range:     colorOption(o, side+"range", rangeNames, avutil.ParseColorRange, nil),
		Primaries: colorOption(o, side+"primaries", primariesNames, avutil.ParseColorPrimaries, swscale.SupportsPrimaries),
		Transfer:  colorOption(o, side+"transfer", transferNames, avutil.ParseColorTransfer, swscale.SupportsTransfer),
		Location:  colorOption(o, side+"chroma_loc", locationNames, avutil.ParseChromaLocation, nil),
	}
	if v.Range != nil && *v.Range == avutil.RangeUnknown {
		v.Range = nil
	}
	if v.Location != nil && *v.Location == avutil.ChromaUnspecified {
		v.Location = nil
	}
	return v
}

// Inverse returns the inverse of a matrix for three colors.
//
// Parameters:
//   - m: the matrix.
func Inverse(m [3][3]float64) (result [3][3]float64) {
	// cofactor returns the determinant of the matrix without one row and one column.
	cofactor := func(i, j int) float64 {
		r1, r2, c1, c2 := (i+1)%3, (i+2)%3, (j+1)%3, (j+2)%3
		return float64(m[r1][c1]*m[r2][c2]) - float64(m[r1][c2]*m[r2][c1])
	}
	determinant := 0.0
	for j := range 3 {
		determinant += float64(m[0][j] * cofactor(0, j))
	}
	for i := range 3 {
		for j := range 3 {
			result[i][j] = cofactor(j, i) / determinant
		}
	}
	return result
}
