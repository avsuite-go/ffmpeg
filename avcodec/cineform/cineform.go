// GoPro CineForm HD video decoder
// Copyright (c) 2015-2016 Kieran Kunhya <kieran@kunhya.com>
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

// Ported to Go from libavcodec/cfhd.c in FFmpeg 9.1.

// Package cineform has the decoder and the encoder for GoPro CineForm HD.
package cineform

import (
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// The tags with a function. A stream has pairs of a tag and a value. If a tag is negative, a decoder can ignore it.
const (
	tagSampleType     = 1
	tagIndexTable     = 2
	tagMarker         = 4
	tagTransformType  = 10
	tagChannelCount   = 12
	tagBandCount      = 14
	tagFrameType      = 19
	tagWidth          = 20
	tagHeight         = 21
	tagFrameIndex     = 23
	tagLowWidth       = 27
	tagLowHeight      = 28
	tagHighWidth      = 41
	tagHighHeight     = 42
	tagBandInStep     = 48
	tagBandWidth      = 49
	tagBandHeight     = 50
	tagBand           = 51
	tagBandEncoding   = 52
	tagQuantizer      = 53
	tagBandHeader     = 55
	tagChannel        = 62
	tagSampleFlags    = 68
	tagPrecision      = 70
	tagInputFormat    = 71
	tagBandCoding     = 72
	tagPeakLevel      = -74
	tagPeakOffsetLow  = -75
	tagPeakOffsetHigh = -76
	tagSecondPass     = 82
	tagFormat         = 84
	tagDisplayHeight  = -85
	tagChunks         = 0x4000 // The first of the tags for data that the decoder does not use.
	tagPeakChunk      = 0x4001
	lastChunk         = 0x40FF
)

const (
	markerCoefficients = 0x0F0F // The value of the marker before the coefficients of the first band.

	// The types of the transform.
	unknownTransform = -1
	oneTransform     = 0
	groupTransform   = 2

	secondSample = 1   // The type of a packet that shows the second picture of a group.
	noBand       = 255 // The number of a band that the decoder ignores.
	lossless     = 5   // The coefficients are not quantized.
)

// books has the two sets of codes for coefficients. A symbol has the number of coefficients in the high bits, and the level in the low
// 16 bits. Its number is not positive at the end of a band.
var books = sync.OnceValue(func() *[2]*bitio.VLC {
	var books [2]*bitio.VLC
	for i, runs := range [][]run{smallRuns[:], largeRuns[:]} {
		var lengths []int8
		var symbols []int32
		add := func(r run, extra int8, level int32) {
			lengths = append(lengths, r.length+extra)
			symbols = append(symbols, r.count<<16|int32(uint16(level)))
		}
		for _, r := range runs {
			if r.level == 0 || r.count == 0 {
				add(r, 0, r.level)
				continue
			}
			add(r, 1, r.level)
			add(r, 1, -r.level)
		}
		books[i] = bitio.MustVLC(10, bitio.CodesFromLengths(lengths, symbols))
	}
	return &books
})

// expansions has the levels for the values of the two sets of codes.
var expansions = sync.OnceValue(func() *[2][256]int32 {
	const (
		half    = 40 // The first value with a distance of 4 to the next one.
		quarter = 54 // The first value with a distance of 16.
	)
	var tables [2][256]int32
	for i := range int32(64) {
		v := i
		if v >= quarter {
			v = (v-quarter)*4 + quarter
		}
		if v >= half {
			v = (v-half)*4 + half
		}
		tables[0][i] = v
	}
	for i := range int64(256) {
		tables[1][i] = int32(i + 768*i*i*i>>24)
	}
	return &tables
})

// header has the parameters that start again in each packet.
type header struct {
	width, height  int
	displayHeight  int
	format         avutil.PixelFormat // It is PixelNone after the start of the picture.
	channels       int
	depth          int
	frameType      int
	sampleType     int
	channel        int
	step           int // The step of the transform.
	bandInStep     int
	band           int
	quantizer      int32
	book           int
	hasDifferences bool
	peakLevel      int32 // Coefficients with a larger absolute value are in the table of peaks. If it is 0, there is no table.
	peakOffset     int32
	peaks          bitio.Bytes
}

// decoder decodes the pictures. A packet can have two pictures, and then the next packet only shows the second one.
type decoder struct {
	picture.Base
	header
	threads       picture.Threads
	books         *[2]*bitio.VLC
	expansions    *[2][256]int32
	transformType int
	encoding      int
	frameIndex    int
	isProgressive bool
	planes        [bayerPlanes]*plane

	// These are the parameters of the memory in planes. The width is 0 if there is no memory.
	codedWidth, codedHeight int
	codedFormat             avutil.PixelFormat
	codedTransform          int

	// These are the parameters of the last transform of a group. It is not necessary to do the same transform again for the second picture.
	isTransformed   bool
	doneDepth       int
	doneProgressive bool
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "cfhd", Name: "cfhd", LongName: "GoPro CineForm HD", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			d := &decoder{
				Base: picture.NewBase(stream), threads: picture.ReadThreads(options), books: books(), expansions: expansions(),
				codedFormat: avutil.PixelNone,
			}
			for i := range d.planes {
				d.planes[i] = &plane{}
			}
			return d, nil
		})
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	f, err := d.readPacket(packet.Data)
	if err == nil && f == nil {
		err = picture.Invalid("packet without a picture")
	}
	if err == nil {
		err = d.draw(f)
	}
	if err != nil && f != nil {
		f.Release()
		f = nil
	}
	return f, err
}

