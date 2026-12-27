// The calculation for a change of the pixel format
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

package vulkanfilter

import (
	"fmt"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
)

// layout tells where the components of a format are in the images.
type layout struct {
	*avutil.PixelDescriptor
	bytes  int     // The number of bytes in a channel of the images.
	levels float64 // The largest value of a component.
	unit   float64 // The value in the image for one level. A program sees the largest value of a channel as 1.
}

// layoutOf returns the layout of a format.
//
// Parameters:
//   - d: the description of the format.
func layoutOf(d *avutil.PixelDescriptor) (*layout, error) {
	first := d.Component[0]
	l := &layout{PixelDescriptor: d, bytes: (first.Depth + first.Shift + 7) / 8, levels: float64(int(1)<<first.Depth - 1)}
	const wrong = avutil.PixelFloat | avutil.PixelBitstream | avutil.PixelBayer | avutil.PixelPalette | avutil.PixelXYZ
	valid := d.Flags&wrong == 0 && d.Components >= 3 && first.Depth <= 16
	for _, c := range d.Component[:d.Components] {
		valid = valid && c.Depth == first.Depth && c.Shift == first.Shift && c.Offset%l.bytes == 0
	}
	if !valid {
		return nil, fmt.Errorf("the filter cannot change the format %s: %w", d.Name, avutil.ErrUnsupported)
	}
	l.unit = float64(int(1)<<first.Shift) / float64(int(1)<<(8*l.bytes)-1)
	return l, nil
}

// channel returns the channel of the image that contains a component.
//
// Parameters:
//   - c: the component.
func (l *layout) channel(c avutil.PixelComponent) int { return c.Offset / l.bytes }

// signal returns the factor and the offset that change a color to levels. A color is from 0 to 1, or from -0.5 to 0.5 for chroma.
//
// Parameters:
//   - component: the number of the component.
//   - full: the samples use all levels.
func (l *layout) signal(component int, full bool) (factor, offset float64) {
	step := (l.levels + 1) / 256 // The number of levels for one level of a format with 8 bits.
	chroma := component > 0 && !isRGB(l.PixelDescriptor)
	switch {
	case full && chroma:
		return l.levels, 128 * step
	case full:
		return l.levels, 0
	case chroma:
		return 224 * step, 128 * step
	}
	return 219 * step, 16 * step
}

// spaceMatrix returns the matrix that changes RGB to the colors of a format. For a format with RGB, it changes nothing.
//
// Parameters:
//   - d: the description of the format.
//   - space: the color space.
func spaceMatrix(d *avutil.PixelDescriptor, space avutil.ColorSpace) ([3][3]float64, error) {
	if isRGB(d) {
		return [3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}, nil
	}
	if space == avutil.SpaceUnspecified {
		space = avutil.SpaceSMPTE170M
	}
	matrix, ok := space.FromRGB()
	if !ok || space == avutil.SpaceRGB || space == avutil.SpaceBT2020CL {
		return matrix, fmt.Errorf("the filter does not support the color space %v: %w", space, avutil.ErrUnsupported)
	}
	return matrix, nil
}

// set calculates the values for the program. The result contains the constants of the program.
//
// Parameters:
//   - src, dst: the formats.
//   - in, out: the colors of the input and of the output. If only the arrangement of the samples changes, the output has the
//     colors of the input.
func (v *convertValues) set(src, dst *avutil.PixelDescriptor, in, out avutil.Color) ([]int32, error) {
	from, err := layoutOf(src)
	if err != nil {
		return nil, err
	}
	to, err := layoutOf(dst)
	if err != nil {
		return nil, err
	}
	matrix := [3][3]float64{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}
	fullIn, fullOut := isRGB(src) || in.Range == avutil.RangeFull, isRGB(dst) || out.Range == avutil.RangeFull
	if isRGB(src) != isRGB(dst) {
		decode, err := spaceMatrix(src, in.Space)
		if err != nil {
			return nil, err
		}
		encode, err := spaceMatrix(dst, out.Space)
		if err != nil {
			return nil, err
		}
		if matrix = encode; isRGB(dst) {
			matrix = scaling.Inverse(decode)
		}
	}
	for i := range matrix {
		factorOut, offsetOut := to.signal(i, fullOut)
		constant := offsetOut
		for j, m := range matrix[i] {
			factorIn, offsetIn := from.signal(j, fullIn)
			factor := m * factorOut / factorIn
			v.rows[i][j] = float32(factor / from.unit)
			constant -= float64(factor * offsetIn)
		}
		v.rows[i][3] = float32(constant)
	}
	v.alpha, v.output = float32(to.levels/from.levels/from.unit), float32(to.unit)
	return constantsFor(from, to), nil
}

// constantsFor returns the constants of the program convert.
//
// Parameters:
//   - from, to: the layouts of the input and of the output.
func constantsFor(from, to *layout) []int32 {
	constants := make([]int32, 18)
	for i := range 4 {
		constants[i], constants[8+i] = -1, 0xffff
	}
	for i, c := range from.Component[:from.Components] {
		constants[i], constants[4+i] = int32(c.Plane), int32(from.channel(c))
	}
	for i, c := range to.Component[:to.Components] {
		shift := 4 * to.channel(c)
		constants[8+c.Plane] &^= 15 << shift
		constants[8+c.Plane] |= int32(i) << shift
	}
	copy(constants[12:], []int32{
		int32(to.Planes()), 1 << from.ChromaShiftX, 1 << from.ChromaShiftY, 1 << to.ChromaShiftX, 1 << to.ChromaShiftY, int32(to.levels),
	})
	return constants
}
