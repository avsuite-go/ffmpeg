// VC-3 (DNxHD and DNxHR) encoder
// Copyright (c) 2007 Baptiste Coudurier <baptiste dot coudurier at smartjog dot com>
// Copyright (c) 2011 MirriAd Ltd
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

// Ported to Go from libavcodec/dnxhdenc.c and libavcodec/dnxhddata.c in FFmpeg 9.1.

package dnxhd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "dnxhd", LongName: "VC3/DNxHD",
		Options: []string{"nitris_compat", "ibias", "profile", "flags", "strict", "qmax", "mbd", "dct", "threads"},
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatYUV422P, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV444P10LE, avutil.PixelFormatGBRP10LE,
		},
		Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openEncoder)
}

// profile is a family of formats. DNxHR is for all sizes, and DNxHD is only for some sizes and bit rates.
type profile int

const (
	hd profile = iota
	lowBandwidth
	standardQuality
	highQuality
	highQualityDeep
	fullChroma
)

// profileNames has the names of the profiles in the options.
var profileNames = map[string]profile{
	"dnxhd": hd, "dnxhr_lb": lowBandwidth, "dnxhr_sq": standardQuality, "dnxhr_hq": highQuality, "dnxhr_hqx": highQualityDeep,
	"dnxhr_444": fullChroma,
}

// profileIDs has the compression ID for each profile of DNxHR.
var profileIDs = [...]uint32{lowBandwidth: 1274, standardQuality: 1273, highQuality: 1272, highQualityDeep: 1271, fullChroma: 1270}

// macroblockSizes has the number of bytes for 255 macroblocks, for each profile of DNxHR.
var macroblockSizes = [...]int{lowBandwidth: 5888, standardQuality: 18944, highQuality: 28672, highQualityDeep: 28672, fullChroma: 57344}

// bitRates is a list of the possible bit rates for a format.
type bitRates struct {
	id             uint32
	isInterlaced   bool
	isExperimental bool // The format has macroblocks that contain rows of two fields.
	rates          []int64
}

// formatRates has the bit rates of the DNxHD formats, in millions of bits per second.
var formatRates = []bitRates{
	{1235, false, false, []int64{175, 185, 365, 440}}, {1237, false, false, []int64{115, 120, 145, 240, 290}},
	{1238, false, false, []int64{175, 185, 220, 365, 440}}, {1241, true, false, []int64{185, 220}}, {1242, true, false, []int64{120, 145}},
	{1243, true, false, []int64{185, 220}}, {1244, true, false, []int64{120, 145}}, {1250, false, false, []int64{90, 180, 220}},
	{1251, false, false, []int64{90, 110, 180, 220}}, {1252, false, false, []int64{60, 75, 120, 145}},
	{1253, false, false, []int64{36, 45, 75, 90}}, {1258, false, false, []int64{42, 60, 75, 115}},
	{1259, false, false, []int64{63, 84, 100, 110}}, {1260, true, true, []int64{80, 90, 100, 110}},
}

// findFormat returns the compression ID for a DNxHD stream.
//
// Parameters:
//   - frames: the format of the frames.
//   - depth: the number of bits of a sample.
//   - bitRate: the bit rate.
//   - isInterlaced: whether the frames have two fields.
//   - compliance: how strictly the encoder obeys the standard.
func findFormat(frames *avcodec.Parameters, depth int, bitRate int64, isInterlaced bool, compliance avutil.Compliance) (uint32, error) {
	const million = 1000000
	var possible []string
	for _, r := range formatRates {
		f := formats[r.id]
		if f.width != frames.Width || f.height != frames.Height || f.depth != depth || r.isInterlaced != isInterlaced ||
			r.isExperimental && compliance > avutil.ComplianceExperimental {
			continue
		}
		if slices.Contains(r.rates, bitRate/million) {
			return r.id, nil
		}
		for _, rate := range r.rates {
			possible = append(possible, fmt.Sprint(rate, "M"))
		}
	}
	if possible == nil {
		return 0, errors.New("DNxHD does not have a format for this size, scan and number of bits. DNxHR has more formats: use the option profile")
	}
	return 0, fmt.Errorf("the option b must be one of these bit rates: %s", strings.Join(possible, ", "))
}