// readPacket reads the coefficients.
//
// Parameters:
//   - data: the packet.
//
// The result is a new frame, also if there is an error.
func (d *decoder) readPacket(data []byte) (f *avutil.Frame, err error) {
	d.header = header{format: avutil.PixelFormatYUV422P10LE, channels: 3, depth: 10, quantizer: 1}
	if d.transformType != groupTransform {
		d.transformType = unknownTransform
	}
	r := bitio.NewBytes(data)
	for r.Left() >= 4 {
		tag, value := int(int16(r.Big16())), int(r.Big16())
		if err := d.readTag(&r, tag, value); err != nil {
			return f, err
		}
		if d.channel >= d.channels {
			return f, picture.Invalid("number of a channel")
		}
		if f != nil && (d.width != 0 || d.height != 0 || d.format != avutil.PixelNone) {
			return f, picture.Invalid("parameter after the header")
		}
		isLow := tag == tagMarker && value == markerCoefficients
		isHigh := tag == tagBandHeader || tag == tagSecondPass
		if isSecond := tag == tagFrameIndex && value == 1 && d.sampleType == secondSample && d.frameType == 2; f == nil && (isLow || isSecond) {
			if f, err = d.newPicture(isSecond); err != nil {
				return nil, err
			}
		}
		if d.band == noBand || !isLow && !isHigh && d.peakLevel == 0 {
			continue
		}
		if d.transformType != d.codedTransform {
			return f, picture.Unsupported("change of the transform")
		}
		if isLow {
			err = d.readLow(&r)
		} else if isHigh {
			if f == nil || d.codedWidth == 0 {
				return f, picture.Invalid("coefficients before the end of the header")
			}
			err = d.readHigh(&r, tag == tagSecondPass)
		}
		if err != nil {
			return f, err
		}
	}
	return f, nil
}

