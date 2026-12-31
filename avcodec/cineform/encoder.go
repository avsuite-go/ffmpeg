// The CineForm encoder
// Copyright (c) 2020 Paul B Mahol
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

// Ported to Go from libavcodec/cfhdenc.c in FFmpeg 9.1.

package cineform

import (
	"errors"
	"fmt"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These tags are only for information. The decoder ignores them.
const (
	tagFrameCount     = 11
	tagTransformCount = 13
	tagSpatialCount   = 15
	tagFirstTransform = 16
	tagGroupEnd       = 18
	tagLowBand        = 25
	tagLevelCount     = 26
	tagPixelOffset    = 33
	tagLowQuantizer   = 34
	tagLowPrecision   = 35
	tagWaveletType    = 37
	tagWaveletNumber  = 38
	tagWaveletLevel   = 39
	tagWaveletBands   = 40
	tagLowBorder      = 43
	tagHighBorder     = 44
	tagLowScale       = 45
	tagLowDivisor     = 46
	tagBandScale      = 54
	tagBandEnd        = 56
	tagFrameNumber    = -69
	tagPrescale       = 83
	markerLow         = 0x1A4A
	markerLowEnd      = 0x1B4B
	markerHigh        = 0x0D0D
	markerHighEnd     = 0x0C0C
	markerBand        = 0x0E0E
	pictureSample     = 9 // The type of a packet with a complete picture.
	channelSample     = 3 // The type of the data for the second channel and the next ones.
	encodedBands      = 1 + 3*spatialSteps
	leastHeight       = 32
	widthAlignment    = 16
	heightAlignment   = 8
	mostCoefficient   = 1023 // The largest absolute value of a quantized coefficient.
	longestRun        = 320
	mostMagnitude     = 255
)

// qualities has the names of the quality levels.
var qualities = []string{
	"film3+", "film3", "film2+", "film2", "film1.5", "film1+", "film1", "high+", "high", "medium+", "medium", "low+", "low",
}

// quantizers has the quantizers of the bands with a high frequency for each quality level. For each step of the transform, the first
// quantizer is for the bands with one high frequency, and the second one is for the band with two high frequencies. The indexes are the
// type of the format (YUV or RGB), and the type of the plane (the first plane or a different one).
var quantizers = [2][2][13][spatialSteps][2]uint16{
	{{
		{{16, 8}, {4, 2}, {6, 9}},
		{{16, 8}, {4, 2}, {6, 9}},
		{{16, 8}, {4, 2}, {7, 10}},
		{{16, 8}, {4, 2}, {8, 12}},
		{{16, 8}, {4, 2}, {16, 26}},
		{{24, 12}, {6, 3}, {24, 36}},
		{{24, 12}, {6, 3}, {24, 36}},
		{{32, 24}, {8, 6}, {32, 48}},
		{{32, 24}, {8, 6}, {32, 48}},
		{{48, 32}, {12, 8}, {64, 96}},
		{{48, 32}, {12, 8}, {64, 96}},
		{{64, 48}, {16, 12}, {96, 144}},
		{{64, 48}, {16, 12}, {128, 192}},
	}, {
		{{16, 8}, {4, 2}, {6, 9}},
		{{16, 8}, {4, 2}, {6, 12}},
		{{16, 8}, {4, 2}, {7, 14}},
		{{16, 8}, {4, 2}, {8, 16}},
		{{16, 8}, {4, 2}, {16, 26}},
		{{24, 12}, {6, 3}, {24, 36}},
		{{24, 12}, {6, 3}, {24, 48}},
		{{32, 24}, {8, 6}, {32, 48}},
		{{48, 32}, {12, 8}, {32, 64}},
		{{48, 32}, {12, 8}, {64, 96}},
		{{48, 32}, {12, 8}, {64, 128}},
		{{64, 48}, {16, 12}, {96, 160}},
		{{64, 48}, {16, 12}, {128, 192}},
	}}, {{
		{{16, 8}, {16, 8}, {24, 36}},
		{{16, 8}, {16, 8}, {24, 36}},
		{{16, 8}, {16, 8}, {32, 48}},
		{{16, 8}, {16, 8}, {32, 48}},
		{{16, 8}, {20, 10}, {80, 128}},
		{{24, 12}, {24, 12}, {96, 144}},
		{{24, 12}, {24, 12}, {96, 144}},
		{{32, 24}, {32, 24}, {128, 192}},
		{{32, 24}, {32, 24}, {128, 192}},
		{{48, 32}, {48, 32}, {256, 384}},
		{{48, 32}, {48, 32}, {256, 384}},
		{{56, 40}, {56, 40}, {512, 768}},
		{{64, 48}, {64, 48}, {512, 768}},
	}, {
		{{16, 8}, {16, 8}, {24, 36}},
		{{16, 8}, {16, 8}, {48, 72}},
		{{16, 8}, {16, 8}, {48, 72}},
		{{16, 8}, {16, 8}, {64, 96}},
		{{16, 8}, {20, 10}, {80, 128}},
		{{24, 12}, {24, 12}, {96, 144}},
		{{24, 12}, {24, 12}, {192, 288}},
		{{32, 24}, {32, 24}, {128, 192}},
		{{32, 24}, {32, 24}, {256, 384}},
		{{48, 32}, {48, 32}, {256, 384}},
		{{48, 32}, {48, 32}, {512, 768}},
		{{56, 40}, {56, 40}, {512, 768}},
		{{64, 48}, {64, 48}, {1024, 1536}},
	}},
}

// quantizerOf returns the quantizer of a band.
//
// Parameters:
//   - isRGB: true if the format is not YUV.
//   - plane: the number of the plane.
//   - quality: the quality level.
//   - step: the step of the transform. The first one has the smallest bands.
//   - band: the band in the step, from 0 to 2.
func quantizerOf(isRGB bool, plane, quality, step, band int) int {
	format, kind := 0, min(plane, 1)
	if isRGB {
		format = 1
	}
	if plane == 3 {
		kind = 0
	}
	const unusual = 4 // At this level, one quantizer of the third plane is different.
	if isRGB && plane == 2 && quality == unusual && step == 0 && band == 2 {
		return 10
	}
	return int(quantizers[format][kind][quality][step][band/2])
}

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{ID: "cfhd", Name: "cfhd", LongName: "GoPro CineForm HD", Options: []string{"quality", "threads"}},
		avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{avutil.PixelFormatYUV422P10LE, avutil.PixelFormatGBRP12LE, avutil.PixelFormatGBRAP12LE},
			Ranges:       []avutil.ColorRange{avutil.RangeLimited},
		}, openEncoder)
}

