// HuffYUV encoder
// Copyright (c) 2002-2014 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/huffyuvenc.c in FFmpeg 9.1.

package huffyuv

import (
	"errors"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// variantFormats has the pixel formats of the FFmpeg variant.
var variantFormats = []avutil.PixelFormat{
	avutil.PixelFormatYUV420P, avutil.PixelFormatYUV422P, avutil.PixelFormatYUV444P, avutil.PixelFormatYUV411P,
	avutil.PixelFormatYUV410P, avutil.PixelFormatYUV440P,
	avutil.PixelFormatGBRP, avutil.PixelFormatGBRP9LE, avutil.PixelFormatGBRP10LE, avutil.PixelFormatGBRP12LE,
	avutil.PixelFormatGBRP14LE, avutil.PixelFormatGBRP16LE,
	avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY16LE,
	avutil.PixelFormatYUVA420P, avutil.PixelFormatYUVA422P, avutil.PixelFormatYUVA444P, avutil.PixelFormatGBRAP,
	avutil.PixelFormatYUV420P9LE, avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV420P12LE,
	avutil.PixelFormatYUV420P14LE, avutil.PixelFormatYUV420P16LE,
	avutil.PixelFormatYUV422P9LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV422P12LE,
	avutil.PixelFormatYUV422P14LE, avutil.PixelFormatYUV422P16LE,
	avutil.PixelFormatYUV444P9LE, avutil.PixelFormatYUV444P10LE, avutil.PixelFormatYUV444P12LE,
	avutil.PixelFormatYUV444P14LE, avutil.PixelFormatYUV444P16LE,
	avutil.PixelFormatYUVA420P9LE, avutil.PixelFormatYUVA420P10LE, avutil.PixelFormatYUVA420P16LE,
	avutil.PixelFormatYUVA422P9LE, avutil.PixelFormatYUVA422P10LE, avutil.PixelFormatYUVA422P16LE,
	avutil.PixelFormatYUVA444P9LE, avutil.PixelFormatYUVA444P10LE, avutil.PixelFormatYUVA444P16LE,
	avutil.PixelFormatRGB24, avutil.PixelFormatBGRA,
}

func init() {
	register := func(name, longName string, formats []avutil.PixelFormat, options ...string) {
		picture.RegisterEncoder(
			avcodec.Descriptor{Name: name, LongName: longName, Options: append(options, "pred", "non_deterministic", "flags", "stats", "threads")},
			avcodec.VideoSupport{PixelFormats: formats, Ranges: []avutil.ColorRange{avutil.RangeLimited}}, openEncoder)
	}
	register("huffyuv", "Huffyuv / HuffYUV", []avutil.PixelFormat{avutil.PixelFormatYUV422P, avutil.PixelFormatRGB24, avutil.PixelFormatBGRA})
	register("ffvhuff", "Huffyuv FFmpeg variant", variantFormats, "context")
}

// coder makes HuffYUV packets.
type coder struct {
	*encoderSettings
	words  [4]losslessvideo.Words
	counts [4][]uint64 // The numbers of the symbols in the pictures. They are nil if the encoder does not need them.
	w      bitio.Writer
	diffs  [3][]byte // Refer to [decoder].

	// These fields are for the first of two passes.
	number int // The number of the next picture.
	report strings.Builder
}

// encoderSettings has the properties of a stream and the results of the options.
type encoderSettings struct {
	header
	flags  avcodec.Flags
	width  int
	isRGB  bool // The pixels are packed.
	pixel  int  // The number of bytes of a packed pixel.
	symbol int  // The number of the possible symbols.
}

// openEncoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(o)}
	s := &encoderSettings{flags: avcodec.ReadFlags(o), width: frames.Width}
	s.predictor = o.NamedInt("pred", predictLeft, predictLeft, predictMedian,
		map[string]int{"left": predictLeft, "plane": predictPlane, "median": predictMedian})
	s.hasTables = o.Int("context", 0, 0, 1) != 0
	o.Bool("non_deterministic", false) // Here, the result never depends on the threads.
	statistics := o.String("stats", "")
	if o.Err() != nil {
		return e, o.Err()
	}
	if err := s.setFormat(frames); err != nil {
		return e, err
	}
	e.Parameters.BitsPerCodedSample = s.bitsPerPixel

	c := &coder{encoderSettings: s}
	counts, err := s.firstCounts(statistics)
	if err != nil {
		return e, err
	}
	tables, err := c.makeTables(counts)
	if err != nil {
		return e, err
	}
	e.Parameters.Extradata = append(s.appendHeader(nil), tables...)

	isFirstPass := s.flags.Has(avcodec.FlagFirstPass)
	switch {
	case s.hasTables && s.flags&(avcodec.FlagFirstPass|avcodec.FlagSecondPass) != 0:
		return e, errors.New("the option context does not permit two passes")
	case s.hasTables:
		c.counts = s.contextCounts(frames.Width * frames.Height)
	case isFirstPass:
		c.counts = newCounts(s.symbol)
	}
	if c.counts[0] != nil {
		e.Threads = 1 // The counts of a picture have an effect on the next one.
	}
	e.New = func() picture.Coder {
		next := &coder{encoderSettings: s, words: c.words, counts: c.counts}
		for i := range next.diffs {
			next.diffs[i] = make([]byte, 4*s.width)
		}
		return next
	}
	return e, nil
}

