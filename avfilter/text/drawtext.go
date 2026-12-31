// drawtext filter
// Copyright (c) 2023 Francesco Carusi
// Copyright (c) 2011 Stefano Sabatini
// Copyright (c) 2010 S.N. Hemanth Meenakshisundaram
// Copyright (c) 2003 Gustavo Sverzut Barbieri <gsbarbieri@yahoo.com.br>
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

// Ported to Go from libavfilter/vf_drawtext.c in FFmpeg 9.1.

// Package text has the filters that draw text on a picture.
package text

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avfilter/draw"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/avutil/eval"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
	"github.com/avsuite-go/ffmpeg/internal/pixels"
	"github.com/avsuite-go/ffmpeg/internal/strftime"
	"github.com/avsuite-go/ffmpeg/internal/systemfont"
	"github.com/avsuite-go/ffmpeg/internal/typeface"
)

// These are the values of the option expansion.
const (
	expandNothing = iota
	expandFunctions
	expandDate
)

// These are the values of the option y_align. They tell what the option y is the position of.
const (
	alignText = iota
	alignBaseline
	alignFont
)

// These are the bits of the option text_align.
const (
	alignLeft = 1 << iota
	alignRight
	alignTop
	alignBottom
	alignCenter = alignLeft | alignRight
	alignMiddle = alignTop | alignBottom
)

func init() {
	avfilter.Register(&avfilter.Descriptor{
		Name: "drawtext", Description: "Draw text on top of video frames using libfreetype library.",
		Options: []string{
			"fontfile", "text", "textfile", "fontcolor", "fontcolor_expr", "boxcolor", "bordercolor", "shadowcolor", "box", "boxborderw",
			"line_spacing", "fontsize", "text_align", "x", "y", "boxw", "boxh", "shadowx", "shadowy", "borderw", "tabsize", "basetime",
			"font", "expansion", "y_align", "timecode", "tc24hmax", "timecode_rate", "reload", "alpha", "fix_bounds", "start_number",
			"text_source", "text_shaping", "ft_load_flags",
		},
		Aliases: map[string]string{"r": "timecode_rate", "rate": "timecode_rate"},
		Commands: avfilter.Only("text", "fontcolor", "boxcolor", "bordercolor", "shadowcolor", "box", "boxborderw", "line_spacing",
			"fontsize", "text_align", "x", "y", "boxw", "boxh", "shadowx", "shadowy", "borderw", "tabsize", "y_align", "alpha"),
		Reinit: true,
		Inputs: avfilter.VideoPads, Outputs: avfilter.VideoPads, Timeline: avfilter.GenericTimeline,
		New: newDrawtext,
	})
}

// edges has a distance for each edge of a rectangle.
type edges struct{ top, right, bottom, left int }

// drawtext draws a text on each frame.
type drawtext struct {
	context *avfilter.Context
	drawer  *draw.Drawer
	glyphs  *glyphCache
	variables
	functions map[string]function
	metadata  *avutil.Dict

	text, textFile  string
	expansion       int
	shaping         bool
	reload          int // The number of frames after which the filter reads the file with the text again, or zero.
	baseTime        int64
	timecode        *avutil.Timecode
	startNumber     int
	detectionLabels bool // Draw the labels of detected objects. The frames of this library do not have them.

	fontColor, boxColor, borderColor, shadowColor [4]uint8
	fontColorTemplate                             string
	fontSize, x, y, alpha                         *eval.Expression
	fontSizeText                                  string

	box                  bool
	boxBorderText        string
	boxBorder            edges
	boxWidth, boxHeight  int // Zero means the size of the text.
	shadowX, shadowY     int
	border               int
	lineSpacing, tabSize int
	textAlign, yAlign    int
	fixBounds            bool
	opacity              int // The last result of the option alpha, from 0 to 255.
	tabWarning           bool
	measured             *layout // The layout of the previous frame.
	measuredText         string
	measuredSize         uint32
}

// optionalText reads an option that is a text. The second result is false if the user does not give the option.
//
// Parameters:
//   - o: the set of options.
//   - name: the name of the option.
func optionalText(o *avutil.Options, name string) (text string, ok bool) {
	return avutil.Option(o, name, "", func(s string) (string, error) {
		ok = true
		return s, nil
	}), ok
}

