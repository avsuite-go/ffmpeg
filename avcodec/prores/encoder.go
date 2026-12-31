// Apple ProRes encoders
// Copyright (c) 2011 Anatoliy Wasserman
// Copyright (c) 2012 Konstantin Shishkov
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

// Ported to Go from libavcodec/proresenc_anatoliy.c and libavcodec/proresenc_kostya_common.c in FFmpeg 9.1.

package prores

import (
	"encoding/binary"
	"errors"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// These are the profiles. The sequence is the same as for [tags].
const (
	proxy = iota
	light
	standard
	highQuality
	full
	fullExtreme
)

// tags has the names of the profiles in files.
var tags = [...]string{"apco", "apcs", "apcn", "apch", "ap4h", "ap4x"}

// These are the indexes of [matrices].
const (
	proxyMatrix = iota
	proxyChromaMatrix
	lightMatrix
	standardMatrix
	highQualityMatrix
	extremeMatrix
	flatMatrix // A decoder uses it if a file does not contain matrices.
)

// matrices has the quantizer matrices, with the values in the order of the rows.
var matrices = [...][64]uint8{
	proxyMatrix: {
		4, 7, 9, 11, 13, 14, 15, 63, 7, 7, 11, 12, 14, 15, 63, 63, 9, 11, 13, 14, 15, 63, 63, 63, 11, 11, 13, 14, 63, 63, 63, 63,
		11, 13, 14, 63, 63, 63, 63, 63, 13, 14, 63, 63, 63, 63, 63, 63, 13, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63,
	},
	proxyChromaMatrix: {
		4, 7, 9, 11, 13, 14, 63, 63, 7, 7, 11, 12, 14, 63, 63, 63, 9, 11, 13, 14, 63, 63, 63, 63, 11, 11, 13, 14, 63, 63, 63, 63,
		11, 13, 14, 63, 63, 63, 63, 63, 13, 14, 63, 63, 63, 63, 63, 63, 13, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63, 63,
	},
	lightMatrix: {
		4, 5, 6, 7, 9, 11, 13, 15, 5, 5, 7, 8, 11, 13, 15, 17, 6, 7, 9, 11, 13, 15, 15, 17, 7, 7, 9, 11, 13, 15, 17, 19,
		7, 9, 11, 13, 14, 16, 19, 23, 9, 11, 13, 14, 16, 19, 23, 29, 9, 11, 13, 15, 17, 21, 28, 35, 11, 13, 16, 17, 21, 28, 35, 41,
	},
	standardMatrix: {
		4, 4, 5, 5, 6, 7, 7, 9, 4, 4, 5, 6, 7, 7, 9, 9, 5, 5, 6, 7, 7, 9, 9, 10, 5, 5, 6, 7, 7, 9, 9, 10,
		5, 6, 7, 7, 8, 9, 10, 12, 6, 7, 7, 8, 9, 10, 12, 15, 6, 7, 7, 9, 10, 11, 14, 17, 7, 7, 9, 10, 11, 14, 17, 21,
	},
	highQualityMatrix: {
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 5,
		4, 4, 4, 4, 4, 4, 5, 5, 4, 4, 4, 4, 4, 5, 5, 6, 4, 4, 4, 4, 5, 5, 6, 7, 4, 4, 4, 4, 5, 6, 7, 7,
	},
	extremeMatrix: {
		2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 3,
		2, 2, 2, 2, 2, 2, 3, 3, 2, 2, 2, 2, 2, 3, 3, 3, 2, 2, 2, 2, 3, 3, 3, 4, 2, 2, 2, 2, 3, 3, 4, 4,
	},
	flatMatrix: {
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
		4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4, 4,
	},
}

// support has the formats of the frames for the encoders.
var support = avcodec.VideoSupport{
	PixelFormats: []avutil.PixelFormat{avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE, avutil.PixelFormatYUVA444P10LE},
	Ranges:       []avutil.ColorRange{avutil.RangeLimited},
}

// settings contains the properties that all pictures of a stream have in common.
type settings struct {
	stream        avcodec.Parameters
	vendor        string
	fields        int // The number of pictures in a frame: 1, or 2 for interlaced video.
	columns       int // The number of macroblocks in a row.
	sliceSize     int // The usual number of macroblocks in a slice.
	hasFullChroma bool
	alpha         alphaScale // The scale of the alpha plane. The number of bits is zero if there is no plane.
	order         *[64]uint8
	matrices      [2]int // The indexes of the matrices for luma and chroma.

	// quantizers has the divisors for luma and chroma, for each quantizer.
	quantizers [2][largestQuantizer + 1]divisors
}

// newSettings makes the settings. The caller sets the profile and the matrices.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
//   - vendor: the usual value of the option "vendor".
func newSettings(frames *avcodec.Parameters, o *avutil.Options, vendor string) (*settings, error) {
	const largestSize = 65535 // The header has 16 bits for each number.
	s := &settings{
		stream: *frames, vendor: o.String("vendor", vendor), fields: 1, columns: (frames.Width + 15) / 16, sliceSize: mostMacroblocks,
		hasFullChroma: frames.PixelFormat != avutil.PixelFormatYUV422P10LE, order: &progressiveOrder,
	}
	if avcodec.ReadFlags(o).Has(avcodec.FlagFieldTransform) {
		s.fields, s.order = 2, &interlacedOrder
	}
	if len(s.vendor) != 4 {
		return nil, errors.New("the option vendor must have four bytes")
	}
	if frames.Width > largestSize || frames.Height > largestSize {
		return nil, picture.Unsupported("size of the pictures")
	}
	s.stream.BitsPerRawSample = 10
	return s, nil
}

// setProfile sets the profile and the matrices.
//
// Parameters:
//   - profile: the profile.
//   - luma, chroma: the indexes of the matrices.
func (s *settings) setProfile(profile, luma, chroma int) {
	s.stream.Profile = avcodec.KnownGrade(profile)
	s.stream.Tag = binary.LittleEndian.Uint32([]byte(tags[profile]))
	s.matrices = [2]int{luma, chroma}
	for i, matrix := range s.matrices {
		for q := range s.quantizers[i] {
			s.quantizers[i][q] = newDivisors(&matrices[matrix], s.order, max(q, 1))
		}
	}
}

// hasAlpha tells if the pixel format has an alpha plane.
func (s *settings) hasAlpha() bool { return s.stream.PixelFormat == avutil.PixelFormatYUVA444P10LE }

// planes returns the number of planes in the file.
func (s *settings) planes() int {
	if s.alpha.bits != 0 {
		return 4
	}
	return 3
}

// slicesInRow returns the number of slices in a row of macroblocks.
func (s *settings) slicesInRow() int {
	return s.columns/s.sliceSize + bits.OnesCount(uint(s.columns%s.sliceSize))
}

// nextSlice returns the number of macroblocks in a slice.
//
// Parameters:
//   - x: the position of the slice, in macroblocks.
func (s *settings) nextSlice(x int) int {
	return min(s.sliceSize, 1<<(bits.Len(uint(s.columns-x))-1))
}

// rows returns the number of rows of macroblocks in a field.
func (s *settings) rows() int { return (s.stream.Height + 16*s.fields - 1) / (16 * s.fields) }

// field is one of the pictures in a frame.
type field struct {
	planes  [4][]uint16
	strides [4]int
	height  int
}

// newField returns the field that has the pixels for a row of macroblocks, or the complete frame.
//
// Parameters:
//   - f: the frame.
//   - fields: the number of fields, 1 or 2.
//   - line: the first line of the field.
//   - y: the number of the row.
func newField(f *avutil.Frame, fields, line, y int) (p field) {
	if y*16*fields+line >= f.Height {
		line = 0 // The first field has one more line than the second field. This row has only that line.
	}
	p.height = (f.Height - line + fields - 1) / fields
	for i, data := range f.Data {
		if i < len(p.planes) && data != nil {
			p.planes[i], p.strides[i] = avutil.View[uint16](data[line*f.Linesize[i]:]), f.Linesize[i]/2*fields
		}
	}
	return p
}

// colors has the color properties in the header of a picture.
type colors struct{ primaries, transfer, matrix uint8 }

// method is the part of an encoder that selects the quantizers of the slices.
type method interface {
	// begin prepares the encoder for a frame. It returns whether the first field has the first line, and the colors for the
	// header.
	//
	// Parameters:
	//   - f: the frame.
	begin(f *avutil.Frame) (isTopFirst bool, c colors)

	// beginField prepares the encoder for a field.
	beginField()

	// encodeRow writes the slices of a row of macroblocks.
	//
	// Parameters:
	//   - f: the field.
	//   - y: the number of the row in the field.
	encodeRow(f *field, y int)
}

// writer has the parts that the encoders have in common. An encoder embeds it and implements [method].
type writer struct {
	*settings
	frame      *avutil.Frame
	bits       bitio.Writer
	sizes      int       // The position of the size of the next slice.
	sliceStart int       // The position of the current slice.
	levels     quantized // Memory for the current plane.
}

// add writes numbers to the header.
//
// Parameters:
//   - numbers: the bytes.
func (w *writer) add(numbers ...byte) { w.bits.Append(numbers) }

// position returns the number of bytes in the packet.
func (w *writer) position() int { return len(w.bits.Bytes()) }

// encode compresses a frame.
//
// Parameters:
//   - m: selects the quantizers. It writes the slices with this writer.
//   - f: the frame.
//   - out: receives the packet.
func (w *writer) encode(m method, f *avutil.Frame, out *picture.Output) {
	w.frame, w.bits = f, bitio.NewWriter(out.Data)
	isTopFirst, c := m.begin(f)
	w.writeHeader(isTopFirst, c)
	for i := range w.fields {
		line := i
		if w.fields == 2 && !isTopFirst {
			line = 1 - i
		}
		w.encodeField(m, line)
	}
	out.Data = w.bits.Bytes()
	binary.BigEndian.PutUint32(out.Data, uint32(len(out.Data)))
	w.frame = nil
}

// writeHeader writes the header of a frame.
//
// Parameters:
//   - isTopFirst: whether the first field has the first line.
//   - c: the colors.
func (w *writer) writeHeader(isTopFirst bool, c colors) {
	const (
		boxHeader = 8
		halfWide  = 0x80 // The chroma planes have half of the width.
		fullWide  = 0xC0
		allFlags  = 3 // The header contains both matrices.
	)
	version, flags := uint16(0), byte(halfWide)
	if w.hasFullChroma {
		version, flags = 1, fullWide
	}
	if w.fields == 2 {
		if isTopFirst {
			flags |= byte(topFirst) << 2
		} else {
			flags |= byte(bottomFirst) << 2
		}
	}
	w.add(0, 0, 0, 0, 'i', 'c', 'p', 'f', 0, 0)
	for _, v := range [...]uint16{version, binary.BigEndian.Uint16([]byte(w.vendor)), binary.BigEndian.Uint16([]byte(w.vendor[2:])),
		uint16(w.frame.Width), uint16(w.frame.Height)} {
		w.bits.Bits(16, uint32(v))
	}
	w.add(flags, 0, c.primaries, c.transfer, c.matrix, byte(w.alpha.bits>>3), 0)
	if w.matrices[0] == flatMatrix {
		w.add(0)
	} else {
		w.add(allFlags)
		for _, matrix := range w.matrices {
			w.bits.Append(matrices[matrix][:])
		}
	}
	data := w.bits.Bytes()
	binary.BigEndian.PutUint16(data[boxHeader:], uint16(len(data)-boxHeader))
}

// encodeField writes one picture: a header, the sizes of the slices, and the slices.
//
// Parameters:
//   - m: selects the quantizers.
//   - line: the first line of the field.
func (w *writer) encodeField(m method, line int) {
	const headerSize = 8
	rows, start := w.rows(), w.position()
	count := rows * w.slicesInRow()
	w.add(headerSize<<3, 0, 0, 0, 0, byte(count>>8), byte(count), byte(bits.Len(uint(w.sliceSize))-1)<<4)
	w.sizes = start + headerSize
	for range count {
		w.bits.Bits(16, 0)
	}
	m.beginField()
	for y := range rows {
		f := newField(w.frame, w.fields, line, y)
		m.encodeRow(&f, y)
	}
	data := w.bits.Bytes()
	binary.BigEndian.PutUint32(data[start+1:], uint32(len(data)-start))
}

// rawSlice contains the coefficients and the alpha samples of a slice.
type rawSlice struct {
	x, count int // The position and the size in macroblocks.
	planes   [3]coefficients
	alpha    []uint16
}

// load reads the pixels of a slice and transforms them.
//
// Parameters:
//   - s: gets the coefficients. The caller sets the position and the size.
//   - f: the field.
//   - y: the number of the row of macroblocks.
func (w *writer) load(s *rawSlice, f *field, y int) {
	for i := range s.planes {
		p := &s.planes[i]
		if i == 0 || w.hasFullChroma {
			p.load(f, i, w.frame.Width, s.x*16, y*16, s.count, i == 0, w.order)
		} else {
			p.loadNarrow(f, i, w.frame.Width/2, s.x*8, y*16, s.count, w.order)
		}
	}
	if w.alpha.bits != 0 {
		s.alpha = w.alpha.load(s.alpha, f, w.frame.Width, s.x*16, y*16, s.count*16)
	}
}

// writeColor starts a slice and writes the color planes. The caller must call endSlice after it.
//
// Parameters:
//   - s: the contents.
//   - q: the quantizer.
//
// It returns the number of bytes in the color planes.
func (w *writer) writeColor(s *rawSlice, q int) (size int) {
	w.sliceStart = w.position()
	planes := w.planes()
	w.add(byte(2*planes<<3), byte(q))
	for range planes - 1 {
		w.bits.Bits(16, 0)
	}
	start := w.position()
	last := start
	for i := range s.planes {
		d := &w.quantizers[min(i, 1)][q]
		quantizeLevels.Best(&w.levels, &s.planes[i], d)
		writePlane(&w.bits, &s.planes[i], &w.levels, d.first())
		data := w.bits.Bytes()
		if i < planes-1 { // The decoder calculates the size of the last plane.
			binary.BigEndian.PutUint16(data[w.sliceStart+2+2*i:], uint16(len(data)-last))
		}
		last = len(data)
	}
	return last - start
}

// endSlice writes the alpha plane, and also the size of the slice to the table at the start of the picture.
//
// Parameters:
//   - s: the contents.
func (w *writer) endSlice(s *rawSlice) {
	if w.alpha.bits != 0 {
		w.alpha.write(&w.bits, s.alpha)
	}
	data := w.bits.Bytes()
	binary.BigEndian.PutUint16(data[w.sizes:], uint16(len(data)-w.sliceStart))
	w.sizes += 2
}

// alphaScale tells how a file contains the alpha plane.
type alphaScale struct {
	bits        int  // The number of bits of a sample in the file: 0, 8 or 16.
	left, right uint // A sample of the file has all bits of the sample in the frame, moved by these numbers of bits.
	padding     uint // An additional shift for the samples to the right of the picture.
}

// load reads the alpha samples of a slice. If a part of the slice is outside of the picture, it repeats the last samples.
//
// Parameters:
//   - dst: memory for the samples.
//   - f: the field.
//   - width: the width of the picture.
//   - x, y: the position of the slice.
//   - count: the width of the slice.
//
// It returns the samples, without a gap between the rows.
func (a alphaScale) load(dst []uint16, f *field, width, x, y, count int) []uint16 {
	const plane, rows = 3, 16
	dst = dst[:0]
	inside := min(width-x, count)
	for row := range rows {
		if y+row >= f.height {
			dst = append(dst, dst[len(dst)-count:]...)
			continue
		}
		for _, v := range f.planes[plane][(y+row)*f.strides[plane]+x:][:inside] {
			dst = append(dst, v<<a.left|v>>a.right)
		}
		last := dst[len(dst)-1] << a.padding
		for range count - inside {
			dst = append(dst, last)
		}
	}
	return dst
}

// write writes the alpha samples of a slice: the difference of each sample that is not equal to the one before it, and the
// number of equal samples.
//
// Parameters:
//   - w: gets the bits.
//   - samples: the samples.
func (a alphaScale) write(w *bitio.Writer, samples []uint16) {
	previous, run := uint16(1<<a.bits-1), 0
	writeRun := func() {
		switch {
		case run == 0:
			w.Bits(1, 1)
		case run < 16:
			w.Bits(5, uint32(run))
		default:
			w.Bits(16, uint32(run))
		}
	}
	for i, v := range samples {
		if v == previous && i > 0 {
			run++
			continue
		}
		if i > 0 {
			writeRun()
		}
		if n, size, isSmall := a.difference(v, previous); isSmall {
			sign := uint32(n) >> 31
			w.Bits(size, uint32(max(n, -n)-1)<<1|sign)
		} else {
			w.Bits(size, 1<<a.bits|uint32(n))
		}
		previous, run = v, 0
	}
	writeRun()
}

// difference returns the difference between two samples and the size of its code.
//
// Parameters:
//   - v, previous: the samples.
//
// If the difference is small, its code has one zero, the absolute value and the sign. If not, the code has all bits.
func (a alphaScale) difference(v, previous uint16) (n int32, size int, isSmall bool) {
	smallSize := 7
	if a.bits == 8 {
		smallSize = 4
	}
	limit, all := int32(1)<<(smallSize-1), int32(1)<<a.bits
	n = (int32(v) - int32(previous)) & (all - 1)
	if n >= all-limit {
		n -= all
	}
	if n == 0 || n > limit || n < -limit {
		return n & (all - 1), a.bits + 1, false
	}
	return n, smallSize + 1, true
}
