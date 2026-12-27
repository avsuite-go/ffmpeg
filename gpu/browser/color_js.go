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
package browser

import (
	"fmt"
	"strings"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// affine converts the values of a pixel. Row i has the factors of the 3 input values for the output value i, and then a constant.
type affine [3][4]float64

// after returns the conversion that does the other conversion first.
//
// Parameters:
//   - first: the other conversion.
func (a affine) after(first affine) (result affine) {
	for i := range result {
		for j := range result[i] {
			for k := range 3 {
				result[i][j] += float64(a[i][k] * first[k][j])
			}
		}
		result[i][3] += a[i][3]
	}
	return result
}

// inverse returns the opposite conversion.
func (a affine) inverse() (result affine) {
	// cofactor returns the determinant of the matrix without one row and one column.
	cofactor := func(i, j int) float64 {
		r1, r2, c1, c2 := (i+1)%3, (i+2)%3, (j+1)%3, (j+2)%3
		return float64(a[r1][c1]*a[r2][c2]) - float64(a[r1][c2]*a[r2][c1])
	}
	determinant := 0.0
	for j := range 3 {
		determinant += float64(a[0][j] * cofactor(0, j))
	}
	for i := range 3 {
		for j := range 3 {
			result[i][j] = cofactor(j, i) / determinant
			result[i][3] -= float64(result[i][j] * a[j][3])
		}
	}
	return result
}

// colorCode returns the conversion from red, green and blue between 0 and 1 to the values in a frame.
//
// Parameters:
//   - f: the pixel format of the frame.
//   - c: the colors of the frame.
func colorCode(f avutil.PixelFormat, c avutil.Color) (affine, error) {
	d := f.Descriptor()
	depth := d.Component[0].Depth
	limit := float64(limitOf(d.Component[0]))
	if d.Flags&avutil.PixelRGB != 0 {
		return affine{{limit, 0, 0, 0}, {0, limit, 0, 0}, {0, 0, limit, 0}}, nil
	}
	space := c.Space
	if space == avutil.SpaceUnspecified {
		space = avutil.SpaceSMPTE170M // The scaler in Go uses the same one.
	}
	matrix, ok := space.FromRGB()
	if !ok {
		return affine{}, fmt.Errorf("the filter does not support the color space %v: %w", space, avutil.ErrUnsupported)
	}
	unit := float64(int(1) << (depth - 8))
	luma, chroma, black := 219*unit, 224*unit, 16*unit
	if c.Range == avutil.RangeFull {
		luma, chroma, black = limit, limit, 0
	}
	var result affine
	for i, row := range matrix {
		factor, start := chroma, 128*unit
		if i == 0 {
			factor, start = luma, black
		}
		for j, v := range row {
			result[i][j] = v * factor
		}
		result[i][3] = start
	}
	return result, nil
}

// colorChange is the change of the colors between two frames. Only one of the fields before and later is not nil if a value of the output
// depends on more than one value of the input.
type colorChange struct {
	before *affine // The conversion before the change of the size. It is for frames whose input has all colors for each pixel.
	later  *affine // The conversion after the change of the size.
	alpha  float64 // The factor for the alpha. It is 0 if the input has no alpha.
	opaque int     // The largest value of the alpha.
}

// newColorChange calculates the change.
//
// Parameters:
//   - dst, src: the frames. Only their properties are necessary.
func newColorChange(dst, src *avutil.Frame) (colorChange, error) {
	in, out := src.PixelFormat.Descriptor(), dst.PixelFormat.Descriptor()
	change := colorChange{opaque: limitOf(out.Component[0])}
	if in.Components == 4 {
		change.alpha = float64(change.opaque) / float64(limitOf(in.Component[3]))
	}
	from, err := colorCode(src.PixelFormat, src.Color)
	if err != nil {
		return change, err
	}
	to, err := colorCode(dst.PixelFormat, dst.Color)
	if err != nil {
		return change, err
	}
	total := to.after(from.inverse())
	mixed := false
	for i := range total {
		for j, v := range total[i][:3] {
			if i != j {
				if v > -1e-9 && v < 1e-9 {
					total[i][j] = 0
				}
				mixed = mixed || total[i][j] != 0
			}
		}
	}
	complete := func(d *avutil.PixelDescriptor) bool { return d.ChromaShiftX == 0 && d.ChromaShiftY == 0 }
	switch {
	case !mixed || complete(out):
		change.later = &total
	case complete(in):
		change.before = &total
	default:
		return change, fmt.Errorf("the filter cannot change the color space of frames without full chroma: %w", avutil.ErrUnsupported)
	}
	return change, nil
}

// expression writes the calculation of one value.
//
// Parameters:
//   - a: the conversion. If it is nil, the value does not change.
//   - c: the index of the value.
//   - value: the format for the name of an input value. Its parameter is the index of the value.
func (a *affine) expression(c int, value string) string {
	if a == nil {
		return fmt.Sprintf(value, c)
	}
	var terms []string
	for i, factor := range a[c][:3] {
		if factor != 0 {
			terms = append(terms, fmt.Sprintf("f32(%.9g) * "+value, factor, i))
		}
	}
	return fmt.Sprintf("(%s + f32(%.9g))", strings.Join(terms, " + "), a[c][3])
}

// load returns the expression for an input value before the change of the size.
//
// Parameters: refer to [affine.expression].
func (c *colorChange) load(component int, value string) string {
	switch {
	case component < 3:
		return c.before.expression(component, value)
	case c.alpha == 0:
		return "1.0"
	}
	return fmt.Sprintf(value, component)
}

// store returns the expression for an output value after the change of the size.
//
// Parameters: refer to [affine.expression].
func (c *colorChange) store(component int, value string) string {
	switch {
	case component < 3:
		return c.later.expression(component, value)
	case c.alpha == 0:
		return fmt.Sprintf("%d.0", c.opaque)
	}
	return fmt.Sprintf("f32(%.9g) * "+value, c.alpha, component)
}

// needed returns the values that the output values depend on.
//
// Parameters:
//   - components: the indices of the output values.
func (c *colorChange) needed(components []int) (inputs []int) {
	for i := range 4 {
		for _, component := range components {
			if i == component || c.later != nil && i < 3 && component < 3 && c.later[component][i] != 0 {
				inputs = append(inputs, i)
				break
			}
		}
	}
	return inputs
}
