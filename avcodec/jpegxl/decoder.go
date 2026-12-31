// JPEG XL decoding support via libjxl
// Copyright (c) 2021 Leo Izen <leo.izen@gmail.com>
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

// Ported to Go from libavcodec/libjxldec.c in FFmpeg 9.1.

// Package jpegxl decodes and encodes JPEG XL pictures and animations.
package jpegxl

import (
	"errors"
	"fmt"
	"io"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/exif"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/jxl"
)

func init() {
	for _, d := range []avcodec.Descriptor{
		{ID: "jpegxl", Name: "libjxl", LongName: "libjxl JPEG XL"},
		{ID: "jpegxl_anim", Name: "libjxl_anim", LongName: "libjxl JPEG XL animated"},
	} {
		picture.Register(d, func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			return &decoder{Base: picture.NewBase(stream)}, nil
		})
	}
}

// decoder reads files. Each packet contains one file. It implements [picture.Follower].
type decoder struct {
	picture.Base
	file     *jxl.Decoder // It is nil after the last frame.
	format   jxl.PixelFormat
	profile  string // The color profile, or empty if the color properties are sufficient.
	packet   int64  // The time of the packet.
	ticks    int64  // The time of the next frame after the start of the animation.
	duration int64  // The duration of the packet.
	waiting  *avutil.Frame
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	d.Close()
	var err error
	if d.file, err = jxl.NewDecoder(packet.Data, jxl.DecodeOptions{MaxPixels: math.MaxInt32}); err != nil {
		return nil, invalid(err)
	}
	d.packet, d.ticks, d.duration = packet.PTS, 0, packet.Duration
	info := d.file.Info()
	if err := d.setFormat(info); err != nil {
		return nil, err
	}
	d.setColor(info)
	f, err := d.read()
	if err != nil {
		return nil, err
	}
	if len(info.Exif) != 0 {
		d.attachExif(f, info.Exif)
	}
	if info.Animation != nil { // The caller needs a frame now, but an error in a later frame must not remove this one.
		d.waiting, _ = d.read()
	}
	return f, nil
}

// NextPicture implements [picture.Follower].
func (d *decoder) NextPicture() *avutil.Frame {
	f := d.waiting
	d.waiting = nil
	if f != nil {
		d.waiting, _ = d.read()
	}
	return f
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	if d.waiting != nil {
		d.waiting.Release()
	}
	d.file, d.waiting = nil, nil
}

// invalid changes an error of the library to one of this program.
//
// Parameters:
//   - err: the error.
func invalid(err error) error { return fmt.Errorf("%w: %w", err, avutil.ErrInvalidData) }

// setFormat selects the format of the frames.
//
// Parameters:
//   - info: the header of the file.
func (d *decoder) setFormat(info *jxl.Info) error {
	const bits8, bits16 = 8, 16
	s := &d.Stream
	index := 0
	switch hasFloats := info.ExponentBits != 0 || info.BitsPerSample > bits16; {
	case info.BitsPerSample <= bits8:
		d.format.Type = jxl.Uint8
	case hasFloats && !(info.Gray && info.Alpha): // There is no format for floating-point numbers with gray and alpha.
		d.format.Type, index = jxl.Float32, 2
	default:
		d.format.Type, index = jxl.Uint16, 1
	}
	formats := [4][3]avutil.PixelFormat{
		{avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY16LE, avutil.PixelFormatGRAYF32LE},
		{avutil.PixelFormatYA8, avutil.PixelFormatYA16LE},
		{avutil.PixelFormatRGB24, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGBF32LE},
		{avutil.PixelFormatRGBA, avutil.PixelFormatRGBA64LE, avutil.PixelFormatRGBAF32LE},
	}
	d.format.Channels = 3
	if info.Gray {
		d.format.Channels = 1
	}
	s.Color.Alpha = avutil.AlphaUnspecified
	if info.Alpha {
		d.format.Channels++
		s.Color.Alpha = avutil.AlphaStraight
		if info.Premultiplied {
			s.Color.Alpha = avutil.AlphaPremultiplied
		}
	}
	s.PixelFormat, s.BitsPerRawSample = formats[d.format.Channels-1][index], info.BitsPerSample
	return d.SetSize(info.Width, info.Height)
}

