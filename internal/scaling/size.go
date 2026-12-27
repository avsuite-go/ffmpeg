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

// Package scaling has the options for the size and the colors that the filters for scaling have in common.
package scaling

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/eval"
)

// aspectMode selects how the filter keeps the shape of the picture.
type aspectMode int

const (
	aspectFree     aspectMode = iota // Use the size from the user.
	aspectDecrease                   // Make one side smaller.
	aspectIncrease                   // Make one side larger.
)

// These are the names of the constants in the expressions for the size.
var (
	scaleNames = strings.Fields(`in_w iw in_h ih out_w ow out_h oh a sar dar hsub vsub ohsub ovsub n t
		ref_w rw ref_h rh ref_a ref_sar ref_dar rdar ref_hsub ref_vsub ref_n ref_t ref_pos
		main_w main_h main_a main_sar main_dar mdar main_hsub main_vsub main_n main_t main_pos`)
	referenceNames = scaleNames[17:31]
	mainNames      = scaleNames[31:]
	frameNames     = []string{"n", "t", "main_n", "main_t", "main_pos"} // These change with each frame.
)

// Sizer calculates the size of the output for the filters that change the size of a picture. The user gives expressions for
// the width and the height.
type Sizer struct {
	ResetAspect   bool // The output has square pixels.
	EachFrame     bool // Calculate the expressions for each frame.
	UsesReference bool // The size comes from the second input.

	context       *avfilter.Context
	aspect        aspectMode
	divisor       int
	width, height *eval.Expression
	constants     map[string]float64
	size          [2]int // The results of the expressions, before the changes for the shape of the picture.
	shape         int    // The index of the input that has the shape of the output.
}

// NewSizer reads the options for the size.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
//   - shape: the index of the input that has the shape of the output.
func NewSizer(c *avfilter.Context, o *avutil.Options, shape int) (*Sizer, error) {
	s := &Sizer{
		context: c, shape: shape, constants: map[string]float64{},
		aspect: avutil.Choice(o, "force_original_aspect_ratio", aspectFree, map[string]aspectMode{
			"disable": aspectFree, "decrease": aspectDecrease, "increase": aspectIncrease,
		}),
		divisor: o.Int("force_divisible_by", 1, 1, 256), ResetAspect: o.Bool("reset_sar", false),
		EachFrame: avutil.Choice(o, "eval", 0, map[string]int{"init": 0, "frame": 1}) == 1,
	}
	width, height, err := scaleSize(o)
	if err != nil {
		return nil, err
	}
	return s, s.parse(width, height)
}

// scaleSize returns the expressions for the width and the height.
//
// Parameters:
//   - o: the options.
func scaleSize(o *avutil.Options) (width, height string, err error) {
	width, height, size := o.String("w", ""), o.String("h", ""), o.String("size", "")
	if size != "" && width+height != "" {
		return "", "", errors.New("use the option size, or the options w and h, but not all of them")
	}
	if width != "" && height == "" {
		width, size = "", width // One value without a name is a size, such as 640x480 or vga.
	}
	if size != "" {
		w, h, err := avutil.ParseImageSize(size)
		if err != nil {
			return "", "", err
		}
		width, height = strconv.Itoa(w), strconv.Itoa(h)
	}
	if width == "" {
		width = "iw"
	}
	if height == "" {
		height = "ih"
	}
	return width, height, nil
}

// parse reads the expressions and finds incorrect constants.
//
// Parameters:
//   - width, height: the expressions.
func (s *Sizer) parse(width, height string) (err error) {
	if s.width, err = eval.Parse(width, scaleNames); err != nil {
		return err
	}
	if s.height, err = eval.Parse(height, scaleNames); err != nil {
		return err
	}
	switch {
	case s.width.Uses("out_w", "ow"):
		return fmt.Errorf("the expression %q for the width uses the width of the output", width)
	case s.height.Uses("out_h", "oh"):
		return fmt.Errorf("the expression %q for the height uses the height of the output", height)
	case s.shape == 0 && s.uses(mainNames):
		return errors.New("only the filter scale2ref has the constants for the main input")
	case !s.EachFrame && s.uses(frameNames):
		return errors.New("constants that change with each frame need the option eval=frame")
	}
	s.UsesReference = s.UsesReference || s.uses(referenceNames)
	return nil
}

