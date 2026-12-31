// TIFF image encoder
// Copyright (c) 2007 Bartlomiej Wolowiec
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

// Ported to Go from libavcodec/tiffenc.c and libavcodec/rle.c in FFmpeg 9.1.

package tiff

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/exif"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/deflate"
	"github.com/avsuite-go/ffmpeg/internal/lzw"
)

// encoderFormat tells what the values of a pixel format are.
type encoderFormat struct {
	meaning  photometric
	hasAlpha bool
}

// encoderFormats has the formats of the encoder.
var encoderFormats = map[avutil.PixelFormat]encoderFormat{
	avutil.PixelFormatRGB24: {photometricRGB, false}, avutil.PixelFormatRGB48LE: {photometricRGB, false},
	avutil.PixelFormatRGBA: {photometricRGB, true}, avutil.PixelFormatRGBA64LE: {photometricRGB, true},
	avutil.PixelFormatPAL8:  {photometricPalette, false},
	avutil.PixelFormatGRAY8: {photometricBlackFirst, false}, avutil.PixelFormatGRAY16LE: {photometricBlackFirst, false},
	avutil.PixelFormatYA8: {photometricBlackFirst, true}, avutil.PixelFormatYA16LE: {photometricBlackFirst, true},
	avutil.PixelFormatMONOBLACK: {photometricBlackFirst, false}, avutil.PixelFormatMONOWHITE: {photometricWhiteFirst, false},
	avutil.PixelFormatYUV420P: {photometricYUV, false}, avutil.PixelFormatYUV422P: {photometricYUV, false},
	avutil.PixelFormatYUV440P: {photometricYUV, false}, avutil.PixelFormatYUV444P: {photometricYUV, false},
	avutil.PixelFormatYUV410P: {photometricYUV, false}, avutil.PixelFormatYUV411P: {photometricYUV, false},
}

func init() {
	picture.RegisterEncoder(
		avcodec.Descriptor{Name: "tiff", LongName: "TIFF image", Options: []string{"dpi", "compression_algo", "flags", "bitexact", "threads"}},
		avcodec.VideoSupport{
			PixelFormats: []avutil.PixelFormat{ // The best format is first.
				avutil.PixelFormatRGB24, avutil.PixelFormatRGB48LE, avutil.PixelFormatPAL8, avutil.PixelFormatRGBA, avutil.PixelFormatRGBA64LE,
				avutil.PixelFormatGRAY8, avutil.PixelFormatYA8, avutil.PixelFormatGRAY16LE, avutil.PixelFormatYA16LE,
				avutil.PixelFormatMONOBLACK, avutil.PixelFormatMONOWHITE, avutil.PixelFormatYUV420P, avutil.PixelFormatYUV422P,
				avutil.PixelFormatYUV440P, avutil.PixelFormatYUV444P, avutil.PixelFormatYUV410P, avutil.PixelFormatYUV411P,
			},
			Ranges: []avutil.ColorRange{avutil.RangeLimited},
		},
		newEncoder)
}

// encoderSettings has the properties that all pictures of a stream have in common.
type encoderSettings struct {
	encoderFormat
	stream           avcodec.Parameters
	density          int // The number of pixels in an inch.
	method           compression
	isExact          bool // Do not write the version of the program.
	columns, rows    int  // The number of luma samples for a chroma sample.
	rowSize          int  // The number of bytes for a row of chroma samples, or of pixels.
	stripRows, count int  // The number of pixel rows in a strip, and the number of strips.
}

// newEncoder makes the encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func newEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	s := &encoderSettings{
		stream: *frames, density: o.Int("dpi", 72, 1, 1<<16), isExact: avcodec.ReadFlags(o).Has(avcodec.FlagBitExact) || o.Bool("bitexact", false), columns: 1, rows: 1,
		method: compression(o.NamedInt("compression_algo", int(compressionPackBits), int(compressionNone), int(compressionDeflate), map[string]int{
			"packbits": int(compressionPackBits), "raw": int(compressionNone), "lzw": int(compressionLZW), "deflate": int(compressionDeflate),
		})),
	}
	threads := picture.ReadThreads(o)
	if err := o.Err(); err != nil {
		return picture.Encoding{}, err
	}
	format, isKnown := encoderFormats[frames.PixelFormat]
	if !isKnown {
		return picture.Encoding{}, picture.Unsupported("pixel format")
	}
	switch s.method {
	case compressionNone, compressionPackBits, compressionLZW, compressionAdobeDeflate, compressionDeflate:
	default:
		return picture.Encoding{}, picture.Unsupported("compression method")
	}
	s.encoderFormat = format
	d := frames.PixelFormat.Descriptor()
	if s.meaning == photometricYUV {
		s.columns, s.rows = 1<<d.ChromaShiftX, 1<<d.ChromaShiftY
	}
	width, height, bits := frames.Width, frames.Height, d.BitsPerPixel()
	s.rowSize = (((width-1)/s.columns+1)*bits*s.columns*s.rows + 7) / 8
	s.stripRows = max(8192/(width*bits>>3+1), 1)
	if s.usesDeflate() || s.method == compressionLZW {
		s.stripRows = height
	}
	s.stripRows = ((s.stripRows-1)/s.rows + 1) * s.rows
	s.count = (height-1)/s.stripRows + 1
	return picture.Encoding{Parameters: s.stream, New: func() picture.Coder { return &encoder{encoderSettings: s} }, Threads: threads}, nil
}

