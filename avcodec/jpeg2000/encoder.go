// JPEG 2000 encoder
// Copyright (c) 2007 Kamil Nowosad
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

// Ported to Go from libavcodec/j2kenc.c in FFmpeg 9.1.

package jpeg2000

import (
	"encoding/binary"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "jpeg2000", LongName: "JPEG 2000",
		Options: []string{
			"format", "tile_width", "tile_height", "pred", "sop", "eph", "prog", "layer_rates", "q", "global_quality", "flags", "bitexact", "threads",
		},
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{
			avutil.PixelFormatRGB24, avutil.PixelFormatRGB48LE,
			avutil.PixelFormatGBRP, avutil.PixelFormatGBRP9LE, avutil.PixelFormatGBRP10LE, avutil.PixelFormatGBRP12LE,
			avutil.PixelFormatGBRP14LE, avutil.PixelFormatGBRP16LE,
			avutil.PixelFormatGRAY8, avutil.PixelFormatGRAY9LE, avutil.PixelFormatGRAY10LE, avutil.PixelFormatGRAY12LE,
			avutil.PixelFormatGRAY14LE, avutil.PixelFormatGRAY16LE,
			avutil.PixelFormatYUV420P, avutil.PixelFormatYUV420P9LE, avutil.PixelFormatYUV420P10LE, avutil.PixelFormatYUV420P12LE,
			avutil.PixelFormatYUV420P14LE, avutil.PixelFormatYUV420P16LE,
			avutil.PixelFormatYUV422P, avutil.PixelFormatYUV422P9LE, avutil.PixelFormatYUV422P10LE, avutil.PixelFormatYUV422P12LE,
			avutil.PixelFormatYUV422P14LE, avutil.PixelFormatYUV422P16LE,
			avutil.PixelFormatYUV444P, avutil.PixelFormatYUV444P9LE, avutil.PixelFormatYUV444P10LE, avutil.PixelFormatYUV444P12LE,
			avutil.PixelFormatYUV444P14LE, avutil.PixelFormatYUV444P16LE,
			avutil.PixelFormatYUV440P, avutil.PixelFormatYUV440P10LE, avutil.PixelFormatYUV440P12LE,
			avutil.PixelFormatYUV411P, avutil.PixelFormatYUV410P, avutil.PixelFormatYA8, avutil.PixelFormatYA16LE,
			avutil.PixelFormatRGBA, avutil.PixelFormatRGBA64LE,
			avutil.PixelFormatGBRAP, avutil.PixelFormatGBRAP10LE, avutil.PixelFormatGBRAP12LE, avutil.PixelFormatGBRAP16LE,
			avutil.PixelFormatYUVA420P, avutil.PixelFormatYUVA420P9LE, avutil.PixelFormatYUVA420P10LE, avutil.PixelFormatYUVA420P16LE,
			avutil.PixelFormatYUVA422P, avutil.PixelFormatYUVA422P9LE, avutil.PixelFormatYUVA422P10LE, avutil.PixelFormatYUVA422P16LE,
			avutil.PixelFormatYUVA444P, avutil.PixelFormatYUVA444P9LE, avutil.PixelFormatYUVA444P10LE, avutil.PixelFormatYUVA444P16LE,
			avutil.PixelFormatPAL8,
		},
		Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openEncoder)
}

// encoderSettings has the properties that all pictures of a stream have in common.
type encoderSettings struct {
	packetOptions
	coding
	quantizer
	stream                avcodec.Parameters
	descriptor            *avutil.PixelDescriptor
	hasBoxes              bool // The codestream is in the boxes of a JP2 file.
	isExact               bool // Do not write the version of the program.
	tileWidth, tileHeight int
	lambda                int64
	ratios                []int // The compression ratio of each layer, or zero for no limit. It is empty if the layers have no sizes.
	depth                 int   // The number of bits of a sample.
	scales                [mostComponents]scale
}

