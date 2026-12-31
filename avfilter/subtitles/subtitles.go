// Subtitles in the pictures of a video
// Copyright (c) 2011 Baptiste Coudurier
// Copyright (c) 2011 Stefano Sabatini
// Copyright (c) 2012 Clément Bœsch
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

// Ported to Go from libavfilter/vf_subtitles.c in FFmpeg 9.1.

// Package subtitles has the filters that draw the subtitles of a file on a video.
package subtitles

import (
	"errors"
	"fmt"
	"math"
	"os"

	"github.com/avsuite-go/ffmpeg/avfilter"
	"github.com/avsuite-go/ffmpeg/avfilter/draw"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/pixels"
	"github.com/avsuite-go/ffmpeg/internal/subtitle"
	"github.com/avsuite-go/ffmpeg/internal/systemfont"
	"github.com/avsuite-go/imagelibs/ass"
)

func init() {
	avfilter.Register(&avfilter.Descriptor{
		Name: "ass", Description: "Render ASS subtitles onto input video using the libass library.",
		Options: []string{"filename", "original_size", "fontsdir", "alpha", "shaping", "script"},
		Aliases: map[string]string{"f": "filename"}, Commands: avfilter.Only("script"),
		Inputs: avfilter.VideoPads, Outputs: avfilter.VideoPads, New: newASS,
	})
	avfilter.Register(&avfilter.Descriptor{
		Name: "subtitles", Description: "Render text subtitles onto input video using the libass library.",
		Options: []string{
			"filename", "original_size", "fontsdir", "alpha", "charenc", "stream_index", "force_style", "wrap_unicode", "shaping",
		},
		Aliases: map[string]string{"f": "filename", "si": "stream_index"},
		Inputs:  avfilter.VideoPads, Outputs: avfilter.VideoPads, New: newSubtitles,
	})
}

// renderer draws a track on each frame. The two filters are different only in the source of the track.
type renderer struct {
	context *avfilter.Context
	engine  *subtitle.Engine
	track   *ass.Track
	images  *ass.Renderer
	drawer  *draw.Drawer

	fonts                         string // A directory with fonts, or empty.
	originalWidth, originalHeight int    // The size of the video before a change of its size, or zero.
	blendsAlpha, simple           bool
}

// newRenderer reads the options that the two filters have.
//
// Parameters:
//   - c: the filter.
//   - o: the options.
func newRenderer(c *avfilter.Context, o *avutil.Options) *renderer {
	r := &renderer{
		context: c, engine: subtitle.NewEngine(systemfont.All), fonts: o.String("fontsdir", ""), blendsAlpha: o.Bool("alpha", false),
		simple: o.NamedInt("shaping", -1, -1, 1, map[string]int{"auto": -1, "simple": 0, "complex": 1}) == 0,
	}
	size := avutil.Option(o, "original_size", [2]int{}, func(text string) (size [2]int, err error) {
		size[0], size[1], err = avutil.ParseImageSize(text)
		return size, err
	})
	r.originalWidth, r.originalHeight = size[0], size[1]
	return r
}

// addFonts gives the fonts of the directory to the engine.
func (r *renderer) addFonts() {
	if r.fonts != "" {
		r.engine.AddDirectory(r.fonts)
	}
}

// setTrack selects the script, and gives its fonts to the engine.
//
// Parameters:
//   - track: the script.
func (r *renderer) setTrack(track *ass.Track) {
	r.track = track
	for _, font := range track.Fonts {
		r.engine.AddFile(font.Data)
	}
}

