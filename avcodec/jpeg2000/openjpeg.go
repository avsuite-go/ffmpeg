// JPEG 2000 encoding support via OpenJPEG
// Copyright (c) 2011 Michael Bradshaw <mjbshaw gmail com>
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

// Ported to Go from libavcodec/libopenjpegenc.c in FFmpeg 9.1.

package jpeg2000

import (
	"image"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/imagelibs/openjpeg"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{
		ID: "jpeg2000", Name: "libopenjpeg", LongName: "OpenJPEG JPEG 2000",
		Options: []string{
			"format", "profile", "cinema_mode", "prog_order", "numresolution", "irreversible", "disto_alloc", "fixed_quality",
			"compression_level",
		},
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatRGB24, avutil.PixelFormatRGBA, avutil.PixelFormatRGB48LE, avutil.PixelFormatRGBA64LE,
			avutil.PixelFormatGBRP, avutil.PixelFormatGBRP9LE, avutil.PixelFormatGBRP10LE, avutil.PixelFormatGBRP12LE,
			avutil.PixelFormatGBRP14LE, avutil.PixelFormatGBRP16LE,
			avutil.PixelFormatGRAY8, avutil.PixelFormatYA8, avutil.PixelFormatGRAY16LE, avutil.PixelFormatYA16LE,
			avutil.PixelFormatGRAY10LE, avutil.PixelFormatGRAY12LE, avutil.PixelFormatGRAY14LE,
			avutil.PixelFormatYUV420P, avutil.PixelFormatYUV422P, avutil.PixelFormatYUVA420P,
			avutil.PixelFormatYUV440P, avutil.PixelFormatYUV444P, avutil.PixelFormatYUVA422P,
			avutil.PixelFormatYUV411P, avutil.PixelFormatYUV410P, avutil.PixelFormatYUVA444P,
			avutil.PixelFormatYUV420P9LE, avutil.PixelFormatYUV422P9LE, avutil.PixelFormatYUV444P9LE,
			avutil.PixelFormatYUVA420P9LE, avutil.PixelFormatYUVA422P9LE, avutil.PixelFormatYUVA444P9LE,
			avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE,
			avutil.PixelFormatYUVA420P10LE, avutil.PixelFormatYUVA422P10LE, avutil.PixelFormatYUVA444P10LE,
			avutil.PixelFormatYUV420P12LE, avutil.PixelFormatYUV422P12LE, avutil.PixelFormatYUV444P12LE,
			avutil.PixelFormatYUV420P14LE, avutil.PixelFormatYUV422P14LE, avutil.PixelFormatYUV444P14LE,
			avutil.PixelFormatYUV420P16LE, avutil.PixelFormatYUV422P16LE, avutil.PixelFormatYUV444P16LE,
			avutil.PixelFormatYUVA420P16LE, avutil.PixelFormatYUVA422P16LE, avutil.PixelFormatYUVA444P16LE,
			avutil.PixelFormatXYZ12LE,
		},
		Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openLibrary)
}

// cinemaMode is a set of limits for digital cinema.
type cinemaMode struct {
	profile                   openjpeg.Profile
	largest, largestComponent int // The numbers of bytes in a picture and in one component.
}

// cinemaModes has the values of the option "cinema_mode".
var cinemaModes = [...]cinemaMode{
	{},
	{openjpeg.Cinema2K, 1302083, 1041666}, // 24 pictures in one second.
	{openjpeg.Cinema2K, 651041, 520833},   // 48 pictures in one second.
	{openjpeg.Cinema4K, 1302083, 1041666},
}