// readTag uses a parameter.
//
// Parameters:
//   - r: the data after the tag.
//   - tag, value: the tag and its value.
func (d *decoder) readTag(r *bitio.Bytes, tag, value int) error {
	isKnown := d.transformType != unknownTransform
	p := d.planes[min(d.channel, len(d.planes)-1)]
	b := &p.bands[d.step][d.bandInStep]
	switch tag {
	case tagSampleFlags:
		d.isProgressive = value&1 != 0
	case tagFrameType:
		d.frameType = value
	case tagWidth:
		d.width = value
	case tagHeight:
		d.height = value
	case tagChannelCount:
		if value > bayerPlanes {
			return picture.Unsupported("number of channels")
		}
	case tagBandCount:
		if value != 1+3*spatialSteps && value != mostBands {
			return picture.Unsupported("number of bands")
		}
	case tagChannel:
		d.channel, d.bandInStep, d.step, d.band = value, 0, 0, 0
	case tagBandInStep:
		steps := len(p.bands)
		if d.transformType == oneTransform {
			steps = spatialSteps
		}
		if d.bandInStep != 0 && value == 1 && isKnown {
			d.step++
		}
		if value >= len(p.bands[0]) || d.step >= steps {
			d.step = 0
			return picture.Invalid("number of a band")
		}
		d.bandInStep = value
	case tagBand:
		if d.transformType == oneTransform && value > 3*spatialSteps ||
			d.transformType == groupTransform && value >= mostBands && value != noBand {
			return picture.Invalid("number of a band")
		}
		if isKnown {
			d.band = value
		}
	case tagQuantizer:
		d.quantizer = int32(value)
	case tagBandEncoding:
		if value == 0 || value > lossless {
			return picture.Invalid("type of a band")
		}
		d.encoding = value
	case tagLowWidth:
		p.bands[0][0].width, p.bands[0][0].stride = value, value
	case tagLowHeight:
		p.bands[0][0].height = value
	case tagSampleType:
		d.sampleType = value
	case tagTransformType:
		if value != oneTransform && value != groupTransform {
			return picture.Unsupported("type of the transform")
		}
		if !isKnown {
			d.transformType = value
		}
	case tagFrameIndex:
		d.frameIndex = value
	case tagIndexTable:
		if value > r.Left()/4 {
			return picture.Invalid("size of a table")
		}
		r.Skip(4 * value)
	case tagHighWidth, tagBandWidth:
		if value < leastSize {
			return picture.Invalid("width of a band")
		}
		b.width, b.stride = value, (value+7)&^7
	case tagHighHeight, tagBandHeight:
		if value < leastSize {
			return picture.Invalid("height of a band")
		}
		b.height = value
	case tagPrecision:
		if value != 10 && value != 12 {
			return picture.Invalid("number of bits")
		}
		d.depth = value
	case tagBandCoding:
		d.book, d.hasDifferences = value&15, value>>4&1 != 0
	case tagDisplayHeight:
		d.displayHeight = value
	case tagInputFormat, tagFormat:
		return d.readFormat(tag, value)
	case tagPeakOffsetLow:
		d.peakOffset = d.peakOffset&^0xFFFF | int32(value)
		d.peaks, d.peakLevel = *r, 0
	case tagPeakOffsetHigh:
		d.peakOffset = d.peakOffset&0xFFFF | int32(value)<<16
		d.peaks, d.peakLevel = *r, 0
	case tagPeakLevel:
		if d.peakOffset == 0 {
			return nil
		}
		d.peakLevel = int32(value)
		at := d.peaks.Position() + int(d.peakOffset) - 4
		if at < 0 || at > d.peaks.Position()+d.peaks.Left() {
			return picture.Invalid("position of a table")
		}
		d.peaks.Seek(at)
	default:
		if chunk := max(tag, -tag); chunk >= tagChunks && chunk <= lastChunk {
			if chunk == tagPeakChunk {
				d.peakLevel = 0
			}
			r.Skip(4 * value)
		}
	}
	return nil
}

// readFormat reads the format of the pixels.
//
// Parameters:
//   - tag, value: the tag and its value.
func (d *decoder) readFormat(tag, value int) error {
	formats := [...]avutil.PixelFormat{
		avutil.PixelFormatYUV422P10LE, avutil.PixelFormatBAYERRGGB16LE, avutil.PixelFormatGBRP12LE, avutil.PixelFormatGBRAP12LE,
	}
	if tag == tagInputFormat {
		if d.format != avutil.PixelNone && d.format != avutil.PixelFormatYUV422P10LE {
			return nil
		}
		// This is the format before the encoder.
		switch {
		case value >= 100 && value <= 105:
			value = 2
		case value >= 122 && value <= 128:
			value = 3
		case value == 30:
			value = 4
		default:
			value = 1
		}
	}
	if value < 1 || value > len(formats) {
		return picture.Unsupported("format of the pixels")
	}
	d.format = formats[value-1]
	d.channels = [...]int{3, bayerPlanes, 3, 4}[value-1]
	return nil
}