// openEncoder makes the encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	names := make(map[string]int, len(qualities))
	for i, name := range qualities {
		names[name] = i
	}
	quality := o.NamedInt("quality", 0, 0, len(qualities)-1, names)
	threads := picture.ReadThreads(o)
	if err := o.Err(); err != nil {
		return picture.Encoding{}, err
	}
	isRGB := frames.PixelFormat != avutil.PixelFormatYUV422P10LE
	least := leastSize << spatialSteps // The smallest width of a plane.
	if !isRGB {
		least *= 2
	}
	switch {
	case frames.Height < leastHeight:
		return picture.Encoding{}, fmt.Errorf("the height must be %d or more", leastHeight)
	case frames.Width%widthAlignment != 0:
		return picture.Encoding{}, fmt.Errorf("the width must be a multiple of %d", widthAlignment)
	case frames.Width < least:
		return picture.Encoding{}, fmt.Errorf("the width must be %d or more", (least+widthAlignment-1)&^(widthAlignment-1))
	case frames.Width > 1<<16-1 || frames.Height > 1<<16-heightAlignment:
		return picture.Encoding{}, errors.New("the picture is too large")
	}
	return picture.Encoding{Parameters: *frames, Threads: threads, New: func() picture.Coder {
		return newEncoder(frames, isRGB, quality)
	}}, nil
}

// encodedPlane has the bands of a plane.
type encodedPlane struct {
	width, height int                      // The size of the plane. The height is a multiple of 8.
	low           samples                  // The band with the lowest frequencies. At first, it has the samples of the plane.
	high          [spatialSteps][3]samples // The other bands. The first step has the smallest bands.
	splitter      [spatialSteps]rowSplitter
}

// encoder compresses pictures.
type encoder struct {
	width, height int
	isRGB         bool
	quality       int
	planes        []encodedPlane
	halves        [2]samples // The low and the high part after the horizontal filter.
	symbols       *symbols
	writer        bitio.Writer
}

// newEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - isRGB: true if the format is not YUV.
//   - quality: the quality level.
func newEncoder(frames *avcodec.Parameters, isRGB bool, quality int) *encoder {
	e := &encoder{width: frames.Width, height: frames.Height, isRGB: isRGB, quality: quality, symbols: encoderSymbols()}
	d := frames.PixelFormat.Descriptor()
	newSamples := func(width, height int) samples { return samples{make([]int16, width*height), width} }
	height := (frames.Height + heightAlignment - 1) &^ (heightAlignment - 1)
	for i := range d.Components {
		p := encodedPlane{width: frames.Width, height: height}
		if i > 0 {
			p.width >>= d.ChromaShiftX
		}
		p.low = newSamples(p.width, p.height)
		for step := range p.high {
			shift := spatialSteps - step
			for band := range p.high[step] {
				p.high[step][band] = newSamples(p.width>>shift, p.height>>shift)
			}
			p.splitter[step] = newRowSplitter(p.width >> shift)
		}
		e.planes = append(e.planes, p)
	}
	for i := range e.halves {
		e.halves[i] = newSamples(frames.Width/2, height)
	}
	return e
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	for i := range e.planes {
		e.load(f, i)
		e.transform(&e.planes[i])
	}
	w := &e.writer
	*w = bitio.NewWriter(out.Data)
	e.writeHeader(int(f.PTS))
	sizes := make([]int, len(e.planes))
	for i := range e.planes {
		sizes[i] = e.writePlane(i)
	}
	e.tags(tagGroupEnd, 0)
	out.Data = w.Bytes()
	const tablePosition = 8
	table := bitio.NewWriter(out.Data[tablePosition:tablePosition])
	for _, size := range sizes {
		table.Bits(32, uint32(size))
	}
	table.Bytes()
	return nil
}