// openEncoder makes the encoder.
//
// Parameters:
//   - frames: the format of the frames.
//   - o: the options.
func openEncoder(frames *avcodec.Parameters, o *avutil.Options) (picture.Encoding, error) {
	const (
		largestTile  = 1 << 30
		mostTiles    = 1 << 16
		lambdaScale  = 100_000_000
		qualityScale = 118 // The option global_quality has more precision than the option q.
		levels       = 7
		blockBits    = 4 // The base-2 logarithm of the size of a code block.
	)
	s := &encoderSettings{
		stream: *frames, descriptor: frames.PixelFormat.Descriptor(),
		hasBoxes:   o.NamedInt("format", 1, 0, 1, map[string]int{"j2k": 0, "jp2": 1}) != 0,
		tileWidth:  o.Int("tile_width", 256, 1, largestTile),
		tileHeight: o.Int("tile_height", 256, 1, largestTile),
		ratios:     readRatios(o.String("layer_rates", "")),
		isExact:    avcodec.ReadFlags(o).Has(avcodec.FlagBitExact) || o.Bool("bitexact", false),
	}
	s.packetOptions = packetOptions{
		hasMarkers: o.Int("sop", 0, 0, 1) != 0, hasHeaderEnds: o.Int("eph", 0, 0, 1) != 0,
		order: uint8(o.NamedInt("prog", orderLRCP, orderLRCP, orderCPRL, map[string]int{
			"lrcp": orderLRCP, "rlcp": orderRLCP, "rpcl": orderRPCL, "pcrl": orderPCRL, "cprl": orderCPRL,
		})),
	}
	quality := o.Int("global_quality", 0, math.MinInt32, math.MaxInt32)
	if q := o.Float("q", -1, -1, math.MaxFloat32); q >= 0 {
		quality = int(qualityScale * q)
	}
	s.lambda = int64(quality) * lambdaScale
	isLossless := o.NamedInt("pred", 0, 0, 1, map[string]int{"dwt97int": 0, "dwt53": 1}) != 0
	threads := picture.ReadThreads(o)
	if err := o.Err(); err != nil {
		return picture.Encoding{}, err
	}
	if frames.PixelFormat == avutil.PixelFormatPAL8 { // The boxes have the palette, and the indexes must not change.
		s.hasBoxes, isLossless = true, true
	}
	s.coding = coding{levels: levels, shown: levels, blockWidth: blockBits, blockHeight: blockBits, wavelet: waveletFixed}
	s.quantizer.style = stepsAll
	if isLossless {
		s.wavelet, s.quantizer.style = waveletInteger, stepsNone
	}
	for i := range s.precinctWidths {
		s.precinctWidths[i], s.precinctHeights[i] = 15, 15
	}
	s.depth = s.descriptor.Component[0].Depth
	s.scales = [mostComponents]scale{{1, 1}, {1, 1}, {1, 1}, {1, 1}}
	chroma := scale{1 << s.descriptor.ChromaShiftX, 1 << s.descriptor.ChromaShiftY}
	s.scales[1], s.scales[2] = chroma, chroma
	s.setQuantizer()

	if s.tileColumns()*s.tileRows() > mostTiles {
		return picture.Encoding{}, picture.Unsupported("number of tiles")
	}
	if _, err := s.newTiles(); err != nil {
		return picture.Encoding{}, err
	}
	return picture.Encoding{Parameters: s.stream, Threads: threads, New: func() picture.Coder {
		tiles, _ := s.newTiles() // The function examined the errors before.
		return &encoder{encoderSettings: s, tiles: tiles, transform: newForwardWavelet(s.wavelet)}
	}}, nil
}

// readRatios reads the option layer_rates.
//
// Parameters:
//   - text: the compression ratio of each layer. Each ratio must be less than the one before it.
//
// The result is empty if the text is empty or not correct. Then the encoder makes one layer.
func readRatios(text string) (ratios []int) {
	const most = 100
	for _, field := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' }) {
		ratio, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || ratio == 0 || len(ratios) == most {
			return nil
		}
		if ratio <= 1 {
			ratio = 0
		}
		if len(ratios) != 0 && ratio >= ratios[len(ratios)-1] {
			return nil
		}
		ratios = append(ratios, ratio)
	}
	return ratios
}

