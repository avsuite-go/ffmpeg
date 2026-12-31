// PNG image format
// Copyright (c) 2003 Fabrice Bellard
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

// Ported to Go from libavcodec/pngenc.c in FFmpeg 9.1.

package png

import (
	"encoding/binary"
	"errors"
	"hash/crc32"
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/exif"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
)

// encoderFormat tells how the file contains the pixels of a pixel format.
type encoderFormat struct {
	pixels    avutil.PixelFormat
	color     colorType
	depth     int
	codedBits int // The number of bits of a pixel that a container shows, or zero.
}

// encoderFormats lists the formats with the best one first. The last one is not possible in an animation.
var encoderFormats = []encoderFormat{
	{avutil.PixelFormatRGB24, rgb, 8, 24},
	{avutil.PixelFormatRGBA, rgbAlpha, 8, 32},
	{avutil.PixelFormatRGB48BE, rgb, 16, 0},
	{avutil.PixelFormatRGBA64BE, rgbAlpha, 16, 0},
	{avutil.PixelFormatPAL8, paletted, 8, 8},
	{avutil.PixelFormatGRAY8, gray, 8, 0x28},
	{avutil.PixelFormatYA8, grayAlpha, 8, 0},
	{avutil.PixelFormatGRAY16BE, gray, 16, 0},
	{avutil.PixelFormatYA16BE, grayAlpha, 16, 0},
	{avutil.PixelFormatMONOBLACK, gray, 1, 1},
}

func init() {
	var formats []avutil.PixelFormat
	for _, f := range encoderFormats {
		formats = append(formats, f.pixels)
	}
	alphas := []avutil.AlphaMode{avutil.AlphaStraight}
	options := []string{"compression_level", "dpi", "dpm", "pred", "flags"}
	picture.RegisterEncoder(
		avcodec.Descriptor{
			Name: "png", LongName: "PNG (Portable Network Graphics) image", Options: append(slices.Clone(options), "threads"),
		},
		avcodec.VideoSupport{PixelFormats: formats, Alphas: alphas},
		func(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
			s, err := readSettings(frames, o)
			if err != nil {
				return picture.Encoding{}, err
			}
			return picture.Encoding{
				Parameters: s.stream, New: func() picture.Coder { return newImageWriter(s) }, Threads: picture.ReadThreads(o),
			}, nil
		})
	avcodec.RegisterEncoder(&avcodec.EncoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "apng", LongName: "APNG (Animated Portable Network Graphics) image", ID: "apng", Type: avcodec.Video,
			Options: options,
		},
		VideoSupport: avcodec.VideoSupport{PixelFormats: formats[:len(formats)-1], Alphas: alphas},
		New:          newAnimationEncoder,
	})
}

// filterMixed selects the best filter for each row.
const filterMixed = filterPaeth + 1

// settings contains the properties that all pictures of a stream have in common.
type settings struct {
	header
	stream  avcodec.Parameters
	level   int // The compression level.
	filter  int
	density int // The number of pixels in a meter, or zero if it is not known.
}

// readSettings reads the options.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func readSettings(frames *avcodec.Parameters, o *avutil.Options) (*settings, error) {
	const lowest, highest = math.MinInt32, math.MaxInt32
	s := &settings{
		stream: *frames, level: o.Int("compression_level", -1, lowest, highest), density: o.Int("dpm", 0, 0, 1<<16),
		filter: o.NamedInt("pred", filterPaeth, filterNone, filterMixed, map[string]int{
			"none": filterNone, "sub": filterSub, "up": filterUp, "avg": filterAverage, "paeth": filterPaeth, "mixed": filterMixed,
		}),
	}
	if s.level == -1 {
		s.level = deflate.Usual
	}
	s.level = min(max(s.level, 0), 9)
	if inches := o.Int("dpi", 0, 0, 1<<16); inches != 0 {
		if s.density != 0 {
			return nil, errors.New("only one of the options dpi and dpm is possible")
		}
		s.density = inches * 10000 / 254
	}
	i := slices.IndexFunc(encoderFormats, func(f encoderFormat) bool { return f.pixels == frames.PixelFormat })
	if i < 0 {
		return nil, picture.Unsupported("pixel format")
	}
	f := encoderFormats[i]
	s.header = header{
		width: frames.Width, height: frames.Height, depth: f.depth, color: f.color,
		interlaced: avcodec.ReadFlags(o).Has(avcodec.FlagFieldTransform),
	}
	s.stream.BitsPerCodedSample = f.codedBits
	if f.depth < 8 {
		s.filter = filterNone
	}
	return s, nil
}

// chunkWriter writes the chunks of a file.
type chunkWriter struct{ data []byte }

// add writes a chunk.
//
// Parameters:
//   - tag: the name of the chunk.
//   - parts: the contents.
func (w *chunkWriter) add(tag string, parts ...[]byte) {
	size := 0
	for _, part := range parts {
		size += len(part)
	}
	w.data = binary.BigEndian.AppendUint32(w.data, uint32(size))
	start := len(w.data)
	w.data = append(w.data, tag...)
	for _, part := range parts {
		w.data = append(w.data, part...)
	}
	w.data = binary.BigEndian.AppendUint32(w.data, crc32.ChecksumIEEE(w.data[start:]))
}

// addNumbers writes a chunk that contains numbers with 32 bits.
//
// Parameters:
//   - tag: the name of the chunk.
//   - numbers: the contents.
func (w *chunkWriter) addNumbers(tag string, numbers ...int) { w.add(tag, big32(numbers...)) }

// big32 returns the bytes of numbers with 32 bits.
//
// Parameters:
//   - numbers: the numbers.
func big32(numbers ...int) (data []byte) {
	for _, v := range numbers {
		data = binary.BigEndian.AppendUint32(data, uint32(v))
	}
	return data
}