// newASS makes the filter ass. A command also uses the function. Then the new filter keeps the fonts of the previous one.
func newASS(c *avfilter.Context, o *avutil.Options) (avfilter.Filter, error) {
	r := newRenderer(c, o)
	name, script := o.String("filename", ""), o.String("script", "")
	previous, _ := c.Filter().(*renderer)
	switch {
	case previous != nil:
		r.engine = previous.engine
	case (name == "") == (script == ""):
		return nil, errors.New("exactly one of filename and script must be set")
	default:
		r.addFonts()
	}
	text := []byte(script)
	if script == "" {
		var err error
		if text, err = os.ReadFile(name); err != nil {
			return nil, fmt.Errorf("the script cannot be read: %w", err)
		}
	}
	track, err := ass.Parse(text, nil)
	if err != nil {
		return nil, err
	}
	r.setTrack(track)
	return r, nil
}

// Negotiate implements [avfilter.Negotiator].
func (r *renderer) Negotiate() error {
	r.context.SetCommon(avfilter.Formats{PixelFormats: avfilter.AnyPixelFormat(draw.Supported)})
	return nil
}

// colors has the color space and the range for each value of [ass.Matrix]. The other values are the same as for BT601TV.
var colors = map[ass.Matrix]avutil.Color{
	ass.MatrixBT601TV:     {Space: avutil.SpaceSMPTE170M, Range: avutil.RangeLimited},
	ass.MatrixBT601PC:     {Space: avutil.SpaceSMPTE170M, Range: avutil.RangeFull},
	ass.MatrixBT709TV:     {Space: avutil.SpaceBT709, Range: avutil.RangeLimited},
	ass.MatrixBT709PC:     {Space: avutil.SpaceBT709, Range: avutil.RangeFull},
	ass.MatrixSMPTE240MTV: {Space: avutil.SpaceSMPTE240M, Range: avutil.RangeLimited},
	ass.MatrixSMPTE240MPC: {Space: avutil.SpaceSMPTE240M, Range: avutil.RangeFull},
	ass.MatrixFCCTV:       {Space: avutil.SpaceFCC, Range: avutil.RangeLimited},
	ass.MatrixFCCPC:       {Space: avutil.SpaceFCC, Range: avutil.RangeFull},
}

// ConfigureInput implements [avfilter.InputConfigurer].
func (r *renderer) ConfigureInput(in *avfilter.Link) (err error) {
	color := in.Color
	if r.track.Matrix != ass.MatrixNone {
		known, ok := colors[r.track.Matrix]
		if !ok {
			known = colors[ass.MatrixBT601TV]
		}
		color.Space, color.Range = known.Space, known.Range
	}
	if r.drawer, err = draw.New(in.PixelFormat, color); err != nil {
		return err
	}
	r.drawer.BlendsAlpha = r.blendsAlpha
	config := ass.Config{Width: in.Width, Height: in.Height, StorageWidth: in.Width, StorageHeight: in.Height, Simple: r.simple}
	if r.originalWidth != 0 && r.originalHeight != 0 {
		config.StorageWidth, config.StorageHeight = r.originalWidth, r.originalHeight
		config.PixelAspect = float64(in.Width) / float64(in.Height) / (float64(r.originalWidth) / float64(r.originalHeight))
	}
	r.images = ass.NewRenderer(r.track, r.engine, config)
	return nil
}

// FilterFrame implements [avfilter.FrameFilter].
func (r *renderer) FilterFrame(in *avfilter.Link, frame *avutil.Frame) error {
	var images []ass.Image
	// The renderer has no images for a time that is not known or that is too large.
	if now := in.PTSSeconds(frame.PTS) * 1000; math.Abs(now) < math.MaxInt64 {
		images = r.images.Render(int64(now))
	}
	if len(images) == 0 {
		return r.context.Outputs[0].Push(frame)
	}
	return pixels.Edit(r.context, frame, func(frame *avutil.Frame) {
		for _, image := range images {
			c := image.Color
			color := r.drawer.Color([4]uint8{uint8(c >> 24), uint8(c >> 16), uint8(c >> 8), 255 - c.Transparency()})
			mask := draw.Mask{Pixels: image.Pix, Width: image.Width, Height: image.Height, Stride: image.Stride}
			r.drawer.BlendMask(frame, &color, mask, image.X, image.Y)
		}
	})
}