// layers returns the number of layers.
func (s *encoderSettings) layers() int { return max(1, len(s.ratios)) }

// tileColumns returns the number of tiles in a row.
func (s *encoderSettings) tileColumns() int { return divideUp(s.stream.Width, s.tileWidth) }

// tileRows returns the number of rows of tiles.
func (s *encoderSettings) tileRows() int { return divideUp(s.stream.Height, s.tileHeight) }

// bandNorms has the effect of an error in a coefficient on the picture, multiplied by 10000. The indexes are the wavelet (9/7 or
// 5/3), the position of the band, and the number of transforms after the first one.
var bandNorms = [2][4][10]int64{
	{
		{10000, 19650, 41770, 84030, 169000, 338400, 676900, 1353000, 2706000, 5409000},
		{20220, 39890, 83550, 170400, 342700, 686300, 1373000, 2746000, 5490000},
		{20220, 39890, 83550, 170400, 342700, 686300, 1373000, 2746000, 5490000},
		{20800, 38650, 83070, 171800, 347100, 695900, 1393000, 2786000, 5572000},
	}, {
		{10000, 15000, 27500, 53750, 106800, 213400, 426700, 853300, 1707000, 3413000},
		{10380, 15920, 29190, 57030, 113300, 226400, 452500, 904800, 1809000},
		{10380, 15920, 29190, 57030, 113300, 226400, 452500, 904800, 1809000},
		{7186, 9218, 15860, 30430, 60190, 120100, 240000, 479700, 959300},
	},
}

// setQuantizer calculates the quantization steps. A band with a larger effect on the picture has a smaller step.
func (s *encoderSettings) setQuantizer() {
	for level := range s.levels {
		for i := range min(2*level+1, 3) {
			position := i + min(level, 1)
			index := bandIndex(level) + i
			if s.wavelet == waveletInteger {
				s.exponents[index] = uint8(s.depth + i>>1 + min(level, 1))
				continue
			}
			const mantissaBits, one = 11, 8192 * 10000
			step := one / bandNorms[0][position][s.levels-1-level]
			log := log2(int(step))
			s.mantissas[index] = uint16(step << mantissaBits >> log & (1<<mantissaBits - 1))
			s.exponents[index] = uint8(s.depth - log + 13)
		}
	}
}

// blockLayer has the passes of a code block in one layer.
type blockLayer struct {
	passes     int
	total      int // The number of passes in this layer and in all layers before it.
	start, end int // The position in the data of the block.
}

// encodedBlock is a compressed code block.
type encodedBlock struct {
	codeBlock  *codeBlock
	planes     int // The number of magnitude bits.
	data       []byte
	passes     []codingPass
	layers     []blockLayer
	isIncluded bool // The decoder knows the number of magnitude bits.
	lengthBits int
}

// encodedBand has the compressed coefficients of a [band].
type encodedBand struct {
	position   uint8
	exponent   int
	norm       int64 // The effect of an error on the picture.
	multiplier int64 // The inverse of the step with 15 bits after the point.
	blocks     []encodedBlock
	included   treeWriter // The first layer of each block.
	zeros      treeWriter // The number of zero bit planes of each block.
}

// encodedLevel is a resolution level.
type encodedLevel struct {
	area
	bands []encodedBand // The bands that are not empty.
}

// encodedComponent is one color of a tile.
type encodedComponent struct {
	area
	levels []encodedLevel
}

// encodedTile is a part of the picture that does not depend on the other parts.
type encodedTile struct {
	components []encodedComponent
	sizes      []float64 // The largest number of bytes with each layer, or zero for no limit. Refer to [encoderSettings.ratios].
}