// uses tells if one of the expressions uses a constant.
//
// Parameters:
//   - names: the constants.
func (s *Sizer) uses(names []string) bool { return s.width.Uses(names...) || s.height.Uses(names...) }

// setConstants sets the constants for the properties of a link.
//
// Parameters:
//   - link: the link.
//   - prefix: the text before the name of each constant.
func (s *Sizer) setConstants(link *avfilter.Link, prefix string) {
	aspect := 1.0
	if link.SampleAspect.Num != 0 {
		aspect = link.SampleAspect.Float()
	}
	d, shape := link.PixelFormat.Descriptor(), float64(link.Width)/float64(link.Height)
	for name, value := range map[string]float64{
		"a": shape, "sar": aspect, "dar": shape * aspect,
		"hsub": float64(int(1) << d.ChromaShiftX), "vsub": float64(int(1) << d.ChromaShiftY),
	} {
		s.constants[prefix+name] = value
	}
}

// setBoth sets a constant that has two names.
//
// Parameters:
//   - first, second: the names.
//   - value: the value.
func (s *Sizer) setBoth(first, second string, value float64) {
	s.constants[first], s.constants[second] = value, value
}

// evaluate calculates an expression. A result of zero selects the size of the input.
//
// Parameters:
//   - e: the expression.
//   - zero: the size of the input.
func (s *Sizer) evaluate(e *eval.Expression, zero int) (int, error) {
	values := make([]float64, len(scaleNames))
	for i, name := range scaleNames {
		values[i] = s.constants[name]
	}
	v := e.Eval(values)
	switch {
	case math.IsNaN(v):
		return zero, errors.New("an expression for the size has no value")
	case v > math.MaxInt32 || v < math.MinInt32:
		return zero, fmt.Errorf("the size %g is too large", v)
	case int(v) == 0:
		return zero, nil
	}
	return int(v), nil
}

// ConfigureOutput implements [avfilter.OutputConfigurer].
func (s *Sizer) ConfigureOutput(out *avfilter.Link) error {
	input, first := s.context.Inputs[s.shape], s.context.Inputs[0]
	s.setBoth("in_w", "iw", float64(input.Width))
	s.setBoth("in_h", "ih", float64(input.Height))
	s.setBoth("out_w", "ow", math.NaN())
	s.setBoth("out_h", "oh", math.NaN())
	s.setConstants(input, "")
	d := out.PixelFormat.Descriptor()
	s.constants["ohsub"], s.constants["ovsub"] = float64(int(1)<<d.ChromaShiftX), float64(int(1)<<d.ChromaShiftY)
	if s.shape != 0 {
		s.constants["main_w"], s.constants["main_h"] = float64(first.Width), float64(first.Height)
		s.setConstants(first, "main_")
		s.constants["mdar"] = s.constants["main_dar"]
	}
	if s.UsesReference {
		reference := s.context.Inputs[1]
		s.setBoth("ref_w", "rw", float64(reference.Width))
		s.setBoth("ref_h", "rh", float64(reference.Height))
		s.setConstants(reference, "ref_")
		s.constants["rdar"] = s.constants["ref_dar"]
	}
	// Each expression can use the result of the other one. Thus the first result for the width can be incorrect.
	width, _ := s.evaluate(s.width, input.Width)
	s.setBoth("out_w", "ow", float64(width))
	height, err := s.evaluate(s.height, input.Height)
	if err != nil {
		return err
	}
	s.setBoth("out_h", "oh", float64(height))
	if width, err = s.evaluate(s.width, input.Width); err != nil {
		return err
	}
	s.setBoth("out_w", "ow", float64(width))
	s.size = [2]int{width, height}

	pixel := 1.0
	if s.ResetAspect {
		if pixel = s.constants["sar"]; s.shape != 0 {
			pixel = s.constants["main_sar"]
		}
	}
	if out.Width, out.Height, err = s.adjust(input, pixel); err != nil {
		return err
	}
	out.SampleAspect = first.SampleAspect
	if s.ResetAspect {
		out.SampleAspect = avutil.Rational{Num: 1, Den: 1}
	} else if first.SampleAspect.Num != 0 {
		out.SampleAspect = s.OutputAspect(first, out, first.SampleAspect)
	}
	return nil
}

