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

// Ported to Go from libavfilter/vf_scale_cuda.c in FFmpeg 9.1.

package cudafilter

import (
	"errors"
	"math"

	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
)

// prepare makes the passes for a size of the input, if the last ones are for a different size. The context of the device must be
// active.
//
// Parameters:
//   - width, height: the size of the visible part of the input.
//   - cropped: not all of the input is visible.
func (s *scale) prepare(width, height int, cropped bool) error {
	if c := s.chain; c != nil && c.width == width && c.height == height && c.cropped == cropped {
		return nil
	}
	next := &chain{kernels: s.kernels, width: width, height: height, cropped: cropped}
	if err := s.plan(next); err != nil {
		return errors.Join(err, next.close())
	}
	last := s.chain
	s.chain = next
	if last == nil {
		return nil
	}
	return errors.Join(s.kernels.CUDA.Wait(), last.close()) // The card can still use the last filters.
}

// plan adds the passes to a chain.
//
// Parameters:
//   - c: the chain with the size of the input.
func (s *scale) plan(c *chain) error {
	out := s.context.Outputs[0]
	resized := c.width != out.Width || c.height != out.Height
	switch {
	case s.conversion != sameModel && resized:
		return s.planConversion(c)
	case s.conversion == sameModel && s.usesFilters(c):
		return s.planFilters(c)
	}
	selected := s.algorithm
	if s.conversion != sameModel || !resized && s.src == s.dst && selected == usual {
		selected = nearest
	}
	c.mode = direct[selected].mode
	_, err := c.add(s.outputPass("Subsample_"+direct[selected].name, input))
	return err
}

// outputPass returns a pass that writes the output and changes the format.
//
// Parameters:
//   - operation: the first part of the names of the programs.
//   - from: the source.
func (s *scale) outputPass(operation string, from slot) pass {
	p := pass{from: from, to: output, src: s.src, dst: s.dst}
	p.names[primary] = operation + "_" + s.names[0] + "_" + s.names[1]
	if s.dst.Planes() > 1 {
		p.names[chroma] = p.names[primary] + "_uv"
	}
	return p
}

// direction is the direction of a filter.
type direction int

const (
	horizontal direction = iota
	vertical
)

// filterNames gives the names of the programs that write integers, for each direction.
var filterNames = [2]string{horizontal: "Subsample_Generic_h", vertical: "Subsample_Generic_v"}

// resizing describes the change of the size for a group of planes.
//
// Parameters:
//   - d: the direction.
//   - g: the group.
//   - from, to: the size of the visible picture in this direction.
func (s *scale) resizing(d direction, g group, from, to int) scaling.Resizing {
	r := scaling.Resizing{From: from, To: to}
	fromUnit, toUnit := 1, 1 // The number of pixels for each sample.
	if g == chroma {
		fromShift, toShift := s.src.ChromaShiftX, s.dst.ChromaShiftX
		if d == vertical {
			fromShift, toShift = s.src.ChromaShiftY, s.dst.ChromaShiftY
		}
		fromUnit, toUnit = 1<<fromShift, 1<<toShift
		r.From, r.To = shiftUp(from, fromShift), shiftUp(to, toShift)
		r.Virtual = float64(r.From) * (float64(to) / float64(from)) * float64(fromUnit) / float64(toUnit)
	}
	// The number of samples can be the same although their distance changes: 3 pixels with 4:4:4 and 5 pixels with 4:2:0 have 3
	// chroma samples in a row.
	if to*fromUnit == from*toUnit {
		r.Virtual = 0
		return r // The filter copies the samples.
	}
	switch s.algorithm {
	case bilinear:
		r.Kernel = scaling.Bilinear
	case lanczos:
		r.Kernel, r.Parameters[0] = scaling.Lanczos, 3
		if s.parameter != usualParameter {
			r.Parameters[0] = s.parameter
		}
	case usual, bicubic:
		r.Kernel = scaling.Bicubic
		if s.parameter != usualParameter {
			r.Parameters[1] = s.parameter
		}
	}
	return r
}

// change describes the change of the size for all planes. The first index is the direction.
type change [2][groups]scaling.Resizing

// changeOf returns the change of the size for an input.
//
// Parameters:
//   - c: the chain with the size of the input.
func (s *scale) changeOf(c *chain) (all change) {
	out := s.context.Outputs[0]
	for g := range s.commonGroups() {
		all[horizontal][g] = s.resizing(horizontal, g, c.width, out.Width)
		all[vertical][g] = s.resizing(vertical, g, c.height, out.Height)
	}
	return all
}

// commonGroups returns the number of groups that the input and the output have.
func (s *scale) commonGroups() group {
	if s.src.Planes() > 1 && s.dst.Planes() > 1 {
		return groups
	}
	return chroma
}

// scales tells if a filter changes the distance between the samples.
//
// Parameters:
//   - r: the change of the size.
func scales(r scaling.Resizing) bool {
	return r.Kernel != scaling.Point || r.Virtual != 0 || r.From != r.To
}