// encoderSettings contains the properties that all pictures of a stream have in common.
type encoderSettings struct {
	*format
	id            uint32
	stream        avcodec.Parameters
	threads       picture.Threads
	fields        int  // The number of coding units in a packet: 1, or 2 for interlaced video.
	hasEdges      bool // The macroblocks at the edges can be partially outside of the picture.
	hasFullChroma bool
	isOptimal     bool // The rate control uses the errors of all quantizers.
	blockCount    int  // The number of blocks in a macroblock.
	columns, rows int  // The size of a field in macroblocks.
	unitSize      int  // The number of bytes in a coding unit.
	start         int  // The position of the first row.
	bits          int  // The number of bits for the rows.
	mostQuantizer int  // The largest quantizer plus one.
	codes         *encoderCodes
	factors       [][2]factors // The factors for luma and chroma, for each quantizer.
	scale         uint16       // Refer to [quantizeAll].
}

// openEncoder makes an encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const (
		usualRate, usualQuantizers   = 200000, 1024
		leastWidth, leastHeight      = 256, 120
		usualStart, usualRows, index = 0x280, 68, 0x170
		endSize, nitrisPadding       = 4, 1600
		largestSize                  = 65535
	)
	s := &encoderSettings{stream: *frames, threads: picture.ReadThreads(o), fields: 1, blockCount: 8}
	depth := 10
	if frames.PixelFormat == avutil.PixelFormatYUV422P {
		depth = 8
	}
	// FFmpeg uses the option "ibias" only in assembly code for some transforms.
	o.Int("ibias", 0, math.MinInt32, math.MaxInt32)
	if name := o.String("dct", "auto"); name != "auto" && name != "int" {
		o.Warnings = append(o.Warnings, fmt.Sprintf("the transform -dct %s is not available. The encoder uses the usual transform", name))
	}
	s.isOptimal = o.NamedInt("mbd", 0, 0, 2, map[string]int{"simple": 0, "bits": 1, "rd": 2}) == 2
	s.mostQuantizer = o.Int("qmax", usualQuantizers, -1, usualQuantizers)
	if o.Bool("nitris_compat", false) {
		s.bits -= 8 * nitrisPadding
	}
	flags, compliance := avcodec.ReadFlags(o), o.Compliance()
	p := avutil.Choice(o, "profile", hd, profileNames)
	bitRate := int64(o.Int("b", usualRate, 0, math.MaxInt64))
	if o.Err() != nil {
		return picture.Encoding{}, o.Err()
	}

	if s.mostQuantizer < 2 {
		return picture.Encoding{}, errors.New("the option qmax must be 2 or more")
	}
	if p < hd || p > fullChroma {
		return picture.Encoding{}, errors.New("the option profile must be a number from 0 to 5")
	}
	s.hasFullChroma = frames.PixelFormat != avutil.PixelFormatYUV422P && frames.PixelFormat != avutil.PixelFormatYUV422P10LE
	if s.hasFullChroma != (p == fullChroma) || p == highQualityDeep && depth != 10 || p >= lowBandwidth && p <= highQuality && depth != 8 {
		return picture.Encoding{}, errors.New("this profile is not possible with the pixel format")
	}
	if flags.Has(avcodec.FlagFieldTransform) {
		s.fields = 2
	}
	if p != hd {
		s.id = profileIDs[p]
	} else if id, err := findFormat(frames, depth, bitRate, s.fields == 2, compliance); err != nil {
		return picture.Encoding{}, err
	} else {
		s.id = id
	}
	if frames.Width < leastWidth || frames.Height < leastHeight || max(frames.Width, frames.Height) > largestSize {
		return picture.Encoding{}, errors.New("the size must be 256x120 or more")
	}
	if s.fields == 2 && p != hd {
		return picture.Encoding{}, errors.New("interlaced video is not possible with DNxHR")
	}

	s.format = formats[s.id]
	s.stream.Profile, s.stream.BitsPerRawSample = avcodec.KnownGrade(int(p)), depth
	s.columns, s.rows = (frames.Width+15)/16, (frames.Height+15)/16/s.fields
	if s.unitSize = s.size; p != hd {
		const page, least = 4096, 8192
		s.stream.Tag = binary.LittleEndian.Uint32([]byte("AVdh"))
		s.hasEdges = true
		s.unitSize = max((s.rows*s.columns*macroblockSizes[p]/255+page/2)/page*page, least)
	}
	if s.start = usualStart; s.rows > usualRows {
		s.start = index + 4*s.rows
	}
	s.bits += 8 * (s.unitSize - s.start - endSize)

	if s.hasFullChroma {
		s.blockCount = 12
	}
	s.codes = newEncoderCodes(s.format, depth)
	s.setFactors(depth, p >= highQualityDeep)
	return picture.Encoding{Parameters: s.stream, New: func() picture.Coder { return newEncoder(s) }}, nil
}

// sampleBits returns the number of bits of a sample.
func (s *encoderSettings) sampleBits() int { return s.stream.BitsPerRawSample }

