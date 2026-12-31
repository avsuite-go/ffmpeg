// JPEG XL encoding support via libjxl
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

// Ported to Go from libavcodec/libjxlenc.c in FFmpeg 9.1.

package jpegxl

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/exif"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/jxl"
)

func init() {
	options := []string{"effort", "distance", "modular", "xyb", "q", "global_quality"}
	support := avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGBA64LE,
			avutil.PixelFormatRGBF32LE, avutil.PixelFormatRGBAF32LE, avutil.PixelFormatGRAY8, avutil.PixelFormatYA8,
			avutil.PixelFormatGRAY16LE, avutil.PixelFormatYA16LE, avutil.PixelFormatGRAYF32LE,
		},
		Alphas: []avutil.AlphaMode{avutil.AlphaStraight, avutil.AlphaPremultiplied},
	}
	picture.RegisterWriter(avcodec.Descriptor{ID: "jpegxl", Name: "libjxl", LongName: "libjxl JPEG XL", Options: options}, support, openStill)
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			ID: "jpegxl_anim", Name: "libjxl_anim", LongName: "libjxl JPEG XL animated", Type: avcodec.Video, Options: options,
		},
		VideoSupport: support,
		New:          openAnimation,
	})
}

// distanceFor converts a quality to the largest visible difference that is permitted. The unit of the difference is that of the
// option "distance".
//
// Parameters:
//   - quality: the quality on the scale of JPEG files, from 0 to 100.
func distanceFor(quality float32) float32 {
	switch {
	case quality >= 100:
		return 0
	case quality >= 90:
		return (100 - quality) * 0.10
	case quality >= 30:
		return 0.1 + float32((100-quality)*0.09)
	case quality > 0:
		return 15 + float32((float32(59*quality)-4350)*quality)/9000
	}
	return 15
}

// readSettings reads the options.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func readSettings(frames *avcodec.Parameters, o *avutil.Options) (jxl.EncodeOptions, error) {
	const smallestLoss = 0.01
	descriptor := frames.PixelFormat.Descriptor()
	s := jxl.EncodeOptions{
		Width: frames.Width, Height: frames.Height, Effort: o.Int("effort", 7, 1, 9),
		Format:   jxl.PixelFormat{Channels: descriptor.Components, Type: sampleType(descriptor)},
		Distance: float32(o.Float("distance", -1, -1, 15)),
	}
	if s.Format.Type != jxl.Float32 {
		s.BitsPerSample = 8 * s.Format.Type.Size()
		if frames.BitsPerRawSample > 0 {
			s.BitsPerSample = min(frames.BitsPerRawSample, s.BitsPerSample)
		}
	}
	quality := avcodec.ReadQualityFrom(o, -1)
	isModular, hasXYB := o.Int("modular", 0, 0, 1) != 0, o.Int("xyb", 1, 0, 1) != 0
	if s.Distance < 0 {
		s.Distance = 1
		if quality >= 0 {
			s.Distance = distanceFor(float32(quality) / avcodec.QualityScale)
		}
	}
	if s.Distance > 0 {
		s.Distance = max(s.Distance, smallestLoss)
		if isModular || !hasXYB {
			return s, picture.Unsupported("option modular or xyb for compression with loss")
		}
	}
	return s, o.Err()
}

// sampleType returns the type of the samples of a pixel format.
//
// Parameters:
//   - descriptor: the pixel format.
func sampleType(descriptor *avutil.PixelDescriptor) jxl.SampleType {
	switch {
	case descriptor.Flags&avutil.PixelFloat != 0:
		return jxl.Float32
	case descriptor.Component[0].Depth > 8:
		return jxl.Uint16
	}
	return jxl.Uint8
}