// setFormat finds the properties of the pixel format, and examines if the size is permitted.
//
// Parameters:
//   - frames: the format of the frames.
func (s *encoderSettings) setFormat(frames *avcodec.Parameters) error {
	d := frames.PixelFormat.Descriptor()
	s.format, s.version, s.depth = frames.PixelFormat, 2, d.Component[0].Depth
	s.hasChroma, s.hasAlpha = d.Components > 2, d.Flags&avutil.PixelAlpha != 0
	s.shiftX, s.shiftY = d.ChromaShiftX, d.ChromaShiftY
	s.symbol = min(1<<s.depth, mostSymbols)
	s.isInterlaced = s.flags.Has(avcodec.FlagFieldMotion)
	switch s.format {
	case avutil.PixelFormatYUV420P:
		s.bitsPerPixel = 12
	case avutil.PixelFormatYUV422P:
		s.bitsPerPixel = 16
	case avutil.PixelFormatRGB24, avutil.PixelFormatBGRA:
		s.bitsPerPixel, s.pixel = d.BitsPerPixel(), d.Components
		s.isRGB, s.isDecorrelate = true, true
	default:
		s.version = 3
		return nil
	}
	const smallestWidth = 4
	switch isMedian := s.predictor == predictMedian; {
	case !s.isRGB && s.width%2 != 0:
		return picture.Invalid("odd width")
	case isMedian && s.isRGB:
		return picture.Unsupported("median prediction for RGB")
	case isMedian && (s.width < smallestWidth || frames.Height < (1+s.step())<<s.shiftY):
		return picture.Unsupported("size of the picture for the median prediction")
	}
	return nil
}

// appendHeader writes the first part of the extradata.
//
// Parameters:
//   - out: the function appends the bytes to it.
func (s *encoderSettings) appendHeader(out []byte) []byte {
	method, layout, flags := byte(s.predictor), byte(s.bitsPerPixel), byte(0x20)
	if s.isDecorrelate {
		method |= 0x40
	}
	if s.isInterlaced {
		flags = 0x10
	}
	if s.hasTables {
		flags |= 0x40
	}
	if s.version < 3 {
		return append(out, method, layout, flags, 0)
	}
	layout = byte((s.depth-1)<<4 | s.shiftX | s.shiftY<<2)
	switch {
	case s.hasChroma && s.format.Descriptor().IsYUV():
		flags |= 1
	case s.hasChroma:
		flags |= 2
	}
	if s.hasAlpha {
		flags |= 4
	}
	return append(out, method, layout, flags, 1)
}

// newCounts returns counts that are zero.
//
// Parameters:
//   - symbols: the number of the possible symbols.
func newCounts(symbols int) (counts [4][]uint64) {
	for i := range counts {
		counts[i] = make([]uint64, symbols)
	}
	return counts
}

// estimate returns counts for differences that are usually small.
//
// Parameters:
//   - total: gives the count of the symbol zero for a component.
func (s *encoderSettings) estimate(total func(component int) int) [4][]uint64 {
	counts := newCounts(s.symbol)
	for i := range counts {
		for j := range counts[i] {
			distance := min(j, s.symbol-j)
			counts[i][j] = uint64(total(i) / (distance*distance + 1))
		}
	}
	return counts
}