// plane returns the plane of a block.
//
// Parameters:
//   - i: the number of the block in the macroblock.
func (s *encoderSettings) plane(i int) int {
	if s.hasFullChroma {
		return i / 2 % 3
	}
	return int([8]uint8{0, 0, 1, 2, 0, 0, 1, 2}[i])
}

// encoder compresses pictures. It keeps the quantizer for the start of the next search.
type encoder struct {
	*encoderSettings
	control

	// These are the properties of the current field.
	planes       [3][]byte
	strides      [3]int
	height       int
	coefficients []blocks.Block // The coefficients of all blocks, in the order of the scan.
	pixels       []blocks.Block // The pixels of all blocks. Only the optimal rate control needs them.
	writers      []bitio.Writer // The rows.
}

// newEncoder makes an encoder.
//
// Parameters:
//   - s: the settings.
func newEncoder(s *encoderSettings) *encoder {
	e := &encoder{encoderSettings: s, control: newControl(s)}
	e.coefficients = make([]blocks.Block, s.columns*s.rows*s.blockCount)
	if s.isOptimal {
		e.pixels = make([]blocks.Block, len(e.coefficients))
	}
	e.writers = make([]bitio.Writer, s.rows)
	return e
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	line := 0
	if f.Interlaced && !f.TopFieldFirst && e.fields == 2 {
		line = 1
	}
	out.Data = append(out.Data, make([]byte, e.unitSize*e.fields)...)
	for i := range e.fields {
		e.height = f.Height / e.fields
		for p := range e.planes {
			e.planes[p], e.strides[p] = f.Data[p][line*f.Linesize[p]:], f.Linesize[p]*e.fields
		}
		if err := e.encodeField(out.Data[i*e.unitSize:][:e.unitSize], line); err != nil {
			return err
		}
		line = 1 - line
	}
	stats := avcodec.QualityStats{Lambda: e.quantizer * qpToLambda, Picture: avutil.PictureI}
	out.SideData.Set(avcodec.SideQualityStats, stats.Pack())
	return nil
}

// encodeField writes a coding unit: a complete picture or a field.
//
// Parameters:
//   - data: gets the bytes. All of them are zero.
//   - line: the first line of the field.
func (e *encoder) encodeField(data []byte, line int) error {
	const index, end = 0x170, 0x600DC0DE
	e.threads.Each(e.rows, e.loadRow)
	if err := e.selectQuantizers(e); err != nil {
		return err
	}
	e.writeHeader(data, line)
	e.threads.Each(e.rows, e.encodeRow)
	position := 0
	for y := range e.rows {
		binary.BigEndian.PutUint32(data[index+4*y:], uint32(position))
		size := e.rowSize(y)
		copy(data[e.start+position:][:size], e.writers[y].Bytes())
		position += size
	}
	binary.BigEndian.PutUint32(data[len(data)-4:], end)
	return nil
}

// writeHeader writes the header of a coding unit.
//
// Parameters:
//   - data: gets the bytes. All of them are zero.
//   - line: the first line of the field.
func (e *encoder) writeHeader(data []byte, line int) {
	big := binary.BigEndian
	big.PutUint16(data[2:], uint16(e.start))
	data[4], data[5], data[6], data[7] = 1, 1, 0x80, 0xA0
	if e.id >= 1270 {
		data[4] = 3
	}
	data[0x22], data[0x2c] = 0x88, 0x80
	if e.fields == 2 {
		data[5], data[0x22], data[0x2c] = byte(line+2), 0x8C, 0
	}
	big.PutUint16(data[0x18:], uint16(e.height))
	big.PutUint16(data[0x1a:], uint16(e.stream.Width))
	big.PutUint16(data[0x1d:], uint16(e.height))
	if data[0x21] = 0x38; e.sampleBits() == 10 {
		data[0x21] = 0x58
	}
	big.PutUint32(data[0x28:], e.id)
	if e.hasFullChroma {
		data[0x2c] |= 0x40
	}
	if e.hasColorTransform() {
		data[0x2c] |= 1
	}
	data[0x5f], data[0x167], data[0x16f] = 1, 2, 0x10
	big.PutUint16(data[0x16a:], uint16(e.rows*4+4))
	big.PutUint16(data[0x16c:], uint16(e.rows))
}

// hasColorTransform tells if a macroblock with complete chroma planes does not contain RGB colors.
func (s *encoderSettings) hasColorTransform() bool {
	return s.stream.PixelFormat == avutil.PixelFormatYUV444P10LE
}