// usesFilters selects between the programs with one filter for each direction and the direct programs. The first ones are
// necessary if a dimension becomes smaller, because the direct programs then ignore some samples. They also have a better Lanczos
// filter.
//
// Parameters:
//   - c: the chain with the size of the input.
func (s *scale) usesFilters(c *chain) bool {
	out := s.context.Outputs[0]
	if s.algorithm == nearest || s.algorithm == usual && s.separate != 1 && s.src == s.dst && c.width == out.Width && c.height == out.Height {
		return false
	}
	if s.separate >= 0 {
		return s.separate == 1
	}
	smaller := s.algorithm == lanczos
	for g := range s.commonGroups() {
		x, y := 0, 0
		if g == chroma {
			x, y = s.dst.ChromaShiftX-s.src.ChromaShiftX, s.dst.ChromaShiftY-s.src.ChromaShiftY
		}
		smaller = smaller || float64(out.Width) < math.Ldexp(float64(c.width), x) || float64(out.Height) < math.Ldexp(float64(c.height), y)
	}
	return smaller
}

// planFilters adds the passes with one filter for each direction.
//
// Parameters:
//   - c: the chain.
func (s *scale) planFilters(c *chain) error {
	out, all := s.context.Outputs[0], s.changeOf(c)
	var changed [2][groups]bool
	for d := range all {
		for g := range s.commonGroups() {
			changed[d][g] = scales(all[d][g])
		}
	}
	last, from := horizontal, input
	if changed[vertical] != [groups]bool{} {
		last = vertical
	}
	if last == vertical && changed[horizontal] != [groups]bool{} {
		// This picture has the format of the input, but the horizontal subsampling of the output.
		from = temporary
		p := pass{from: input, to: temporary, src: s.src, dst: s.src}
		operation, precise := filterNames[horizontal], s.algorithm == lanczos
		if precise {
			operation = "Subsample_Generic_float_h"
		}
		planes := layoutsOf(s.src)
		for g := range groups {
			if g < s.commonGroups() && (c.cropped || changed[horizontal][g]) {
				p.names[g] = operation + "_" + s.names[0] + "_" + s.names[0]
				if g == chroma {
					p.names[g] += "_uv"
				}
				continue
			}
			for plane := range planes {
				if groupOf(plane) == g {
					planes[plane].depth = 0
				}
			}
		}
		size := image{width: out.Width, height: c.height, shiftX: s.dst.ChromaShiftX, shiftY: s.src.ChromaShiftY}
		if err := c.newTemporary(temporary, size, planes, precise); err != nil {
			return err
		}
		if err := s.addFiltered(c, p, all[horizontal]); err != nil {
			return err
		}
	}
	return s.addFiltered(c, s.outputPass(filterNames[last], from), all[last])
}

// addFiltered adds a pass and its filters.
//
// Parameters:
//   - c: the chain.
//   - p: the pass.
//   - filters: the change of the size for each group.
func (s *scale) addFiltered(c *chain, p pass, filters [groups]scaling.Resizing) error {
	added, err := c.add(p)
	if err != nil {
		return err
	}
	for g := range s.commonGroups() {
		if added.names[g] != "" {
			if added.filters[g], err = c.newWeights(filters[g]); err != nil {
				return err
			}
		}
	}
	return nil
}

// planConversion adds the passes for a change of the size and between YUV and RGB. The filters operate on RGB with floating-point
// numbers, thus the filter rounds the samples only one time.
//
// Parameters:
//   - c: the chain.
func (s *scale) planConversion(c *chain) error {
	out, all := s.context.Outputs[0], s.changeOf(c)
	rgb, name, from, to := s.src, s.names[0], input, temporary
	convert := s.outputPass("Conv_float", input)
	// store makes the picture for the result of the next pass.
	store := func(width, height int) error {
		return c.newTemporary(to, image{width: width, height: height}, [4]layout{{8, 4}}, true)
	}
	if s.conversion == toRGB {
		rgb, name = s.dst, s.names[1]
		c.mode = driver.TextureMode{Integer: 1}
		if err := store(c.width, c.height); err != nil {
			return err
		}
		convert.to = to
		if _, err := c.add(convert); err != nil {
			return err
		}
		from, to = to, to+1
	}
	resized := [2]bool{c.width != out.Width, c.height != out.Height}
	height := c.height
	for d := horizontal; d <= vertical; d++ {
		if !resized[d] {
			continue
		}
		if d == vertical {
			height = out.Height
		}
		p := pass{from: from, to: to, src: rgb, dst: rgb}
		p.names[primary] = [2]string{"Subsample_Generic_float_h", "Subsample_Generic_float_v"}[d] + "_" + name + "_" + name
		if s.conversion == toRGB && (d == vertical || !resized[vertical]) {
			p.names[primary], p.to = filterNames[d]+"_"+name+"_"+name, output
		} else if err := store(out.Width, height); err != nil {
			return err
		}
		if err := s.addFiltered(c, p, all[d]); err != nil {
			return err
		}
		from, to = to, to+1
	}
	if s.conversion == toYUV {
		convert.from = from
		_, err := c.add(convert)
		return err
	}
	return nil
}