// newPicture reads the size at the end of the header, and makes a frame.
//
// Parameters:
//   - isSecond: the packet has no coefficients, and shows the second picture of a group.
func (d *decoder) newPicture(isSecond bool) (*avutil.Frame, error) {
	if isSecond {
		if d.codedWidth == 0 || d.Stream.PixelFormat != d.codedFormat {
			return nil, picture.Invalid("second picture without a first one")
		}
	} else if err := d.setSize(); err != nil {
		return nil, err
	}
	f, err := d.NewBlockFrame(d.codedWidth, d.codedHeight)
	if err != nil {
		return nil, err
	}
	f.Width, f.Height = d.Stream.Width, d.Stream.Height
	d.width, d.height, d.format = 0, 0, avutil.PixelNone
	return f, nil
}

// setSize uses the size and the format in the header.
func (d *decoder) setSize() error {
	factor, isBayer := 1, d.format == avutil.PixelFormatBAYERRGGB16LE
	if isBayer {
		factor = 2
	}
	// If the header does not have a size, it is the last one, or the size of the first band.
	const reduction = 1 << spatialSteps
	choose := func(size, last, band int) int {
		if size *= factor; size == 0 {
			if size = last; size == 0 {
				size = band * factor * reduction
			}
		}
		return size
	}
	band := &d.planes[d.channel].bands[0][0]
	width, height := choose(d.width, d.codedWidth, band.width), choose(d.height, d.codedHeight, band.height)
	if d.transformType == unknownTransform {
		d.codedWidth, d.codedHeight = 0, 0
		return picture.Invalid("type of the transform")
	}
	if width != d.codedWidth || height != d.codedHeight || d.format != d.codedFormat || d.transformType != d.codedTransform {
		d.codedWidth, d.codedHeight = 0, 0
		if err := d.SetSize(width, height); err != nil {
			return err
		}
		descriptor := d.format.Descriptor()
		for i := range d.channels {
			planeWidth, planeHeight := width, height
			if isBayer {
				planeWidth, planeHeight = width/2, height/2
			} else if i > 0 {
				planeWidth >>= descriptor.ChromaShiftX
			}
			p, err := newPlane(planeWidth, planeHeight, d.transformType == groupTransform)
			if err != nil {
				return err
			}
			// The header had the size of the first bands before the memory.
			for j := range p.bands {
				for k := range p.bands[j] {
					last := d.planes[i].bands[j][k]
					p.bands[j][k].width, p.bands[j][k].height, p.bands[j][k].stride = last.width, last.height, last.stride
				}
			}
			d.planes[i] = p
		}
		d.codedWidth, d.codedHeight, d.codedFormat, d.codedTransform = width, height, d.format, d.transformType
	}
	if err := d.SetSize(width, height); err != nil {
		return err
	}
	d.Stream.PixelFormat = d.format
	if shown := d.displayHeight * factor; shown > height {
		return picture.Invalid("height")
	} else if shown > 0 {
		d.Stream.Height = shown
	}
	return nil
}

// readLow reads the coefficients of the band with the mean values.
//
// Parameters:
//   - r: the data.
func (d *decoder) readLow(r *bitio.Bytes) error {
	p := d.planes[d.channel]
	b := &p.bands[0][0]
	if !b.isCorrect(1) || 2*b.width*b.height > r.Left() {
		return picture.Invalid("size of the first band")
	}
	dst := p.coefficients[p.starts[d.band]:][:b.width*b.height]
	for i := range dst {
		dst[i] = int16(r.Big16())
	}
	r.Skip(r.Position() & 3)
	b.isRead, d.isTransformed = true, false
	return nil
}