// macroblock returns the blocks of a macroblock.
//
// Parameters:
//   - list: the blocks of the picture.
//   - x, y: the position of the macroblock.
func (e *encoder) macroblock(list []blocks.Block, x, y int) []blocks.Block {
	return list[(y*e.columns+x)*e.blockCount:][:e.blockCount]
}

// loadRow transforms the pixels of a row of macroblocks.
//
// Parameters:
//   - y: the number of the row.
func (e *encoder) loadRow(y int) {
	var b blocks.Block
	for x := range e.columns {
		for i := range e.blockCount {
			e.load(&b, x, y, i)
			if e.isOptimal {
				e.macroblock(e.pixels, x, y)[i] = b
			}
			if e.sampleBits() == 8 {
				blocks.Forward.Best(&b)
				b[0] = (b[0] + 4) >> 3
			} else {
				blocks.ForwardDeep.Best(&b)
				b[0] = (b[0] + 2) >> 2
			}
			to := &e.macroblock(e.coefficients, x, y)[i]
			for n, at := range blocks.Zigzag {
				to[n] = b[at&63]
			}
		}
	}
}

// load reads the pixels of a block.
//
// Parameters:
//   - b: gets the pixels.
//   - x, y: the position of the macroblock.
//   - i: the number of the block in the macroblock.
func (e *encoder) load(b *blocks.Block, x, y, i int) {
	const size, fullHeight = 8, 1080
	plane := e.plane(i)
	width, isLower := e.stream.Width, i >= e.blockCount/2
	x, y = x*2*size, y*2*size
	if !e.hasFullChroma && plane != 0 {
		width, x = (width+1)/2, x/2
	} else if i&1 != 0 {
		x += size
	}
	if isLower {
		y += size
	}
	height, isLast := e.height, isLower && y+size >= e.rows*2*size
	switch {
	case isLast && e.stream.Height == fullHeight && !e.hasFullChroma && e.fields == 1:
		clear(b[:]) // The format has 8 additional rows, and FFmpeg does not use the rows of the picture there.
		return
	case isLast && e.stream.Height == fullHeight && !e.hasFullChroma:
		e.read(b, plane, width, height, x, y, 4)
		for row := range 4 { // A field has 4 additional rows. They are a reflection of the last rows.
			copy(b[(7-row)*size:][:size], b[row*size:])
		}
		return
	}
	e.read(b, plane, width, height, x, y, size)
}

// read reads some rows of a block. If a part of the block is outside of the plane, it repeats the last pixels.
//
// Parameters:
//   - b: gets the pixels.
//   - plane: the number of the plane.
//   - width, height: the size of the plane.
//   - x, y: the position of the block.
//   - rows: the number of rows.
func (e *encoder) read(b *blocks.Block, plane, width, height, x, y, rows int) {
	const size, mask = 8, 1<<10 - 1
	data, stride := e.planes[plane], e.strides[plane]
	isInside := x+size <= width && y+rows <= height
	if e.sampleBits() == 8 {
		if isInside && rows == size {
			blocks.Read.Best(b, data[y*stride+x:], stride)
			return
		}
		for i := range b[:rows*size] {
			b[i] = int16(data[min(y+i/size, height-1)*stride+min(x+i%size, width-1)])
		}
		return
	}
	samples := avutil.View[uint16](data)
	stride /= 2
	if isInside {
		for row := range rows {
			for column, v := range samples[(y+row)*stride+x:][:size] {
				b[row*size+column] = int16(v & mask)
			}
		}
		return
	}
	for i := range b[:rows*size] {
		b[i] = int16(samples[min(y+i/size, height-1)*stride+min(x+i%size, width-1)] & mask)
	}
}

// encodeRow writes a row of macroblocks.
//
// Parameters:
//   - y: the number of the row.
func (e *encoder) encodeRow(y int) {
	w := &e.writers[y]
	w.Truncate(0)
	means := e.firstMeans()
	var levels quantized
	for x := range e.columns {
		q := int(e.choices[y*e.columns+x].quantizer)
		w.Bits(11, uint32(q))
		w.Flag(e.hasColorTransform())
		for i := range e.blockCount {
			b, plane := &e.macroblock(e.coefficients, x, y)[i], e.plane(i)
			mean := int(b[0])
			e.codes.writeMean(w, mean-means[plane])
			means[plane] = mean
			quantizeLevels.Best(&levels, b, &e.factors[q][min(plane, 1)], e.scale)
			e.codes.write(w, b, &levels)
		}
	}
}

// firstMeans returns the values that the encoder subtracts from the first coefficients at the start of a row.
func (s *encoderSettings) firstMeans() [3]int {
	mean := 4 << s.sampleBits()
	return [3]int{mean, mean, mean}
}