// usesDeflate tells if the method is one of the two numbers for Deflate.
func (s *encoderSettings) usesDeflate() bool {
	return s.method == compressionDeflate || s.method == compressionAdobeDeflate
}

// encoder compresses pictures.
type encoder struct {
	*encoderSettings
	fileWriter
	rowMemory []byte
	strip     []byte
	lzw       lzw.Encoder
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	e.fileWriter = fileWriter{data: append(out.Data, 'I', 'I', 42, 0, 0, 0, 0, 0), tags: e.tags[:0]}
	var offsets, sizes []int
	for i := range e.count {
		start := len(e.data)
		e.writeStrip(f, i*e.stripRows)
		offsets, sizes = append(offsets, start), append(sizes, len(e.data)-start)
	}
	e.addTags(f, offsets, sizes)
	e.finish()
	out.Data, e.data = e.data, nil
	return nil
}

// writeStrip compresses the rows of a strip.
//
// Parameters:
//   - f: the frame.
//   - first: the number of the first row.
func (e *encoder) writeStrip(f *avutil.Frame, first int) {
	end := min(first+e.stripRows, e.stream.Height)
	if e.usesDeflate() {
		e.strip = e.strip[:0]
		for y := first; y < end; y += e.rows {
			e.strip = append(e.strip, e.row(f, y)...)
		}
		e.data = append(e.data, deflate.Compress(e.strip, deflate.Usual, 2*len(e.strip)+1<<16)...)
		return
	}
	if e.method == compressionLZW {
		e.lzw.Reset(true, e.strip)
	}
	for y := first; y < end; y += e.rows {
		switch row := e.row(f, y); e.method {
		case compressionLZW:
			e.lzw.Write(row)
		case compressionPackBits:
			e.data = appendPackBits(e.data, row)
		default:
			e.data = append(e.data, row...)
		}
	}
	if e.method == compressionLZW {
		e.strip = e.lzw.Finish()
		e.data = append(e.data, e.strip...)
	}
}

// row returns the bytes for a row of pixels. If there are chroma planes, it returns the bytes for a row of chroma samples: each group
// has the luma values and then its two chroma values. This is the opposite of [reader.unpackYUV].
//
// Parameters:
//   - f: the frame.
//   - y: the number of the first row.
func (e *encoder) row(f *avutil.Frame, y int) []byte {
	if e.meaning != photometricYUV {
		return picture.Row(f, 0, y)[:e.rowSize]
	}
	width, size := e.stream.Width, e.columns*e.rows+2
	e.rowMemory = resize(e.rowMemory, e.rowSize)
	for i := range e.rows {
		luma := picture.Row(f, 0, min(y+i, e.stream.Height-1))[:width]
		for group, at := 0, 0; at < width; group, at = group+size, at+e.columns {
			dst := e.rowMemory[group+i*e.columns:][:e.columns]
			for x := copy(dst, luma[at:]); x < len(dst); x++ { // Outside the picture, use the last value.
				dst[x] = luma[width-1]
			}
		}
	}
	u, v := picture.Row(f, 1, y/e.rows), picture.Row(f, 2, y/e.rows)
	for i := range len(e.rowMemory) / size {
		group := e.rowMemory[i*size:][:size]
		group[size-2], group[size-1] = u[i], v[i]
	}
	return e.rowMemory
}