// openLibrary makes the encoder that uses the module openjpeg. Refer to [picture.OpenWriter].
func openLibrary(stream *avcodec.Parameters, o *avutil.Options) (picture.Writer, error) {
	const usualResolutions, mostResolutions = 6, 33
	settings := openjpeg.EncodeOptions{
		Raw: o.NamedInt("format", 2, 0, 2, map[string]int{"j2k": 0, "jp2": 2}) == 0,
		Progression: openjpeg.Progression(o.NamedInt("prog_order", int(openjpeg.LRCP), int(openjpeg.LRCP), int(openjpeg.CPRL), map[string]int{
			"lrcp": int(openjpeg.LRCP), "rlcp": int(openjpeg.RLCP), "rpcl": int(openjpeg.RPCL), "pcrl": int(openjpeg.PCRL),
			"cprl": int(openjpeg.CPRL),
		})),
		Irreversible: o.Int("irreversible", 0, 0, 1) != 0,
		Resolutions:  o.Int("numresolution", usualResolutions, 0, mostResolutions),
		Transform:    openjpeg.TransformOff,
		Workers:      1, // The encoder compresses more than one picture at the same time.
	}
	if settings.Resolutions == 0 {
		settings.Resolutions = usualResolutions
		for min(stream.Width, stream.Height)>>settings.Resolutions < 1 {
			settings.Resolutions--
		}
	}
	cinema := cinemaModes[o.NamedInt("cinema_mode", 0, 0, len(cinemaModes)-1, map[string]int{"off": 0, "2k_24": 1, "2k_48": 2, "4k_24": 3})]
	profiles := [...]openjpeg.Profile{openjpeg.ProfileNone, openjpeg.Cinema2K, openjpeg.Cinema4K}
	profile := profiles[o.NamedInt("profile", 0, 0, len(profiles)-1, map[string]int{"jpeg2000": 0, "cinema2k": 1, "cinema4k": 2})]
	ratio := 2 * max(o.Int("compression_level", 0, math.MinInt32, math.MaxInt32), 0)
	o.Int("disto_alloc", 1, 0, 1) // The library always uses the rate.
	// The option for a constant quality removes the limit, because FFmpeg has no option for the quality.
	if o.Int("fixed_quality", 0, 0, 1) == 0 && ratio > 0 {
		settings.Rates = []float32{float32(ratio)}
	}
	if cinema.profile != openjpeg.ProfileNone && profile != openjpeg.ProfileNone && cinema.profile != profile {
		return nil, picture.Unsupported("cinema_mode with a different profile")
	}
	settings.Profile = max(cinema.profile, profile)
	if cinema.profile != openjpeg.ProfileNone {
		settings.Transform = openjpeg.TransformOn
	}
	settings.MaxSize, settings.MaxComponentSize = cinema.largest, cinema.largestComponent
	return func(out []byte, f *avutil.Frame) ([]byte, error) {
		img, err := libraryImage(f)
		if err != nil {
			return nil, err
		}
		data, err := openjpeg.Encode(img, &settings)
		return append(out, data...), err
	}, nil
}

// libraryImage converts a frame to a picture of the module openjpeg.
//
// Parameters:
//   - f: the frame.
func libraryImage(f *avutil.Frame) (*openjpeg.Image, error) {
	const bitsPerByte = 8
	descriptor := f.PixelFormat.Descriptor()
	img := &openjpeg.Image{Bounds: image.Rect(0, 0, f.Width, f.Height), ColorSpace: openjpeg.ColorSYCC}
	if descriptor.Components <= 2 {
		img.ColorSpace = openjpeg.ColorGray
	} else if descriptor.Flags&(avutil.PixelRGB|avutil.PixelXYZ) != 0 {
		img.ColorSpace = openjpeg.ColorSRGB
	}
	img.Components = make([]openjpeg.Component, descriptor.Components)
	for i := range img.Components {
		source, c := &descriptor.Component[i], &img.Components[i]
		*c = openjpeg.Component{Width: f.Width, Height: f.Height, DX: 1, DY: 1, Precision: source.Depth}
		if i == 1 || i == 2 {
			c.DX, c.DY = 1<<descriptor.ChromaShiftX, 1<<descriptor.ChromaShiftY
			c.Width, c.Height = (f.Width+c.DX-1)/c.DX, (f.Height+c.DY-1)/c.DY
		}
		err := c.ReadBytes(f.Data[source.Plane], openjpeg.ByteLayout{
			Offset: source.Offset, Step: source.Step, Stride: f.Linesize[source.Plane],
			Size: (source.Shift + source.Depth + bitsPerByte - 1) / bitsPerByte,
		})
		if err != nil {
			return nil, err
		}
		if source.Shift != 0 {
			for j := range c.Samples {
				c.Samples[j] >>= source.Shift
			}
		}
	}
	return img, nil
}