// newTiles calculates the parts of all tiles.
func (s *encoderSettings) newTiles() ([]encodedTile, error) {
	tiles := make([]encodedTile, s.tileColumns()*s.tileRows())
	for i := range tiles {
		x, y := i%s.tileColumns()*s.tileWidth, i/s.tileColumns()*s.tileHeight
		a := area{x, min(x+s.tileWidth, s.stream.Width), y, min(y+s.tileHeight, s.stream.Height)}
		t := &tiles[i]
		for j := range s.descriptor.Components {
			c := s.scales[j]
			p := component{full: area{divideUp(a.left, c.x), divideUp(a.right, c.x), divideUp(a.top, c.y), divideUp(a.bottom, c.y)}}
			p.area = p.full
			if err := p.build(&s.coding, &s.quantizer, s.depth); err != nil {
				return nil, err
			}
			encoded, err := s.newComponent(&p)
			if err != nil {
				return nil, err
			}
			t.components = append(t.components, encoded)
		}
		for _, ratio := range s.ratios {
			size := 0.0
			for j := range t.components {
				if c := &t.components[j]; ratio != 0 {
					samples := float64(c.width() * c.height())
					size += samples * float64(len(t.components)) * float64(s.depth) / float64(ratio*8*s.scales[j].x*s.scales[j].y)
				}
			}
			t.sizes = append(t.sizes, size)
		}
	}
	return tiles, nil
}

// newComponent prepares a component for compressed data.
//
// Parameters:
//   - p: the parts of the component.
func (s *encoderSettings) newComponent(p *component) (encodedComponent, error) {
	const stepBits, multiplierBits = 15, 30
	result := encodedComponent{area: p.area}
	for i := range p.levels {
		from := &p.levels[i]
		level := encodedLevel{area: from.area}
		if from.columns*from.rows > 1 {
			return result, picture.Unsupported("tile with more than one precinct")
		}
		for j := range from.bands {
			b := &from.bands[j]
			if b.isEmpty() || level.isEmpty() {
				continue
			}
			step := int64(math.Floor(float64(b.step * (1 << stepBits))))
			lossless := 0
			if s.wavelet == waveletInteger {
				lossless = 1
			}
			encoded := encodedBand{
				position: b.position, exponent: int(s.exponents[bandIndex(i)+j]), multiplier: 1 << multiplierBits / step,
				norm: bandNorms[lossless][b.position][s.levels-1-i] * step >> stepBits,
			}
			source := &b.precincts[0]
			encoded.blocks = make([]encodedBlock, len(source.blocks))
			for k := range encoded.blocks {
				encoded.blocks[k] = encodedBlock{codeBlock: &source.blocks[k], layers: make([]blockLayer, s.layers())}
			}
			columns := 0
			for _, k := range source.blocks {
				if k.y == source.blocks[0].y {
					columns++
				}
			}
			encoded.included = newTreeWriter(columns, len(source.blocks)/columns)
			encoded.zeros = slices.Clone(encoded.included)
			level.bands = append(level.bands, encoded)
		}
		result.levels = append(result.levels, level)
	}
	return result, nil
}

// encoder compresses pictures.
type encoder struct {
	*encoderSettings
	tiles     []encodedTile
	transform *forwardWavelet
	values    []int32
	blocks    blockEncoder
	data      []byte // The data of all blocks.
	passes    []codingPass
}