// addHeaders writes the chunks before the image data.
//
// Parameters:
//   - s: the properties of the stream.
//   - f: the frame.
func (w *chunkWriter) addHeaders(s *settings, f *avutil.Frame) {
	interlace := byte(0)
	if s.interlaced {
		interlace = 1
	}
	w.add("IHDR", big32(s.width, s.height), []byte{byte(s.depth), byte(s.color), 0, 0, interlace})
	if s.density != 0 {
		w.add("pHYs", big32(s.density, s.density), []byte{1})
	} else {
		aspect := s.stream.SampleAspect
		if aspect.Den == 0 {
			aspect.Den = 1
		}
		w.add("pHYs", big32(aspect.Num, aspect.Den), []byte{0})
	}
	if stereo, found := avutil.FindFrameData[avcodec.FrameStereo3D](f.SideData); found && stereo.Type == avcodec.StereoSideBySide {
		order := byte(1)
		if stereo.Flags&1 != 0 {
			order = 0
		}
		w.add("sTER", []byte{order})
	}
	// Incorrect metadata of a camera does not prevent the picture.
	if properties, err := exif.ForFrame(f); err == nil && len(properties) != 0 {
		w.add("eXIf", properties)
	}
	w.addColors(s, f)
	if bits := s.stream.BitsPerRawSample; s.color == paletted {
		if bits > 0 && bits < 8 {
			w.add("sBIT", slices.Repeat([]byte{byte(bits)}, 3))
		}
		w.addPalette(picture.Palette(f))
	} else if bits > 0 && bits < s.depth {
		w.add("sBIT", slices.Repeat([]byte{byte(bits)}, s.color.channels()))
	}
}

// addColors writes the chunks that describe the colors.
//
// Parameters:
//   - s: the properties of the stream.
//   - f: the frame.
func (w *chunkWriter) addColors(s *settings, f *avutil.Frame) {
	const longestName, unit = 79, 100000
	profile, hasProfile := avutil.FindFrameData[avcodec.FrameICCProfile](f.SideData)
	if hasProfile && len(profile.Data) != 0 {
		name := profile.Name
		if name == "" {
			name = "icc"
		}
		w.add("iCCP", []byte(name[:min(len(name), longestName)]), []byte{0, 0},
			deflate.Compress([]byte(profile.Data), s.level, len(profile.Data)+1<<16))
	}
	primaries, transfer := f.Color.Primaries, f.Color.Transfer
	if primaries == avutil.PrimariesBT709 && transfer == avutil.TransferIEC6196621 {
		w.add("sRGB", []byte{1})
	} else if transfer != avutil.TransferUnspecified && !hasProfile {
		// A decoder ignores the profile if this chunk is there. If only the primaries are known, the chunk cHRM is sufficient.
		full := byte(1)
		if f.Color.Range == avutil.RangeLimited {
			full = 0
		}
		w.add("cICP", []byte{byte(avutil.ColorCode(primaries)), byte(avutil.ColorCode(transfer)), 0, full})
	}
	if light, found := avutil.FindFrameData[avcodec.FrameContentLight](f.SideData); found {
		w.addNumbers("cLLI", int(light.Max)*10000, int(light.MaxAverage)*10000)
	}
	if display, found := avutil.FindFrameData[avcodec.FrameMasteringDisplay](f.SideData); found {
		w.addMastering(&display.MasteringDisplay)
	}
	if g, known := primaries.Gamut(); known {
		var numbers []int
		for _, c := range []avutil.Chromaticity{g.White, g.Red, g.Green, g.Blue} {
			for _, v := range []avutil.Rational{c.X, c.Y} {
				numbers = append(numbers, int(math.RoundToEven(v.Float()*unit)))
			}
		}
		w.addNumbers("cHRM", numbers...)
	}
	if gamma := transfer.DisplayGamma(); gamma > 1e-6 {
		w.addNumbers("gAMA", int(math.RoundToEven(1/gamma*unit)))
	}
}

// addMastering writes the chunk mDCV.
//
// Parameters:
//   - d: the display.
func (w *chunkWriter) addMastering(d *avcodec.MasteringDisplay) {
	if d.HasPrimaries == 0 || d.HasLuminance == 0 {
		return
	}
	scale := func(v avcodec.SideRational, unit float64) int {
		return int(math.RoundToEven(float64(v.Num) / float64(v.Den) * unit))
	}
	var data []byte
	for _, point := range append(d.Primaries[:], d.WhitePoint) {
		for _, v := range point {
			data = binary.BigEndian.AppendUint16(data, uint16(scale(v, 50000)))
		}
	}
	w.add("mDCV", data, big32(scale(d.MaxLuminance, 10000), scale(d.MinLuminance, 10000)))
}

// addPalette writes the colors of a palette. If a color is not opaque, the function also writes the alpha values.
//
// Parameters:
//   - palette: the colors.
func (w *chunkWriter) addPalette(palette []uint32) {
	var colors, alphas []byte
	transparent := false
	for _, c := range palette[:256] {
		colors = append(colors, byte(c>>16), byte(c>>8), byte(c))
		alphas = append(alphas, byte(c>>24))
		transparent = transparent || c < picture.Opaque
	}
	w.add("PLTE", colors)
	if transparent {
		w.add("tRNS", alphas)
	}
}

// EncodePicture implements [picture.Coder].
func (w *imageWriter) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	w.data = append(out.Data, signature...)
	w.addHeaders(w.settings, f)
	w.sequence = 0
	w.addImage(f)
	w.add("IEND")
	out.Data, w.data = w.data, nil
	return nil
}