// readHigh reads the coefficients of the other bands.
//
// Parameters:
//   - r: the data.
//   - isSecondPass: the values are the high bytes of the coefficients.
func (d *decoder) readHigh(r *bitio.Bytes, isSecondPass bool) error {
	p := d.planes[d.channel]
	b := &p.bands[d.step][d.bandInStep]
	if b.height > b.rows || b.width > b.columns || b.height*b.stride > b.rows*b.columns {
		return picture.Invalid("size of a band")
	}
	if d.book == 0 && d.transformType == groupTransform && d.band == groups[difference] {
		d.book = 1
	}
	coefficients := p.coefficients[p.starts[d.band]:]
	dst := coefficients[:b.height*b.stride]
	reader := bitio.NewReader(r.Rest())
	d.isTransformed = false
	count := d.readRuns(&reader, dst, isSecondPass)
	if count < 0 {
		return picture.Invalid("coefficients")
	}
	if d.peakLevel != 0 {
		for i, v := range dst[:count] {
			if max(int32(v), -int32(v)) > d.peakLevel {
				dst[i] = int16(d.peaks.Little16())
			}
		}
	}
	if d.hasDifferences {
		for y := range b.height {
			sum := int16(0)
			row := coefficients[y*b.width:][:b.width]
			for x, v := range row {
				sum += v
				row[x] = sum
			}
		}
	}
	size := (reader.Position() + 31) / 32 * 4
	if size > r.Left() {
		return picture.Invalid("size of the packet")
	}
	r.Skip(size)
	b.isRead = true
	d.book = 0
	return nil
}

// readRuns reads the codes of a band. It returns the number of coefficients, or a negative number if there are too many.
//
// Parameters:
//   - r: the data.
//   - dst: the coefficients.
//   - isSecondPass: refer to readHigh.
func (d *decoder) readRuns(r *bitio.Reader, dst []int16, isSecondPass bool) int {
	book, expansion := d.books[min(d.book, 1)], &d.expansions[min(d.book, 1)]
	isLinear := d.encoding == lossless || d.book > 1
	factor := d.quantizer
	if d.encoding == lossless {
		factor = 1
	}
	at := 0
	for {
		symbol := r.VLC(book)
		run, level := int(symbol>>16), int32(int16(symbol))
		if run <= 0 {
			return at
		}
		if run > len(dst)-at {
			return -1
		}
		if !isLinear {
			if level < 0 {
				level = -expansion[-level&0xFF]
			} else {
				level = expansion[level&0xFF]
			}
		}
		level *= factor
		part := dst[at:][:run]
		at += run
		switch {
		case isSecondPass:
			for i := range part {
				part[i] = (part[i] | int16(level<<8)) * int16(d.quantizer)
			}
		case run == 1:
			part[0] = int16(level)
		default:
			for i := range part {
				part[i] = int16(level)
			}
		}
	}
}

// draw does the transform and writes the pixels.
//
// Parameters:
//   - f: the frame.
func (d *decoder) draw(f *avutil.Frame) error {
	isBayer, isGroup := d.codedFormat == avutil.PixelFormatBAYERRGGB16LE, d.codedTransform == groupTransform
	count := f.PixelFormat.Descriptor().Planes()
	if isBayer {
		d.isProgressive, count = true, bayerPlanes
	}
	for _, p := range d.planes[:count] {
		for i := range p.bands {
			if isGroup && (i == 2 || i == 5) || !isGroup && i >= spatialSteps {
				continue
			}
			for j := min(i, 1); j < len(p.bands[i]); j++ {
				if !p.bands[i][j].isRead {
					return picture.Invalid("number of bands")
				}
			}
		}
	}
	isSecond := d.sampleType == secondSample
	if isSecond && !isGroup {
		return nil // The frame has no picture.
	}
	f.Interlaced = !d.isProgressive
	isDone := d.isTransformed && d.doneDepth == d.depth && d.doneProgressive == d.isProgressive || isSecond && d.frameIndex != 1
	var results [bayerPlanes]bool
	d.threads.Each(count, func(i int) {
		p := d.planes[i]
		if isDone || p.transform(isGroup, d.isProgressive, d.depth) {
			results[i] = d.drawPlane(f, i, isSecond)
		}
	})
	for _, isCorrect := range results[:count] {
		if !isCorrect {
			return picture.Invalid("size of a band")
		}
	}
	d.isTransformed, d.doneDepth, d.doneProgressive = isGroup, d.depth, d.isProgressive
	if isBayer {
		convertBayer(f, d.depth)
	}
	return nil
}