// EncodePicture implements [picture.Coder].
func (e *encoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	e.data, e.passes = e.data[:0], e.passes[:0]
	options := e.packetOptions
	options.guardBits = 1
	for i := range e.tiles {
		t := &e.tiles[i]
		for j := range t.components {
			e.encodeComponent(f, &t.components[j], j)
		}
		for band, b := range t.allBlocks() {
			// Usually, one guard bit is sufficient. The largest coefficients of noise can need one more.
			options.guardBits = max(options.guardBits, b.planes-band.exponent+1)
		}
	}

	data, start := out.Data, 0
	if e.hasBoxes {
		data = e.appendBoxes(data, f)
		start = len(data) - boxHeaderSize
	}
	data = e.appendHeaders(data, options.guardBits)
	w := packetWriter{data: data}
	for i := range e.tiles {
		t := &e.tiles[i]
		if len(t.sizes) != 0 {
			w.selectBySize(t, &options)
		} else {
			selectByQuality(t, e.lambda)
		}
		tileStart := len(w.data)
		w.data = appendMarker(w.data, markerTile, uint16(i), uint32(0), uint8(0), uint8(1))
		w.data = binary.BigEndian.AppendUint16(w.data, markerData)
		w.writePackets(t, e.layers(), &options)
		const sizeOffset = 6 // The position of the size in the marker segment.
		binary.BigEndian.PutUint32(w.data[tileStart+sizeOffset:], uint32(len(w.data)-tileStart))
	}
	out.Data = binary.BigEndian.AppendUint16(w.data, markerEnd)
	if e.hasBoxes {
		endBox(out.Data, start)
	}
	return nil
}

// encodeComponent compresses the code blocks of a component.
//
// Parameters:
//   - f: the frame.
//   - c: the component.
//   - index: the number of the component.
func (e *encoder) encodeComponent(f *avutil.Frame, c *encodedComponent, index int) {
	e.values = resize(e.values, c.width()*c.height())
	if e.depth > 8 {
		readSamples[uint16](e, f, c, index)
	} else {
		readSamples[uint8](e, f, c, index)
	}
	e.transform.transform(e.values, c.area, e.levels)
	source := plane[int32]{e.values, c.width()}
	for i := range c.levels {
		for j := range c.levels[i].bands {
			band := &c.levels[i].bands[j]
			for k := range band.blocks {
				b := &band.blocks[k]
				b.planes = e.blocks.load(b.codeBlock, source, band.multiplier)
				first, firstPass := len(e.data), len(e.passes)
				e.data, e.passes = e.blocks.encode(e.data, e.passes, band.position, b.planes)
				b.data, b.passes = e.data[first+1:], e.passes[firstPass:]
			}
		}
	}
}

// readSamples reads the samples of a component. The result has the same number of negative and positive values.
//
// Parameters:
//   - e: receives the samples.
//   - f: the frame.
//   - c: the component.
//   - index: the number of the component.
func readSamples[T uint8 | uint16](e *encoder, f *avutil.Frame, c *encodedComponent, index int) {
	d := &e.descriptor.Component[index]
	middle := int32(1) << (e.depth - 1)
	step := 1
	if e.descriptor.Flags&avutil.PixelPlanar == 0 {
		step = e.descriptor.Components // The components are in one plane.
	}
	offset := 0
	if step > 1 {
		offset = index
	}
	for y := range c.height() {
		row := avutil.View[T](picture.Row(f, d.Plane, c.top+y))[c.left*step+offset:]
		dst := e.values[y*c.width():][:c.width()]
		for x := range dst {
			dst[x] = int32(row[x*step]) - middle
		}
	}
}

// appendHeaders writes the main header of the codestream.
//
// Parameters:
//   - data: the function appends the header to this slice.
//   - guardBits: the number of guard bits.
func (e *encoder) appendHeaders(data []byte, guardBits int) []byte {
	data = binary.BigEndian.AppendUint16(data, markerCodestream)
	values := []any{
		uint16(0), uint32(e.stream.Width), uint32(e.stream.Height), uint64(0), uint32(e.tileWidth), uint32(e.tileHeight), uint64(0),
		uint16(e.descriptor.Components),
	}
	for _, s := range e.scales[:e.descriptor.Components] {
		values = append(values, uint8(e.depth-1), uint8(s.x), uint8(s.y))
	}
	data = appendMarker(data, markerSize, values...)

	flags, wavelet := uint8(0), uint8(0)
	if e.hasMarkers {
		flags |= hasPacketStarts
	}
	if e.hasHeaderEnds {
		flags |= hasHeaderEnds
	}
	if e.wavelet == waveletInteger {
		wavelet = 1
	}
	data = appendMarker(data, markerCoding, flags, e.packetOptions.order, uint16(e.layers()), uint8(0), uint8(e.levels-1),
		e.blockWidth-2, e.blockHeight-2, uint8(0), wavelet)

	values = []any{uint8(guardBits<<5) | e.quantizer.style}
	for i := range bandIndex(e.levels) {
		if e.quantizer.style == stepsNone {
			values = append(values, e.exponents[i]<<3)
		} else {
			values = append(values, uint16(e.exponents[i])<<11|e.mantissas[i])
		}
	}
	data = appendMarker(data, markerQuantizer, values...)
	if !e.isExact {
		const isText = uint16(1)
		data = appendMarker(data, markerComment, isText, []byte(avcodec.Version))
	}
	return data
}