// OutputAspect returns the shape of a pixel of the output. The picture keeps its shape.
//
// Parameters:
//   - in, out: the links with the sizes.
//   - aspect: the shape of a pixel of the input.
func (s *Sizer) OutputAspect(in, out *avfilter.Link, aspect avutil.Rational) avutil.Rational {
	r, _ := avutil.Reduce(int64(aspect.Num)*int64(out.Height)*int64(in.Width),
		int64(aspect.Den)*int64(out.Width)*int64(in.Height), math.MaxInt32)
	return r
}

// adjust changes the size to keep the shape of the picture. A side of -1 comes from the other side. A side of -n also
// becomes a multiple of n.
//
// Parameters:
//   - in: the input that has the shape.
//   - pixel: the width of an input pixel divided by its height.
func (s *Sizer) adjust(in *avfilter.Link, pixel float64) (width, height int, err error) {
	w, h := int64(s.size[0]), int64(s.size[1])
	inWidth, inHeight := float64(in.Width)*pixel, int64(in.Height)
	multiple := func(v int64) int64 { return max(-v, 1) }
	factorW, factorH := multiple(w), multiple(h)
	if w < 0 && h < 0 {
		w, h = int64(inWidth), inHeight
	}
	if w < 0 {
		w = avutil.Rescale(h, int64(inWidth), inHeight*factorW, avutil.RoundNearest) * factorW
	}
	if h < 0 {
		h = avutil.Rescale(w, inHeight, int64(inWidth*float64(factorH)), avutil.RoundNearest) * factorH
	}
	if n := int64(s.divisor); s.aspect != aspectFree {
		otherW := avutil.Rescale(h, int64(inWidth), inHeight*n, avutil.RoundNearest) * n
		otherH := avutil.Rescale(w, inHeight, int64(inWidth*float64(n)), avutil.RoundNearest) * n
		if s.aspect == aspectDecrease {
			w, h = min(w, otherW)/n*n, min(h, otherH)/n*n
		} else {
			w, h = (max(w, otherW)+n-1)/n*n, (max(h, otherH)+n-1)/n*n
		}
	}
	if w <= 0 || h <= 0 || w > math.MaxInt32 || h > math.MaxInt32 {
		return 0, 0, fmt.Errorf("the size %dx%d of the output is not possible", w, h)
	}
	return int(w), int(h), nil
}

// Changed tells if a frame does not have the properties of its link.
//
// Parameters:
//   - link: the link.
//   - frame: the frame.
func Changed(link *avfilter.Link, frame *avutil.Frame) bool {
	return frame.Width != link.Width || frame.Height != link.Height || frame.PixelFormat != link.PixelFormat ||
		frame.SampleAspect != link.SampleAspect || frame.Color.Space != link.Color.Space || frame.Color.Range != link.Color.Range
}

// Update gives a link the properties of a frame.
//
// Parameters: refer to [Changed].
func Update(link *avfilter.Link, frame *avutil.Frame) {
	link.Width, link.Height, link.PixelFormat = frame.Width, frame.Height, frame.PixelFormat
	link.SampleAspect, link.Color.Space, link.Color.Range = frame.SampleAspect, frame.Color.Space, frame.Color.Range
}

// SetFrame sets the constants for the number and the time of a frame.
//
// Parameters:
//   - link: the link that the frame came from.
//   - frame: the frame.
//   - prefix: the text before the name of each constant.
func (s *Sizer) SetFrame(link *avfilter.Link, frame *avutil.Frame, prefix string) {
	s.constants[prefix+"n"], s.constants[prefix+"t"] = float64(link.FramesOut), link.PTSSeconds(frame.PTS)
}

// Reconfigure calculates the size again if this is necessary.
//
// Parameters:
//   - frame: the next frame of the first input.
func (s *Sizer) Reconfigure(frame *avutil.Frame) error {
	in, out := s.context.Inputs[0], s.context.Outputs[0]
	different := Changed(in, frame)
	if !different && (!s.EachFrame || s.shape == 0 && !s.uses(frameNames)) {
		return nil
	}
	if !s.EachFrame { // The expressions keep their first results.
		if err := s.parse(strconv.Itoa(s.size[0]), strconv.Itoa(s.size[1])); err != nil {
			return err
		}
	}
	prefix := ""
	if s.shape != 0 {
		prefix = "main_"
	}
	s.SetFrame(in, frame, prefix)
	Update(in, frame)
	return s.ConfigureOutput(out)
}