// source returns the pixels of a frame with the number of bits that the file has.
//
// Parameters:
//   - s: the settings.
//   - f: the frame.
func source(s *jxl.EncodeOptions, f *avutil.Frame) jxl.Image {
	size := s.Format.Type.Size()
	if s.BitsPerSample == 0 || s.BitsPerSample == 8*size {
		return jxl.Image{Pixels: f.Data[0], Stride: f.Linesize[0]}
	}
	// The calculations are those of libjxl, thus the result is also the same for a value between two integers.
	factor, largest := float32(1/float64(int(1)<<(8*size)-1)), float32(int(1)<<s.BitsPerSample-1)
	convert := func(v int) int { return int(float32(float32(float32(v)*factor)*largest) + 0.5) }
	img := jxl.Image{Stride: f.Width * s.Format.PixelSize()}
	img.Pixels = make([]byte, 0, img.Stride*f.Height)
	for y := range f.Height {
		row := picture.Row(f, 0, y)[:img.Stride]
		for x := 0; x < len(row); x += size {
			if size == 1 {
				img.Pixels = append(img.Pixels, byte(convert(int(row[x]))))
			} else {
				v := convert(int(binary.LittleEndian.Uint16(row[x:])))
				img.Pixels = binary.LittleEndian.AppendUint16(img.Pixels, uint16(v))
			}
		}
	}
	return img
}

// describe adds the properties of a frame to the settings.
//
// Parameters:
//   - s: the settings.
//   - stream: the properties of the stream, for the case that the frame does not have them.
//   - f: the frame.
func describe(s *jxl.EncodeOptions, stream *avcodec.Parameters, f *avutil.Frame) error {
	s.Premultiplied = cmp.Or(stream.Color.Alpha, f.Color.Alpha) == avutil.AlphaPremultiplied
	s.Orientation = 1
	if properties, err := exif.ForFrame(f); err == nil && len(properties) != 0 {
		directory, err := exif.Parse(properties, exif.TIFF)
		if err != nil {
			return err
		}
		if entry := directory.Get(exif.Orientation); entry != nil {
			if v := entry.Integers(); len(v) != 0 {
				s.Orientation = int(v[0])
			}
			directory.Remove(exif.Orientation) // The file has this number at a different position.
		}
		if len(directory.Entries) != 0 {
			s.Exif = directory.Append(nil, exif.TIFF)
		}
	}
	return setColor(s, avutil.Color{
		Primaries: cmp.Or(f.Color.Primaries, stream.Color.Primaries), Transfer: cmp.Or(f.Color.Transfer, stream.Color.Transfer),
	}, f)
}

// setColor sets the color space.
//
// Parameters:
//   - s: the settings.
//   - color: the color properties.
//   - f: the frame. Its color profile has priority.
func setColor(s *jxl.EncodeOptions, color avutil.Color, f *avutil.Frame) error {
	const kindStart, kindEnd = 16, 20
	kind := "RGB "
	if s.Format.Channels <= 2 {
		kind = "GRAY"
	}
	profile, _ := avutil.FindFrameData[avcodec.FrameICCProfile](f.SideData)
	if len(profile.Data) > kindEnd && profile.Data[kindStart:kindEnd] == kind {
		s.Color.ICC, s.Color.Short = []byte(profile.Data), true
		return nil
	}
	switch color.Transfer {
	case avutil.TransferBT709, avutil.TransferLinear, avutil.TransferIEC6196621, avutil.TransferSMPTE428, avutil.TransferSMPTE2084,
		avutil.TransferAribStdB67, avutil.TransferGamma22, avutil.TransferGamma28:
	default:
		color.Transfer = avutil.TransferIEC6196621
		if s.Format.Type == jxl.Float32 {
			color.Transfer = avutil.TransferLinear
		}
	}
	if color.Primaries == avutil.PrimariesUnspecified {
		color.Primaries = avutil.PrimariesBT709
	}
	gamut, known := color.Primaries.Gamut()
	if !known {
		return fmt.Errorf("color primaries %v: %w", color.Primaries, avutil.ErrInvalidData)
	}
	point := func(c avutil.Chromaticity) [2]float64 { return [2]float64{c.X.Float(), c.Y.Float()} }
	s.Color.Encoding = &jxl.Encoding{
		White: point(gamut.White), Red: point(gamut.Red), Green: point(gamut.Green), Blue: point(gamut.Blue),
		Transfer: uint8(avutil.ColorCode(color.Transfer)), Intent: jxl.Relative,
	}
	return nil
}