// newDrawtext makes the filter drawtext.
func newDrawtext(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	color := func(name string, value uint8) [4]uint8 {
		return avutil.Option(o, name, [4]uint8{value, value, value, 255}, avutil.ParseColor)
	}
	number := func(name string) int { return o.Int(name, 0, math.MinInt32, math.MaxInt32) }
	positive := func(name string, value int) int { return o.Int(name, value, 0, math.MaxInt32) }
	d := &drawtext{
		context: c, variables: newVariables(),
		fontColor: color("fontcolor", 0), boxColor: color("boxcolor", 255), borderColor: color("bordercolor", 0),
		shadowColor: color("shadowcolor", 0), fontColorTemplate: o.String("fontcolor_expr", ""),
		box: o.Bool("box", false), boxBorderText: o.String("boxborderw", "0"),
		boxWidth: positive("boxw", 0), boxHeight: positive("boxh", 0),
		shadowX: number("shadowx"), shadowY: number("shadowy"), border: number("borderw"), lineSpacing: number("line_spacing"),
		tabSize: positive("tabsize", 4), fixBounds: o.Bool("fix_bounds", false),
		textAlign: avutil.Flags(o, "text_align", 0, map[string]int{
			"left": alignLeft, "L": alignLeft, "right": alignRight, "R": alignRight, "center": alignCenter, "C": alignCenter,
			"top": alignTop, "T": alignTop, "bottom": alignBottom, "B": alignBottom, "middle": alignMiddle, "M": alignMiddle,
		}),
		yAlign: o.NamedInt("y_align", alignText, 0, 2, map[string]int{"text": alignText, "baseline": alignBaseline, "font": alignFont}),
		expansion: o.NamedInt("expansion", expandFunctions, 0, 2,
			map[string]int{"none": expandNothing, "normal": expandFunctions, "strftime": expandDate}),
		reload: positive("reload", 0), startNumber: positive("start_number", 0), shaping: o.Bool("text_shaping", true),
		baseTime: int64(o.Int("basetime", avutil.NoTimestamp, math.MinInt64, math.MaxInt64)),
	}
	d.functions = d.templateFunctions()
	if err := d.readText(o); err != nil {
		return nil, err
	}
	size, hasSize := optionalText(o, "fontsize")
	d.fontSizeText = size
	for _, v := range []struct {
		expression **eval.Expression
		text       string
	}{
		{&d.fontSize, size}, {&d.x, o.String("x", "0")}, {&d.y, o.String("y", "0")}, {&d.alpha, o.String("alpha", "1")},
	} {
		if v.expression == &d.fontSize && !hasSize {
			continue
		}
		var err error
		if *v.expression, err = eval.Parse(v.text, d.names, d.program...); err != nil {
			return nil, err
		}
	}
	return d, d.openFont(o)
}

