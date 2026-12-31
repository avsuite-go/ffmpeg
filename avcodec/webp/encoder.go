// WebP encoding support via libwebp
// Copyright (c) 2013 Justin Ruggles <justin.ruggles@gmail.com>
// Copyright (c) 2015 Urvang Joshi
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

// Ported to Go from libavcodec/libwebpenc_common.c, libwebpenc.c and libwebpenc_animencoder.c in FFmpeg 9.1.

package webp

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/webp"
)

func init() {
	const longName = "libwebp WebP image"
	options := []string{"lossless", "preset", "cr_threshold", "cr_size", "quality", "compression_level", "q", "global_quality", "threads"}
	support := avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{avutil.PixelFormatBGRA, avutil.PixelFormatYUV420P, avutil.PixelFormatYUVA420P},
		Ranges:       []avutil.ColorRange{avutil.RangeLimited},
	}
	picture.RegisterEncoder(avcodec.Descriptor{ID: "webp", Name: "libwebp", LongName: longName, Options: options}, support, openStill)
	// This encoder also writes single pictures, thus it is the usual one.
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			ID: "webp", Name: "libwebp_anim", LongName: longName, Type: avcodec.Video, Options: options, Preferred: true,
		},
		VideoSupport: support,
		New:          openAnimation,
	})
}

// presetNone is the value of the option "preset" that uses the other options.
const presetNone webp.Preset = -1

// encoderSettings has the options that the two encoders have in common.
type encoderSettings struct {
	webp.EncodeOptions
	replenisher
	threads picture.Threads
}

// readSettings reads the options.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func readSettings(frames *avcodec.Parameters, o *avutil.Options) (*encoderSettings, error) {
	const largest, highestLevel, usualLevel = 16383, 6, 4
	s := &encoderSettings{EncodeOptions: *webp.NewEncodeOptions(), threads: picture.ReadThreads(o)}
	isLossless := o.Int("lossless", 0, 0, 1) != 0
	preset := avutil.Choice(o, "preset", presetNone, map[string]webp.Preset{
		"none": presetNone, "default": webp.PresetDefault, "picture": webp.PresetPicture, "photo": webp.PresetPhoto,
		"drawing": webp.PresetDrawing, "icon": webp.PresetIcon, "text": webp.PresetText,
	})
	s.Quality = float32(o.Float("quality", 75, 0, 100))
	if quality := avcodec.ReadQualityFrom(o, -1); quality >= 0 {
		s.Quality = min(float32(quality)/avcodec.QualityScale, 100)
	}
	level := o.Int("compression_level", usualLevel, math.MinInt32, math.MaxInt32)
	s.replenisher = replenisher{threshold: o.Int("cr_threshold", 0, 0, math.MaxInt32), size: o.Int("cr_size", 16, 0, 256)}
	if err := o.Err(); err != nil {
		return nil, err
	}
	if frames.Width > largest || frames.Height > largest {
		return nil, picture.Unsupported("size of the picture")
	}
	if s.threshold > 0 && s.size < 2 {
		return nil, picture.Unsupported("value of the option cr_size")
	}
	if preset == presetNone {
		s.Lossless, s.Method = isLossless, min(max(level, 0), highestLevel)
	} else if err := s.SetPreset(preset); err != nil { // A preset has its own level, and is always for lossy compression.
		return nil, err
	}
	return s, nil
}

// openStill makes the encoder for independent pictures.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openStill(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	s, err := readSettings(frames, o)
	if err != nil {
		return picture.Encoding{}, err
	}
	e := picture.Encoding{Parameters: *frames, Threads: s.threads}
	if s.threshold > 0 { // Each picture depends on the one before it.
		e.Threads = 1
		s.Threads = s.threads > 1
	}
	e.New = func() picture.Coder { return &stillEncoder{encoderSettings: s} }
	return e, nil
}

// stillEncoder makes a file from each picture. It implements [picture.Coder].
type stillEncoder struct {
	*encoderSettings
	source
}

// EncodePicture implements [picture.Coder].
func (e *stillEncoder) EncodePicture(f *avutil.Frame, out *picture.Output) (err error) {
	if err = e.load(f, &e.replenisher); err != nil {
		return err
	}
	if e.pixels != nil {
		out.Data, err = webp.EncodeRGBA(e.pixels, f.Width, f.Height, 4*f.Width, &e.EncodeOptions)
	} else {
		out.Data, err = webp.EncodeYUV(e.planes, &e.EncodeOptions)
	}
	return err
}

// source has a picture in the form that the library reads.
type source struct {
	pixels []byte       // The pixels as red, green, blue and alpha, or nil.
	planes *webp.Planes // It is valid if there are no pixels.
}

// load reads a frame.
//
// Parameters:
//   - f: the frame. The planes refer to its memory.
//   - r: finds the parts that do not change.
func (s *source) load(f *avutil.Frame, r *replenisher) (err error) {
	if f.PixelFormat == avutil.PixelFormatBGRA {
		s.pixels = s.pixels[:0]
		for y := range f.Height {
			row := picture.Row(f, 0, y)[:4*f.Width]
			for x := 0; x < len(row); x += 4 {
				s.pixels = append(s.pixels, row[x+2], row[x+1], row[x], row[x+3])
			}
		}
		return nil
	}
	s.planes = &webp.Planes{
		Width: f.Width, Height: f.Height, Y: f.Data[0], U: f.Data[1], V: f.Data[2], YStride: f.Linesize[0], UVStride: f.Linesize[1],
	}
	if r.threshold > 0 {
		s.planes.A, s.planes.AStride = r.compare(f), f.Width
		s.planes, err = s.planes.Simplify()
	} else if f.PixelFormat == avutil.PixelFormatYUVA420P {
		s.planes.A, s.planes.AStride = f.Data[3], f.Linesize[3]
	}
	return err
}