// appendMarker writes a marker segment.
//
// Parameters:
//   - data: the function appends the segment to this slice.
//   - marker: the marker.
//   - values: numbers with a known size, or slices of them.
func appendMarker(data []byte, marker uint16, values ...any) []byte {
	data = binary.BigEndian.AppendUint16(data, marker)
	start := len(data)
	data = append(data, 0, 0)
	for _, v := range values {
		data, _ = binary.Append(data, binary.BigEndian, v)
	}
	binary.BigEndian.PutUint16(data[start:], uint16(len(data)-start))
	return data
}

// boxHeaderSize is the number of bytes before the contents of a box.
const boxHeaderSize = 8

// appendBox writes a box.
//
// Parameters:
//   - data: the function appends the box to this slice.
//   - name: the type of the box.
//   - values: the contents. Refer to [appendMarker].
func appendBox(data []byte, name string, values ...any) []byte {
	start := len(data)
	data = append(append(data, 0, 0, 0, 0), name...)
	for _, v := range values {
		data, _ = binary.Append(data, binary.BigEndian, v)
	}
	endBox(data, start)
	return data
}

// endBox writes the size of a box. The box continues to the end of the data.
//
// Parameters:
//   - data: the data.
//   - start: the position of the box.
func endBox(data []byte, start int) {
	binary.BigEndian.PutUint32(data[start:], uint32(len(data)-start))
}

// appendBoxes writes the boxes before the codestream, and the start of the box with the codestream.
//
// Parameters:
//   - data: the function appends the boxes to this slice.
//   - f: the frame, which can have a palette.
func (e *encoder) appendBoxes(data []byte, f *avutil.Frame) []byte {
	const wavelets, listed = 7, 1 // The type of the compression, and the method to describe the colors.
	hasPalette := e.stream.PixelFormat == avutil.PixelFormatPAL8
	space := uint32(colorYUV)
	if hasPalette || e.descriptor.Flags&avutil.PixelRGB != 0 {
		space = colorRGB
	} else if e.descriptor.Components == 1 {
		space = colorGray
	}
	data = append(data, signature...)
	data = appendBox(data, "ftyp", []byte("jp2 "), uint32(0), []byte("jp2 "))
	header := len(data)
	data = appendBox(data, "jp2h")
	data = appendBox(data, "ihdr", uint32(e.stream.Height), uint32(e.stream.Width), uint16(e.descriptor.Components), uint8(e.depth),
		uint8(wavelets), uint16(0))
	data = appendBox(data, "colr", uint8(listed), uint16(0), space)
	if hasPalette {
		colors := picture.Palette(f)[:256]
		values := []byte{byte(len(colors) >> 8), byte(len(colors) & 0xFF), 3, 7, 7, 7}
		for _, c := range colors {
			values = append(values, byte(c>>16), byte(c>>8), byte(c))
		}
		data = appendBox(data, "pclr", values)
		data = appendBox(data, "cmap", []byte{0, 0, 1, 0, 0, 0, 1, 1, 0, 0, 1, 2}) // All colors use the first component.
	}
	endBox(data, header)
	return appendBox(data, "jp2c")
}