// setColor sets the color properties of the frames. If they cannot describe the color space, the frames get a color profile.
//
// Parameters:
//   - info: the header of the file.
func (d *decoder) setColor(info *jxl.Info) {
	c := &d.Stream.Color
	c.Range, c.Space = avutil.RangeFull, avutil.SpaceUnspecified
	if !info.Gray {
		c.Space = avutil.SpaceRGB
	}
	d.profile = ""
	c.Primaries, c.Transfer = avutil.PrimariesUnspecified, avutil.TransferUnspecified
	encoding := d.file.Encoding()
	if encoding != nil {
		c.Primaries, c.Transfer = primaries(encoding), transfer(encoding)
		if info.Gray {
			c.Primaries = avutil.PrimariesUnspecified
		}
		if c.Transfer != avutil.TransferUnspecified && (info.Gray || c.Primaries != avutil.PrimariesUnspecified) {
			return
		}
	}
	if profile := d.file.Profile(); len(profile) != 0 {
		c.Primaries, c.Transfer, d.profile = avutil.PrimariesUnspecified, avutil.TransferUnspecified, string(profile)
	}
}

// primaries returns the color primaries that are near those of a file, or [avutil.PrimariesUnspecified].
//
// Parameters:
//   - e: the color space of the file.
func primaries(e *jxl.Encoding) avutil.ColorPrimaries {
	const precision = 300000
	color := func(v [2]float64) avutil.Chromaticity {
		return avutil.Chromaticity{X: avutil.FromFloat(v[0], precision), Y: avutil.FromFloat(v[1], precision)}
	}
	return avutil.Gamut{Red: color(e.Red), Green: color(e.Green), Blue: color(e.Blue), White: color(e.White)}.Primaries()
}

// transfer returns the transfer function of a file, or [avutil.TransferUnspecified].
//
// Parameters:
//   - e: the color space of the file.
func transfer(e *jxl.Encoding) avutil.ColorTransfer {
	const largestError = 0.001
	isNear := func(exponent float64) bool { return math.Abs(e.Gamma-1/exponent) < largestError }
	switch {
	case e.Gamma == 0:
		return avutil.KnownColor[avutil.ColorTransfer](int(e.Transfer))
	case isNear(2.2):
		return avutil.TransferGamma22
	case isNear(2.8):
		return avutil.TransferGamma28
	}
	return avutil.TransferUnspecified
}

// read decodes the next frame. The result is nil after the last one.
func (d *decoder) read() (*avutil.Frame, error) {
	if d.file == nil {
		return nil, nil
	}
	source, err := d.file.Next()
	if err != nil {
		d.file = nil
		if errors.Is(err, io.EOF) {
			return nil, nil
		}
		return nil, invalid(err)
	}
	f, err := d.NewFrame()
	if err != nil {
		return nil, err
	}
	if err := source.Read(f.Data[0], f.Linesize[0], d.format); err != nil {
		f.Release()
		return nil, invalid(err)
	}
	if d.profile != "" {
		f.SideData = append(f.SideData, avcodec.FrameICCProfile{Data: d.profile})
	}
	f.PTS, f.Duration = d.packet, d.duration
	if a := d.file.Info().Animation; a != nil {
		tick := avutil.Rational{Num: int(a.TicksDenominator), Den: int(a.TicksNumerator)}
		if f.PTS != avutil.NoTimestamp {
			f.PTS += avutil.RescaleTime(d.ticks, tick, d.Stream.TimeBase)
		}
		f.Duration = avutil.RescaleTime(int64(source.Duration), tick, d.Stream.TimeBase)
		if d.ticks != 0 {
			f.Key, f.Picture = false, 0
		}
		d.ticks += int64(source.Duration)
	}
	return f, nil
}

// attachExif adds the properties of a camera to a frame. The library already rotated the picture, thus the orientation has no
// function.
//
// Parameters:
//   - f: the frame.
//   - data: the properties.
func (d *decoder) attachExif(f *avutil.Frame, data []byte) {
	directory, err := exif.Parse(data, exif.TIFF)
	if err != nil {
		return // The picture is correct without these properties.
	}
	directory.Remove(exif.Orientation)
	directory.AddTo(&f.Metadata)
	directory.AttachTo(f)
}