// load copies the samples of a plane. Below the picture, it repeats the last row.
//
// Parameters:
//   - f: the frame.
//   - index: the number of the plane in the packet.
func (e *encoder) load(f *avutil.Frame, index int) {
	p := &e.planes[index]
	source := [4]int{0, 2, 1, 3}[index]
	for y := range p.height {
		dst := p.low.row(y)[:p.width]
		if y >= e.height {
			copy(dst, p.low.row(y-1))
			continue
		}
		copy(dst, avutil.View[int16](picture.Row(f, source, y)))
		if index == 3 {
			compressAlpha(dst)
		}
	}
}

// compressAlpha changes the opacity values. Then the values near 0 and near the maximum do not become equal to them because of the loss.
//
// Parameters:
//   - row: the values.
func compressAlpha(row []int16) {
	const most, almostAll = 1<<12 - 1, 4080
	for i, v := range row {
		if v > 0 && v < almostAll {
			v = int16((int32(v)*223+128)>>8) + 256
		}
		row[i] = min(max(v, 0), most)
	}
}

// transform calculates the bands of a plane.
//
// Parameters:
//   - p: the plane.
func (e *encoder) transform(p *encodedPlane) {
	width, height := p.width, p.height
	for step := spatialSteps - 1; step >= 0; step-- {
		if step == 1 || step == 0 && e.isRGB {
			for y := range height {
				quarter.Best(p.low.row(y)[:width])
			}
		}
		half := width / 2
		low, high := samples{e.halves[0].data, half}, samples{e.halves[1].data, half}
		for y := range height {
			p.splitter[step].split(low.row(y), high.row(y), p.low.row(y))
		}
		width, height = half, height/2
		splitRows(p.high[step][0], p.high[step][2], high, width, height)
		splitRows(p.low, p.high[step][1], low, width, height)
	}
}

// tags writes tags and their values.
//
// Parameters:
//   - values: a tag, then its value, then the next tag.
func (e *encoder) tags(values ...int) {
	for _, v := range values {
		e.writer.Bits(16, uint32(v))
	}
}

// writeHeader writes the parameters of the picture.
//
// Parameters:
//   - number: the number of the picture.
func (e *encoder) writeHeader(number int) {
	format, depth, prescale := 1, 10, 0x2000
	if e.isRGB {
		format, depth, prescale = 3, 12, 0x2800
	}
	if len(e.planes) == 4 {
		format = 4
	}
	e.tags(tagSampleType, pictureSample, tagIndexTable, len(e.planes))
	for range e.planes {
		e.writer.Bits(32, 0) // The sizes of the planes are not known.
	}
	e.tags(
		tagTransformType, oneTransform, tagFrameCount, 1, tagChannelCount, len(e.planes), tagFormat, format,
		tagTransformCount, spatialSteps, tagBandCount, encodedBands, tagSpatialCount, 2, tagFirstTransform, 3,
		tagWidth, e.width, tagHeight, e.planes[0].height, tagDisplayHeight, e.height, tagFrameNumber, number,
		tagPrecision, depth, tagPrescale, prescale, tagSampleFlags, 1,
	)
}