// drawPlane does the last filter of a plane. It returns false if the size of the last bands is not correct.
//
// Parameters:
//   - f: the frame.
//   - number: the number of the plane in the stream.
//   - isSecond: selects the second picture.
func (d *decoder) drawPlane(f *avutil.Frame, number int, isSecond bool) bool {
	p := d.planes[number]
	step := largest
	if d.codedTransform == groupTransform {
		step = 4
	}
	size := &p.bands[step][1]
	if !size.isCorrect(1) || 2*size.width > p.width {
		return false
	}
	lowHalf, highHalf := p.halves(isSecond)
	plane := number
	if number == 1 || number == 2 {
		plane = 3 - number // The stream has the second color first.
	}
	isBayer, isAlpha := d.codedFormat == avutil.PixelFormatBAYERRGGB16LE, d.codedFormat == avutil.PixelFormatGBRAP12LE && number == 3
	if isBayer {
		plane = 0
		if 2*size.height > p.height {
			return false
		}
	}
	row := func(y int) []int16 { return avutil.View[int16](f.Data[plane][y*f.Linesize[plane]:]) }
	if !d.isProgressive {
		const most = 1<<10 - 1
		for y := range p.height / 2 {
			joinFields(row(2 * y)[:2*size.width], row(2*y+1), lowHalf.row(2*y), highHalf.row(2*y), most)
		}
		return true
	}
	j := newRowJoiner(size.width, d.depth)
	line := make([]int16, 2*size.width)
	for y := range p.height {
		if !isBayer {
			dst := row(y)
			if j.join(dst, lowHalf.row(y), highHalf.row(y)); isAlpha && d.codedTransform == oneTransform {
				expandAlpha(dst[:2*size.width])
			}
			continue
		}
		j.join(line, lowHalf.row(y), highHalf.row(y))
		dst := row(2*y + number>>1)[number&1:]
		for x, v := range line {
			dst[2*x] = v
		}
	}
	return true
}

// expandAlpha calculates the alpha values from the values in the stream, which have a smaller range.
//
// Parameters:
//   - row: the values.
func expandAlpha(row []int16) {
	const (
		offset = 256
		gain   = 9400
		most   = 1<<12 - 1
	)
	for x, v := range row {
		row[x] = int16(min(max((int32(v)-offset)*8*gain>>16, 0), most))
	}
}

// convertBayer calculates the pixels of a camera sensor. Each group of four values has the mean of the green pixels, two differences
// from it, and the difference of the green pixels.
//
// Parameters:
//   - f: the frame.
//   - depth: the number of bits in a value.
func convertBayer(f *avutil.Frame, depth int) {
	middle, factor := int32(1)<<(depth-1), int32(1)<<(16-depth)
	limit := func(v int32) uint16 { return uint16(min(max(v*factor, 0), 1<<16-1)) }
	for y := range f.Height / 2 {
		top, bottom := avutil.View[uint16](picture.Row(f, 0, 2*y)), avutil.View[uint16](picture.Row(f, 0, 2*y+1))
		for x := 0; x+1 < len(top); x += 2 {
			green, red, blue, change := int32(top[x]), int32(top[x+1])-middle, int32(bottom[x])-middle, int32(bottom[x+1])-middle
			top[x], top[x+1] = limit(2*red+green), limit(green+change)
			bottom[x], bottom[x+1] = limit(green-change), limit(2*blue+green)
		}
	}
}