// addTags writes the properties of the picture.
//
// Parameters:
//   - f: the frame.
//   - offsets, sizes: the positions and the sizes of the strips.
func (e *encoder) addTags(f *avutil.Frame, offsets, sizes []int) {
	var depths []int
	d := f.PixelFormat.Descriptor()
	for _, c := range d.Component[:d.Components] {
		depths = append(depths, c.Depth)
	}
	e.add(tagSubfile, exif.Long, 0)
	e.add(tagWidth, exif.Long, e.stream.Width)
	e.add(tagHeight, exif.Long, e.stream.Height)
	e.add(tagDepth, exif.Short, depths...)
	e.add(tagCompression, exif.Short, int(e.method))
	e.add(tagPhotometric, exif.Short, int(e.meaning))
	e.add(tagStripOffsets, exif.Long, offsets...)
	if m, found := avutil.FindFrameData[avcodec.FrameDisplayMatrix](f.SideData); found {
		if orientation := exif.OrientationOf(&m.DisplayMatrix); orientation != 0 {
			e.add(exif.Orientation, exif.Short, orientation)
		}
	}
	e.add(tagSamples, exif.Short, len(depths))
	e.add(tagRowsPerStrip, exif.Long, e.stripRows)
	e.add(tagStripSizes, exif.Long, sizes...)
	density := avutil.Rational{Num: e.density, Den: 1}
	e.add(tagResolutionX, exif.Rational, density.Num, density.Den)
	if aspect := e.stream.SampleAspect; aspect.Num > 0 && aspect.Den > 0 {
		density = density.Mul(aspect)
	}
	e.add(tagResolutionY, exif.Rational, density.Num, density.Den)
	e.add(tagResolutionUnit, exif.Short, 2) // Inches.
	if !e.isExact {
		e.addBytes(tagSoftware, exif.Text, []byte(avcodec.Version+"\x00"))
	}
	if e.meaning == photometricPalette {
		var values []int
		for shift := 16; shift >= 0; shift -= 8 {
			for _, c := range picture.Palette(f)[:256] {
				values = append(values, int(c>>shift&0xFF)*257)
			}
		}
		e.add(tagPalette, exif.Short, values...)
	}
	if e.hasAlpha {
		e.add(tagExtraSamples, exif.Short, 2) // The colors do not depend on the alpha value.
	}
	if e.meaning == photometricYUV {
		e.add(tagSubsampling, exif.Short, e.columns, e.rows)
		if e.stream.Color.Location == avutil.ChromaTopleft {
			e.add(tagPositioning, exif.Short, 2)
		}
		e.add(tagReference, exif.Rational, 15, 1, 235, 1, 128, 1, 240, 1, 128, 1, 240, 1) // From ITU-R BT.601.
	}
	if profile, found := avutil.FindFrameData[avcodec.FrameICCProfile](f.SideData); found && len(profile.Data) != 0 {
		e.addBytes(tagICCProfile, exif.Undefined, []byte(profile.Data))
	}
}

// fileWriter writes a file with one directory. The numbers have the little-endian order.
type fileWriter struct {
	data []byte
	tags []byte // The entries of the directory.
}

// add writes a tag with numbers.
//
// Parameters:
//   - tag: the number of the tag.
//   - kind: the type of the values.
//   - values: the numbers. For fractions, there are two numbers for each value.
func (w *fileWriter) add(tag int, kind exif.Type, values ...int) {
	var data []byte
	for _, v := range values {
		if kind == exif.Short {
			data = binary.LittleEndian.AppendUint16(data, uint16(v))
		} else {
			data = binary.LittleEndian.AppendUint32(data, uint32(v))
		}
	}
	w.addBytes(tag, kind, data)
}

// addBytes writes a tag.
//
// Parameters:
//   - tag, kind: refer to [fileWriter.add].
//   - data: the bytes of the values. If there are more than 4, they are not in the directory.
func (w *fileWriter) addBytes(tag int, kind exif.Type, data []byte) {
	count := len(data)
	switch kind {
	case exif.Short:
		count /= 2
	case exif.Long:
		count /= 4
	case exif.Rational:
		count /= 8
	}
	w.tags = binary.LittleEndian.AppendUint16(w.tags, uint16(tag))
	w.tags = binary.LittleEndian.AppendUint16(w.tags, uint16(kind))
	w.tags = binary.LittleEndian.AppendUint32(w.tags, uint32(count))
	if len(data) > 4 {
		if len(w.data)&1 != 0 {
			w.data = append(w.data, 0)
		}
		w.tags = binary.LittleEndian.AppendUint32(w.tags, uint32(len(w.data)))
		w.data = append(w.data, data...)
		return
	}
	var field [4]byte
	copy(field[:], data)
	w.tags = append(w.tags, field[:]...)
}

// finish writes the directory and its position.
func (w *fileWriter) finish() {
	const entrySize = 12
	binary.LittleEndian.PutUint32(w.data[4:], uint32(len(w.data)))
	w.data = binary.LittleEndian.AppendUint16(w.data, uint16(len(w.tags)/entrySize))
	w.data = append(append(w.data, w.tags...), 0, 0, 0, 0) // There is no other directory.
}

// appendPackBits compresses a row with PackBits. The result has groups of equal bytes and groups of different bytes.
//
// Parameters:
//   - dst: the function appends the result to this slice.
//   - row: the bytes.
func appendPackBits(dst, row []byte) []byte {
	const longest = 127
	for len(row) > 0 {
		limit, count := min(longest, len(row)), 1
		for count < limit && row[count] == row[0] {
			count++
		}
		if count > 1 {
			dst, row = append(dst, byte(1-count), row[0]), row[count:]
			continue
		}
		for ; count < limit; count++ {
			// Two equal bytes between different ones need less space in the same group.
			if row[count] == row[count-1] && (count+1 >= limit || row[count] == row[count+1]) {
				count--
				break
			}
		}
		dst, row = append(append(dst, byte(count-1)), row[:count]...), row[count:]
	}
	return dst
}