// readText reads the options that give the text.
//
// Parameters:
//   - o: the options.
func (d *drawtext) readText(o *avutil.Options) (err error) {
	text, hasText := optionalText(o, "text")
	file, hasFile := optionalText(o, "textfile")
	code, hasCode := optionalText(o, "timecode")
	source, hasSource := optionalText(o, "text_source")
	rate, wrap := avutil.Option(o, "timecode_rate", avutil.Rational{}, avutil.ParseRational), o.Bool("tc24hmax", false)
	switch {
	case hasFile && hasText:
		return errors.New("both text and text file provided. Please provide only one")
	case hasSource && source != "side_data_detection_bboxes":
		return fmt.Errorf("error text source: %s", source)
	case !hasFile && !hasText && !hasCode && !hasSource:
		return errors.New("either text, a valid file, a timecode or text source must be provided")
	}
	d.detectionLabels = hasSource
	if d.reload > 0 && !hasFile {
		d.context.Log("No file to reload")
		d.reload = 0
	}
	if hasCode {
		if d.timecode, err = avutil.ParseTimecode(rate, code); err != nil {
			return err
		}
		d.timecode.Wrap = wrap
	}
	if d.expansion == expandDate && strings.ContainsAny(text, `%\`) {
		d.context.Log("expansion=strftime is deprecated.")
	}
	if d.textFile = file; hasFile {
		return d.loadText()
	}
	d.setText(text)
	return nil
}

// loadText reads the text from the file.
func (d *drawtext) loadText() error {
	data, err := os.ReadFile(d.textFile)
	if err != nil {
		return fmt.Errorf("the text file cannot be read: %w", err)
	}
	if n := len(data); n > 0 && isNewline(rune(data[n-1])) {
		data = data[:n-1]
	}
	d.setText(string(data))
	return nil
}

// setText changes the text before the expansion.
//
// Parameters:
//   - text: the text. As in C, the character 0 ends it.
func (d *drawtext) setText(text string) {
	text, _, _ = strings.Cut(text, "\x00")
	if d.shaping {
		text, _, _ = strings.Cut(visualOrder(text), "\x00")
	}
	d.text = text
}

// openFont opens the font and selects the first size.
//
// Parameters:
//   - o: the options.
func (d *drawtext) openFont(o *avutil.Options) error {
	name, hasFile := optionalText(o, "fontfile")
	family := o.String("font", "Sans")
	flags := avutil.Flags(o, "ft_load_flags", 0, loadFlagNames)
	index := 0
	if !hasFile {
		font, err := systemfont.Find(family)
		if err != nil {
			return err
		}
		name, index = font.File, font.Index
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return fmt.Errorf("could not load font: %w", err)
	}
	face, err := typeface.Open(data, index)
	if err != nil {
		return fmt.Errorf("could not load font %q: %w", name, err)
	}
	d.glyphs = &glyphCache{face: face, flags: flags, border: d.border, glyphs: map[glyphKey]*glyph{}}
	return d.updateFontSize()
}

// updateFontSize calculates the size of the font.
func (d *drawtext) updateFontSize() error {
	size := 16.0
	if d.fontSize != nil {
		if v := d.calculate(d.fontSize); !math.IsNaN(v) {
			size = math.Round(v)
		}
	}
	if !(size > math.MinInt32 && size < math.MaxInt32) {
		return errors.New("fontsize overflow")
	}
	if err := d.glyphs.setSize(max(uint32(int32(size)), 1)); err != nil {
		return fmt.Errorf("could not set font size: %w", err)
	}
	return nil
}

// Negotiate implements [avfilter.Negotiator].
func (d *drawtext) Negotiate() error {
	d.context.SetCommon(avfilter.Formats{PixelFormats: avfilter.AnyPixelFormat(draw.Supported)})
	return nil
}

// ConfigureInput implements [avfilter.InputConfigurer].
func (d *drawtext) ConfigureInput(in *avfilter.Link) (err error) {
	if d.drawer, err = draw.New(in.PixelFormat, in.Color); err != nil {
		return err
	}
	d.drawer.BlendsAlpha = true
	sample := 1.0
	if in.SampleAspect.Num != 0 {
		sample = in.SampleAspect.Float()
	}
	format := in.PixelFormat.Descriptor()
	width, height := float64(in.Width), float64(in.Height)
	d.set(width, varMainW, varMainW+1, varMainW+2)
	d.set(height, varMainH, varMainH+1, varMainH+2)
	d.set(sample, varSampleAspect)
	d.set(float64(width/height*sample), varDisplayAspect)
	d.set(float64(int(1)<<format.ChromaShiftX), varChromaX)
	d.set(float64(int(1)<<format.ChromaShiftY), varChromaY)
	d.set(math.NaN(), varX, varY, varTime)
	return nil
}

// Succeed implements [avfilter.Successor].
func (d *drawtext) Succeed(previous avfilter.Filter) {
	p := previous.(*drawtext)
	kept := d.values
	d.variables = p.variables
	for _, i := range []int{varX, varY, varTime} {
		d.values[i] = kept[i]
	}
	d.functions = d.templateFunctions()
	d.boxBorder, d.opacity, d.tabWarning = p.boxBorder, p.opacity, p.tabWarning
	if d.fontSizeText == p.fontSizeText {
		d.fontSize = p.fontSize // The expression can have a state.
	}
}

// FilterFrame implements [avfilter.FrameFilter].
func (d *drawtext) FilterFrame(in *avfilter.Link, frame *avutil.Frame) error {
	if d.detectionLabels {
		d.context.Log("No detection bboxes.")
		return d.context.Outputs[0].Push(frame)
	}
	if d.reload > 0 && in.FramesOut%int64(d.reload) == 0 {
		if err := d.loadText(); err != nil {
			return err
		}
	}
	d.set(float64(in.FramesOut+int64(d.startNumber)), varNumber)
	d.set(in.PTSSeconds(frame.PTS), varTime)
	d.set(float64(frame.Picture.Number()), varPictureType)
	d.set(in.PTSSeconds(frame.Duration), varDuration)
	d.metadata = &frame.Metadata

	text, err := d.expandText(in, frame)
	if err != nil {
		return err
	}
	if d.fontColorTemplate != "" {
		name, err := expand(d.fontColorTemplate, d.functions)
		if err != nil {
			return err
		}
		if d.fontColor, err = avutil.ParseColor(name); err != nil {
			return err
		}
	}
	p, err := d.arrange(text, frame.Width, frame.Height)
	if err != nil {
		return err
	}
	return pixels.Edit(d.context, frame, func(frame *avutil.Frame) { d.draw(frame, p) })
}

// expandText makes the text for a frame.
//
// Parameters:
//   - in: the input.
//   - frame: the frame.
func (d *drawtext) expandText(in *avfilter.Link, frame *avutil.Frame) (text string, err error) {
	switch {
	case d.timecode != nil:
		text = d.text + d.timecode.Text(int(in.FramesOut))
	case d.expansion == expandFunctions:
		text, err = expand(d.text, d.functions)
	case d.expansion == expandDate:
		now := time.Now()
		if d.baseTime != avutil.NoTimestamp {
			now = time.Unix(int64(in.PTSSeconds(frame.PTS)+float64(d.baseTime/1e6)), 0)
		}
		text = strftime.Format(d.text, now)
	default:
		text = d.text
	}
	text, _, _ = strings.Cut(text, "\x00")
	return text, err
}

// plan tells where the parts of the text are in the picture.
type plan struct {
	x, y, width, height int   // The rectangle for the text, without its borders.
	margin              edges // The filter draws nothing at a larger distance from the rectangle.
	marks               []mark
	down                int // The distance from the top of the rectangle to the text.
}

// arrange finds the glyphs of a text and their positions.
//
// Parameters:
//   - text: the text.
//   - width, height: the size of the frame.
func (d *drawtext) arrange(text string, width, height int) (*plan, error) {
	if err := d.updateFontSize(); err != nil {
		return nil, err
	}
	if d.measured == nil || d.measuredText != text || d.measuredSize != d.glyphs.size {
		var err error
		if d.measured, err = newLayout(text, d.glyphs, d.tabSize); err != nil {
			d.measured = nil
			return nil, err
		}
		d.measuredText, d.measuredSize = text, d.glyphs.size
	}
	l, font := d.measured, &d.glyphs.face.Metrics
	textWidth, textHeight := ceilPixels(l.width), 0
	if d.yAlign == alignFont {
		textHeight = ceilPixels(l.height * len(l.lines))
	} else {
		textHeight = ceilPixels((l.height+d.lineSpacing*64)*(len(l.lines)-1) + l.top - l.bottom)
	}
	for _, v := range []struct{ value, index, names int }{
		{textWidth, varTextW, 2}, {textHeight, varTextH, 2},
		{ceilPixels(l.xHigh - l.xLow), varGlyphW, 1}, {ceilPixels(l.yHigh - l.yLow), varGlyphH, 1},
		{ceilPixels(l.yHigh), varGlyphAscent, 2}, {ceilPixels(l.yLow), varGlyphDescent, 2},
		{int(font.Ascender / 64), varFontAscent, 1}, {int(-font.Descender / 64), varFontDescent, 1},
		{ceilPixels(l.top), varTopAscent, 1}, {-ceilPixels(l.bottom), varBottomDescent, 1},
	} {
		for i := range v.names {
			d.set(float64(v.value), v.index+i)
		}
	}
	d.set(float64(l.height)/64, varLineHeight, varLineHeight+1)

	d.set(d.calculate(d.x), varX)
	d.set(d.calculate(d.y), varY)
	d.set(d.calculate(d.x), varX) // The position x can depend on y.
	d.updateOpacity()
	x, y := d.values[varX], d.values[varY]

	d.readBoxBorder()
	if d.fixBounds {
		b := d.boxBorder
		x = keepInside(x, textWidth, width, max(b.left, d.border, -d.shadowX), max(b.right, d.border, d.shadowX))
		y = keepInside(y, textHeight, height, max(b.top, d.border, -d.shadowY), max(b.bottom, d.border, d.shadowY))
	}
	p := &plan{x: toInt(x), y: toInt(y), width: d.boxWidth, height: d.boxHeight, margin: d.boxBorder}
	base := float64(y * 64)
	switch d.yAlign {
	case alignFont:
		base += float64(font.Ascender)
	case alignBaseline:
		p.y = toInt(y - float64(l.top/64))
	default:
		base += float64(l.top)
	}
	if p.width == 0 {
		p.width = textWidth
	}
	if p.height == 0 {
		p.height = textHeight
	}
	if !d.box {
		// The additional pixel is for the errors of the measurement, because the text can have a position between two pixels.
		e := d.effects()
		p.margin = edges{e.top + 1, e.right + 1, e.bottom + 1, e.left + 1}
		d.boxBorder = p.margin
	}
	switch d.textAlign & alignMiddle {
	case alignMiddle:
		p.down = (p.height - textHeight) / 2
	case alignBottom:
		p.down = p.height - textHeight
	}
	if d.textAlign&alignCenter != alignLeft && len(l.tabs) > 0 && !d.tabWarning {
		d.tabWarning = true
		d.context.Log("Tab characters are only supported with left horizontal alignment")
	}
	p.marks = l.place(toInt(x*64), toInt(base), d.lineSpacing*64, func(lineWidth int) int {
		switch d.textAlign & alignCenter {
		case alignCenter:
			return (p.width - lineWidth) / 2
		case alignRight:
			return p.width - lineWidth
		}
		return 0
	})
	return p, d.renderGlyphs(p.marks)
}

// renderGlyphs draws the pictures of the glyphs that are not ready.
//
// Parameters:
//   - marks: the glyphs and their positions.
func (d *drawtext) renderGlyphs(marks []mark) error {
	for _, m := range marks {
		for shape := range shapes {
			if m.shapes[shape] == nil {
				continue
			}
			if err := m.render(shape, m.picture); err != nil {
				return err
			}
		}
	}
	return nil
}

// toInt converts a number as C does on x86.
func toInt(v float64) int { return int(pixels.ToInt32(v)) }

// keepInside moves a text along one axis such that it is in the frame.
//
// Parameters:
//   - position, size: the position and the size of the text.
//   - limit: the size of the frame.
//   - before, after: the sizes of the parts around the text.
func keepInside(position float64, size, limit, before, after int) float64 {
	before, after = max(before, 0), max(after, 0)
	if position-float64(before) < 0 {
		position = float64(before)
	}
	if position+float64(size)+float64(after) > float64(limit) {
		position = float64(max(limit-size-after, 0))
	}
	return position
}

// effects returns the space around the text for the shadow and for the border of the letters.
func (d *drawtext) effects() edges {
	border := max(d.border, 0)
	return edges{
		top: border + max(-d.shadowY, 0), right: border + max(d.shadowX, 0),
		bottom: border + max(d.shadowY, 0), left: border + max(-d.shadowX, 0),
	}
}

// updateOpacity calculates the option alpha. If the result is not a number, the opacity does not change.
func (d *drawtext) updateOpacity() {
	switch alpha := d.calculate(d.alpha); {
	case alpha >= 1:
		d.opacity = 255
	case alpha <= 0:
		d.opacity = 0
	case !math.IsNaN(alpha):
		d.opacity = int(256 * alpha)
	}
}

// readBoxBorder reads the option boxborderw, which has from one to four numbers. An empty option does not change the border.
func (d *drawtext) readBoxBorder() {
	if !d.box {
		d.boxBorder = edges{}
		return
	}
	var v []int
	for _, text := range strings.FieldsFunc(d.boxBorderText, func(r rune) bool { return r == '|' }) {
		if len(v) < 4 {
			v = append(v, leadingInt(text))
		}
	}
	switch len(v) {
	case 1:
		d.boxBorder = edges{v[0], v[0], v[0], v[0]}
	case 2:
		d.boxBorder = edges{v[0], v[1], v[0], v[1]}
	case 3:
		d.boxBorder = edges{v[0], v[1], v[2], v[1]}
	case 4:
		d.boxBorder = edges{v[0], v[1], v[2], v[3]}
	}
}

// leadingInt reads a number at the start of a text. The result is zero if there is no number. It is atoi in C.
//
// Parameters:
//   - text: the text.
func leadingInt(text string) int {
	text = strings.TrimLeft(text, " \t\n\r\f\v")
	end := 0
	for end < len(text) && (text[end] >= '0' && text[end] <= '9' || end == 0 && (text[0] == '-' || text[0] == '+')) {
		end++
	}
	n, _ := strconv.ParseInt(text[:end], 10, 32)
	return int(n)
}

// draw draws the box and the text.
//
// Parameters:
//   - frame: the frame.
//   - p: the positions.
func (d *drawtext) draw(frame *avutil.Frame, p *plan) {
	left, top := p.x-p.margin.left, p.y-p.margin.top
	right, bottom := p.x+p.width+p.margin.right, p.y+p.height+p.margin.bottom
	if left >= frame.Width || top >= frame.Height || right <= 0 || bottom <= 0 {
		return
	}
	color := func(rgba [4]uint8) *draw.Color {
		rgba[3] = uint8(int(rgba[3]) * d.opacity / 255)
		c := d.drawer.Color(rgba)
		return &c
	}
	if d.box {
		d.drawer.Blend(frame, color(d.boxColor), left, top, right-left, bottom-top)
	}
	right, bottom = min(right, frame.Width), min(bottom, frame.Height)
	pass := func(c *draw.Color, x, y, shape int) {
		for i := range p.marks {
			m := &p.marks[i]
			b := m.pictures[shape][m.picture]
			column, row := x+m.x+b.Left+m.indent, y+m.y-b.Top+p.down
			skipX, skipY := max(left-column, 0), max(top-row, 0)
			column, row = column+skipX, row+skipY
			width, height := min(right-column, b.Width-skipX), min(bottom-row, b.Height-skipY)
			if width > 0 && height > 0 {
				mask := draw.Mask{Pixels: b.Pix[skipY*b.Width+skipX:], Width: width, Height: height, Stride: b.Width}
				d.drawer.BlendMask(frame, c, mask, column, row)
			}
		}
	}
	outer := shapeInside
	if d.border != 0 {
		outer = shapeBorder
	}
	if d.shadowX != 0 || d.shadowY != 0 {
		pass(color(d.shadowColor), d.shadowX, d.shadowY, outer)
	}
	if d.border != 0 {
		pass(color(d.borderColor), 0, 0, shapeBorder)
	}
	pass(color(d.fontColor), 0, 0, shapeInside)
}

// These are the indexes of the constants for the expressions. A constant that has several names has one index for each name.
const (
	varDisplayAspect = 0
	varChromaX       = 1
	varChromaY       = 2
	varLineHeight    = 3
	varMainH         = 5
	varMainW         = 8
	varGlyphAscent   = 11
	varGlyphDescent  = 13
	varGlyphH        = 15
	varGlyphW        = 16
	varFontAscent    = 17
	varFontDescent   = 18
	varTopAscent     = 19
	varBottomDescent = 20
	varNumber        = 21
	varSampleAspect  = 22
	varTime          = 23
	varTextH         = 24
	varTextW         = 26
	varX             = 28
	varY             = 29
	varPictureType   = 30
	varDuration      = 31
)

// variables has the constants and the functions for the expressions.
type variables struct {
	names   []string
	values  []float64
	program []eval.Function
	random  *lfg.Generator
}

// newVariables makes the constants. All values are zero.
func newVariables() variables {
	random := lfg.New(rand.Uint32())
	v := variables{
		names: strings.Fields("dar hsub vsub line_h lh main_h h H main_w w W max_glyph_a ascent max_glyph_d descent max_glyph_h " +
			"max_glyph_w font_a font_d top_a bottom_d n sar t text_h th text_w tw x y pict_type duration"),
		random: &random,
		program: []eval.Function{{Name: "rand", Parameters: 2, Call: func(context any, low, high float64) float64 {
			return low + float64((high-low)/math.MaxUint32*float64(context.(*lfg.Generator).Next()))
		}}},
	}
	v.values = make([]float64, len(v.names))
	return v
}

// set changes constants.
//
// Parameters:
//   - value: the new value.
//   - indexes: the constants.
func (v *variables) set(value float64, indexes ...int) {
	for _, i := range indexes {
		v.values[i] = value
	}
}

// calculate calculates an expression.
//
// Parameters:
//   - e: the expression.
func (v *variables) calculate(e *eval.Expression) float64 { return e.EvalWith(v.values, v.random) }

// calculateText calculates an expression that is a part of a text.
//
// Parameters:
//   - text: the expression.
func (v *variables) calculateText(text string) (float64, error) {
	e, err := eval.Parse(text, v.names, v.program...)
	if err != nil {
		return 0, fmt.Errorf("text expansion expression '%s' is not valid: %w", text, err)
	}
	result := v.calculate(e)
	if math.IsNaN(result) {
		return 0, fmt.Errorf("the result of the text expansion expression '%s' is not a number", text)
	}
	return result, nil
}

// templateFunctions returns the functions that the text can call.
func (d *drawtext) templateFunctions() map[string]function {
	number := function{0, 0, func(string, []string) (string, error) { return strconv.Itoa(toInt(d.values[varNumber])), nil }}
	date := function{0, 1, func(name string, a []string) (string, error) {
		pattern, now := usualDate, time.Now()
		if len(a) > 0 {
			pattern = a[0]
		}
		if name == "gmtime" {
			now = now.UTC()
		}
		return formatDate(pattern, now), nil
	}}
	expression := function{1, 1, func(_ string, a []string) (string, error) {
		v, err := d.calculateText(a[0])
		return avutil.Format("%f", v), err
	}}
	integer := function{2, 3, func(_ string, a []string) (string, error) {
		digits := 0
		if len(a) > 2 {
			var err error
			if digits, err = parseDigits(a[2]); err != nil {
				return "", err
			}
		}
		v, err := d.calculateText(a[0])
		if err != nil {
			return "", err
		}
		return formatInteger(v, a[1], digits)
	}}
	return map[string]function{
		"e": expression, "expr": expression, "eif": integer, "expr_int_format": integer, "gmtime": date, "localtime": date,
		"n": number, "frame_num": number,
		"metadata": {1, 2, func(_ string, a []string) (string, error) {
			if v, ok := d.metadata.Get(a[0]); ok || len(a) < 2 {
				return v, nil
			}
			return a[1], nil
		}},
		"pict_type": {0, 0, func(string, []string) (string, error) {
			return string("?IPBSipb"[toInt(d.values[varPictureType])]), nil
		}},
		"pts": {0, 3, d.formatPTS},
	}
}

// formatPTS makes the text for the time of the frame.
//
// Parameters:
//   - a: the arguments: the format, a duration that the function adds, and a pattern or "24HH".
func (d *drawtext) formatPTS(_ string, a []string) (string, error) {
	format, delta, pattern := "flt", "0", usualDate
	if len(a) > 0 {
		format = a[0]
	}
	if len(a) > 1 {
		delta = a[1]
	}
	if len(a) > 2 {
		pattern = a[2]
		if format == "hms" {
			if pattern != "24HH" {
				return "", fmt.Errorf("invalid argument '%s', '24HH' was expected", pattern)
			}
			d.context.Log("pts third argument 24HH is deprecated, use pts:hms24hh instead")
			format = "hms24hh"
		}
	}
	return formatTime(d.values[varTime], format, delta, pattern)
}