// firstCounts returns the counts for the tables in the extradata.
//
// Parameters:
//   - statistics: the results of the first pass, or an empty string.
func (s *encoderSettings) firstCounts(statistics string) (counts [4][]uint64, err error) {
	if !s.flags.Has(avcodec.FlagSecondPass) || statistics == "" {
		return s.estimate(func(int) int { return 100_000_000 }), nil
	}
	counts = newCounts(s.symbol)
	for i := range counts {
		for j := range counts[i] {
			counts[i][j] = 1
		}
	}
	fields := strings.Fields(statistics)
	if len(fields)%(len(counts)*s.symbol) != 0 {
		return counts, errors.New("the statistics of the first pass are not complete")
	}
	for i, field := range fields {
		v, err := strconv.ParseUint(field, 10, 63)
		if err != nil {
			return counts, errors.New("the statistics of the first pass are not correct")
		}
		counts[i/s.symbol%len(counts)][i%s.symbol] += v
	}
	return counts, nil
}

// contextCounts returns the first counts if each packet has its own tables.
//
// Parameters:
//   - pixels: the number of pixels of a picture.
func (s *encoderSettings) contextCounts(pixels int) [4][]uint64 {
	return s.estimate(func(component int) int {
		if component == 0 {
			return pixels / 10
		}
		return pixels / 40
	})
}

// makeTables makes the codes for all components, and returns their description.
//
// Parameters:
//   - counts: tells how frequent each symbol is.
func (c *coder) makeTables(counts [4][]uint64) (description []byte, err error) {
	components := 3
	if c.version > 2 {
		components = c.planes()
	}
	for i := range components {
		lengths := losslessvideo.CodeLengths(counts[i], true)
		if c.words[i], err = losslessvideo.NewWords(lengths, false); err != nil {
			return nil, err
		}
		description = appendLengths(description, lengths)
	}
	return description, nil
}

// appendLengths writes the lengths of the codes for one component. It is the opposite of [readLengths].
//
// Parameters:
//   - out: the function appends the description to it.
//   - lengths: the lengths.
func appendLengths(out []byte, lengths []uint8) []byte {
	const mostRepeated, mostPacked = 255, 7
	for len(lengths) > 0 {
		length, count := lengths[0], 1
		for count < min(len(lengths), mostRepeated) && lengths[count] == length {
			count++
		}
		if count > mostPacked {
			out = append(out, length, byte(count))
		} else {
			out = append(out, length|byte(count)<<5)
		}
		lengths = lengths[count:]
	}
	return out
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const wordSize = 4
	tableSize := 0
	c.w = bitio.NewWriter(c.w.Bytes())
	if c.hasTables {
		description, err := c.makeTables(c.counts)
		if err != nil {
			return err
		}
		for _, counts := range c.counts {
			for i := range counts {
				counts[i] /= 2 // Old pictures are less important.
			}
		}
		c.w.Append(description)
		tableSize = len(description)
	}
	switch {
	case c.isRGB:
		c.encodeRGB(f)
	case c.version < 3:
		c.encodeYUV(f)
	default:
		for plane := range c.planes() {
			if c.depth == 8 {
				encodePlane[uint8](c, f, plane)
			} else {
				encodePlane[uint16](c, f, plane)
			}
		}
	}
	size := (tableSize + (c.w.Len()-8*tableSize+31)/8) &^ (wordSize - 1)
	c.w.Bits(32, 0)
	out.Data = losslessvideo.SwapWords(out.Data, c.w.Bytes()[:size])
	c.reportCounts()
	return nil
}

// reportCounts adds the counts to the result of the first pass. FFmpeg does this only for each group of 32 pictures, after its first
// picture.
func (c *coder) reportCounts() {
	const distance = 32
	if c.flags.Has(avcodec.FlagFirstPass) && c.number%distance == 0 {
		for _, counts := range c.counts {
			for _, count := range counts {
				c.report.WriteString(strconv.FormatUint(count, 10))
				c.report.WriteByte(' ')
			}
			c.report.WriteByte('\n')
			clear(counts)
		}
	}
	c.number++
}

// FinalStatistics implements [avcodec.FinalStatisticsEncoder].
func (c *coder) FinalStatistics() string { return c.report.String() }