// openStill makes the encoder for independent pictures. Refer to [picture.OpenWriter].
func openStill(stream *avcodec.Parameters, o *avutil.Options) (picture.Writer, error) {
	settings, err := readSettings(stream, o)
	return func(out []byte, f *avutil.Frame) ([]byte, error) {
		s := settings
		if err := describe(&s, stream, f); err != nil {
			return nil, err
		}
		file := bytes.NewBuffer(out)
		err := jxl.Encode(file, source(&s, f), s)
		return file.Bytes(), err
	}, err
}

// animationEncoder makes one file. Each packet has the bytes for one frame. It implements [avcodec.Encoder].
type animationEncoder struct {
	parameters avcodec.Parameters
	settings   jxl.EncodeOptions
	file       *jxl.Encoder
	out        bytes.Buffer  // The bytes that are not in a packet yet.
	previous   *avutil.Frame // The frame that has no packet yet, because its duration is not known.
	duration   int64         // The duration of the last frame.
	isLater    bool          // There was a packet before.
}

// openAnimation makes the encoder for animations.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openAnimation(frames *avcodec.Parameters, o *avutil.Options) (avcodec.Encoder, error) {
	const usualRate = 200000
	e := &animationEncoder{parameters: *frames}
	if e.parameters.BitRate == 0 { // The bit rate has no effect, but some formats contain it.
		e.parameters.BitRate = usualRate
	}
	e.parameters.ID = "jpegxl_anim"
	var err error
	e.settings, err = readSettings(frames, o)
	e.settings.Animation = &jxl.Animation{TicksNumerator: uint32(frames.TimeBase.Den), TicksDenominator: uint32(frames.TimeBase.Num)}
	return e, err
}

// Parameters implements [avcodec.Encoder].
func (e *animationEncoder) Parameters() *avcodec.Parameters { return &e.parameters }

// Encode implements [avcodec.Encoder].
func (e *animationEncoder) Encode(f *avutil.Frame, emit func(*avcodec.Packet) error) error {
	if f != nil {
		if p := &e.parameters; f.Width != p.Width || f.Height != p.Height || f.PixelFormat != p.PixelFormat {
			return picture.Unsupported("change of the format of the pictures")
		}
	}
	if e.previous != nil {
		if err := e.write(f, emit); err != nil {
			return err
		}
	}
	if f != nil {
		e.previous = f.Share()
	}
	return nil
}

// write writes the previous frame.
//
// Parameters:
//   - next: the frame after it, or nil.
//   - emit: gets the packet.
func (e *animationEncoder) write(next *avutil.Frame, emit func(*avcodec.Packet) error) (err error) {
	f := e.previous
	defer e.Close()
	if e.file == nil {
		if err = describe(&e.settings, &e.parameters, f); err != nil {
			return err
		}
		if e.file, err = jxl.NewEncoder(&e.out, e.settings); err != nil {
			return err
		}
	}
	switch {
	case f.Duration != 0:
		e.duration = f.Duration
	case next != nil:
		e.duration = next.PTS - f.PTS
	case e.duration == 0:
		e.duration = 1
	}
	img := source(&e.settings, f)
	img.Duration = uint32(e.duration)
	if err = e.file.WriteFrame(img); err != nil {
		return err
	}
	if next == nil {
		if err = e.file.Close(); err != nil {
			return err
		}
	}
	p := avcodec.Packet{PTS: f.PTS, DTS: f.PTS, Duration: e.duration, Key: !e.isLater, Data: bytes.Clone(e.out.Bytes())}
	e.out.Reset()
	e.isLater = true
	if err = emit(&p); err != nil {
		return fmt.Errorf("packet of an animation: %w", err)
	}
	return nil
}

// Close implements [avcodec.Closer].
func (e *animationEncoder) Close() {
	if e.previous != nil {
		e.previous.Release()
		e.previous = nil
	}
}