// replenisher finds the blocks that are almost the same as in the pictures before. These blocks become transparent.
type replenisher struct {
	threshold int // The smallest sum of the squared differences for a block that is visible, or zero to do nothing.
	size      int // The number of rows and columns of a block.

	seen  *avutil.Frame // The last visible contents of each block.
	alpha []byte
}

// compare returns the alpha values for a frame.
//
// Parameters:
//   - f: the frame.
func (r *replenisher) compare(f *avutil.Frame) []byte {
	if r.seen == nil {
		r.seen = f.Share()
		if err := r.seen.MakeWritable(); err != nil {
			return nil
		}
		r.alpha = make([]byte, f.Width*f.Height)
		for i := range r.alpha {
			r.alpha[i] = math.MaxUint8
		}
		return r.alpha
	}
	for y := 0; y < f.Height; y += r.size {
		for x := 0; x < f.Width; x += r.size {
			var value byte
			if r.difference(f, x, y) >= r.threshold {
				value = math.MaxUint8
				r.forBlock(f, x, y, func(row, seen []byte) { copy(seen, row) })
			}
			for row := y; row < min(y+r.size, f.Height); row++ {
				line := r.alpha[row*f.Width:][x:min(x+r.size, f.Width)]
				for i := range line {
					line[i] = value
				}
			}
		}
	}
	return r.alpha
}

// difference returns the sum of the squared differences of a block.
//
// Parameters:
//   - f: the frame.
//   - x, y: the position of the block.
func (r *replenisher) difference(f *avutil.Frame, x, y int) (sum int) {
	r.forBlock(f, x, y, func(row, seen []byte) {
		for i, v := range row {
			d := int(v) - int(seen[i])
			sum += d * d
		}
	})
	return sum
}

// forBlock calls a function for each row of a block in the three planes.
//
// Parameters:
//   - f: the frame.
//   - x, y: the position of the block.
//   - do: gets the row of the frame, and that of the earlier contents.
func (r *replenisher) forBlock(f *avutil.Frame, x, y int, do func(row, seen []byte)) {
	for plane := range 3 {
		width, height, left, top, size := f.Width, f.Height, x, y, r.size
		if plane > 0 {
			width, height, left, top, size = (width+1)/2, (height+1)/2, x/2, y/2, size/2
		}
		end := min(left+size, width)
		for line := top; line < min(top+size, height); line++ {
			do(picture.Row(f, plane, line)[left:end], picture.Row(r.seen, plane, line)[left:end])
		}
	}
}

// Close implements [avcodec.Closer].
func (r *replenisher) Close() {
	if r.seen != nil {
		r.seen.Release()
		r.seen = nil
	}
}

// animationEncoder makes one file from all pictures. It implements [avcodec.Encoder].
type animationEncoder struct {
	*encoderSettings
	source
	parameters avcodec.Parameters
	file       *webp.AnimationEncoder
	count      int
	start, end int64 // The time of the first picture, and the end of the last one.
}

// openAnimation makes the encoder for animations.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openAnimation(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
	const usualRate, white = 200000, 0xFFFFFFFF
	e := &animationEncoder{parameters: *frames}
	if e.parameters.BitRate == 0 { // The bit rate has no effect, but some formats contain it.
		e.parameters.BitRate = usualRate
	}
	e.parameters.ID = "webp"
	var err error
	if e.encoderSettings, err = readSettings(frames, o); err != nil {
		return nil, err
	}
	e.Threads = e.threads > 1
	e.file, err = webp.NewAnimationEncoder(frames.Width, frames.Height, &webp.AnimationOptions{Animation: webp.Animation{Background: white}})
	return e, err
}

// Parameters implements [avcodec.Encoder].
func (e *animationEncoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode implements [avcodec.Encoder].
func (e *animationEncoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if f == nil {
		return e.finish(emit)
	}
	if p := &e.parameters; f.Width != p.Width || f.Height != p.Height || f.PixelFormat != p.PixelFormat {
		return picture.Unsupported("change of the format of the pictures")
	}
	const milliseconds = 1000
	base := e.parameters.TimeBase
	time := int(int64(base.Num) * f.PTS * milliseconds / int64(base.Den))
	if err := e.load(f, &e.replenisher); err != nil {
		return err
	}
	var err error
	if e.pixels != nil {
		err = e.file.Add(e.pixels, 4*f.Width, time, &e.EncodeOptions)
	} else {
		err = e.file.AddYUV(e.planes, time, &e.EncodeOptions)
	}
	if err != nil {
		return err
	}
	if e.count == 0 {
		e.start = f.PTS
	}
	e.count++
	e.end = f.PTS + f.Duration
	return nil
}

// finish writes the file.
//
// Parameters:
//   - emit: gets the packet.
func (e *animationEncoder) finish(emit func(*avcodec.Packet) error) error {
	if e.count == 0 {
		return nil
	}
	data, err := e.file.Assemble()
	if err != nil {
		return err
	}
	e.count = 0
	p := avcodec.Packet{Data: data, PTS: e.start, DTS: e.start, Duration: max(e.end-e.start, 0), Key: true}
	return emit(&p)
}