// writePlane writes the bands of a plane.
//
// Parameters:
//   - index: the number of the plane.
//
// The result is the number of bytes.
func (e *encoder) writePlane(index int) int {
	p := &e.planes[index]
	if index > 0 {
		e.tags(tagSampleType, channelSample, tagChannel, index)
	}
	e.tags(tagMarker, markerLow)
	start := e.writer.Len() / 8
	width, height := p.width>>spatialSteps, p.height>>spatialSteps
	e.tags(tagLowBand, 0, tagLevelCount, spatialSteps, tagLowWidth, width, tagLowHeight, height, tagPixelOffset, 0,
		tagLowQuantizer, 1, tagLowPrecision, 16, tagMarker, markerCoefficients)
	for y := range height {
		for _, v := range p.low.data[y*p.low.stride:][:width] {
			e.writer.Bits(16, uint32(v))
		}
	}
	e.alignWords() // FFmpeg does not do this. Decoders cannot read its files if the band has an odd number of coefficients.
	e.tags(tagMarker, markerLowEnd)
	for step := range p.high {
		width, height, level, kind := p.high[step][0].stride, p.height>>(spatialSteps-step), spatialSteps-step, 3
		if level == 1 {
			kind = 5
		}
		e.tags(tagMarker, markerHigh, tagWaveletType, kind, tagWaveletNumber, level, tagWaveletLevel, level, tagWaveletBands, 4,
			tagHighWidth, width, tagHighHeight, height, tagLowBorder, 0, tagHighBorder, 0, tagLowScale, 1, tagLowDivisor, 1)
		for band := range p.high[step] {
			quantizer := quantizerOf(e.isRGB, index, e.quality, step, band)
			e.tags(tagMarker, markerBand, tagBandInStep, band+1, tagBandCoding, 1, tagBandWidth, width, tagBandHeight, height,
				tagBand, 1+3*step+band, tagBandEncoding, 3, tagQuantizer, quantizer, tagBandScale, 1, tagBandHeader, 0)
			e.writeBand(p.high[step][band], quantizer)
			e.tags(tagBandEnd, 0)
		}
		e.tags(tagMarker, markerHighEnd)
	}
	return e.writer.Len()/8 - start
}

// writeBand quantizes and writes the coefficients of a band.
//
// Parameters:
//   - band: the coefficients.
//   - quantizer: the quantizer.
func (e *encoder) writeBand(band samples, quantizer int) {
	const shift, half = 15, 1 << 14
	factor := uint32(1<<shift) / uint32(quantizer)
	least := int32((half + factor - 1) / factor) // Smaller absolute values become zero.
	padding := -band.stride & 7                  // The rows in the file have a multiple of 8 coefficients.
	w, s, zeros := &e.writer, e.symbols, 0
	for ; len(band.data) > 0; band.data = band.data[band.stride:] {
		for _, v := range band.data[:band.stride] {
			sign := int32(v) >> 31
			magnitude := (int32(v) ^ sign) - sign
			if magnitude < least {
				zeros++
				continue
			}
			c := s.levels[min((uint32(magnitude)*factor+half)>>shift, mostCoefficient)]
			if zeros > 0 {
				s.writeZeros(w, zeros)
				zeros = 0
			}
			w.Bits(int(c.length), c.bits|uint32(sign)&1)
		}
		zeros += padding
	}
	s.writeZeros(w, zeros)
	w.Bits(int(s.end.length), s.end.bits)
	e.alignWords()
}

// alignWords writes zeros until the position is a multiple of 4 bytes.
func (e *encoder) alignWords() { e.writer.Bits(-e.writer.Len()&31, 0) }

// symbol is a code for coefficients.
type symbol struct {
	bits   uint32
	length uint8
	count  uint16 // The number of zeros.
}

// symbols has the codes of the encoder. They are those of the second set of codes in the decoder.
type symbols struct {
	levels [mostCoefficient + 1]symbol // The codes for the absolute values of the quantized coefficients. The last bit is for the sign.
	runs   [longestRun + 1]symbol      // The longest code for each number of zeros.
	end    symbol
}

// encoderSymbols makes the codes.
var encoderSymbols = sync.OnceValue(func() *symbols {
	s := new(symbols)
	var lengths []int8
	for _, r := range largeRuns {
		lengths = append(lengths, r.length)
	}
	var magnitudes [mostMagnitude + 1]symbol
	for _, c := range bitio.CodesFromLengths[int32](lengths, nil) {
		r := largeRuns[c.Symbol]
		code := symbol{bits: c.Bits, length: uint8(c.Length), count: uint16(r.count)}
		switch {
		case r.count == 0:
			s.end = code
		case r.level == 0:
			s.runs[r.count] = code
		default:
			magnitudes[r.level] = symbol{bits: c.Bits << 1, length: code.length + 1}
		}
	}
	for i := 2; i < len(s.runs); i++ {
		if s.runs[i].count == 0 {
			s.runs[i] = s.runs[i-1]
		}
	}
	// The magnitudes are not in proportion to the coefficients. Use the largest one that is not larger than the coefficient.
	magnitude := 0
	for i := range s.levels {
		for magnitude < mostMagnitude && int(expansions()[1][magnitude+1]) <= i {
			magnitude++
		}
		s.levels[i] = magnitudes[magnitude]
	}
	return s
})

// writeZeros writes a number of zeros.
//
// Parameters:
//   - w: the writer.
//   - count: the number of zeros.
func (s *symbols) writeZeros(w *bitio.Writer, count int) {
	for count > 0 {
		c := &s.runs[min(count, longestRun)]
		w.Bits(int(c.length), c.bits)
		count -= int(c.count)
	}
}
