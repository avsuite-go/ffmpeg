// VC-2 encoder
// Copyright (c) 2016 Open Broadcast Systems Ltd.
// Copyright (c) 2016 Rostislav Pehlivanov <atomnuker@gmail.com>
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

// Ported to Go from libavcodec/vc2enc.c and libavcodec/vc2enc_dwt.c in FFmpeg 9.1.

package dirac

import (
	"cmp"
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	var support avcodec.VideoSupport
	for _, list := range formats {
		support.PixelFormats = append(support.PixelFormats, list[:]...)
	}
	support.Ranges = []avutil.ColorRange{avutil.RangeLimited, avutil.RangeFull}
	picture.RegisterEncoder(avcodec.Descriptor{Name: "vc2", LongName: "SMPTE VC-2", ID: ID, Options: []string{
		"b", "tolerance", "slice_width", "slice_height", "wavelet_depth", "wavelet_type", "qm", "strict", "flags", "bitexact", "threads",
	}}, support, openCoder)
}

// unitHighQuality is the type of a unit with a picture that has the high-quality syntax.
const unitHighQuality = 0xE8

// presetLevels has the level of each item in the list presets.
var presetLevels = [len(presets)]uint8{0, 1, 1, 1, 1, 1, 1, 2, 2, 3, 3, 3, 3, 3, 3, 4, 5, 6, 6, 7, 7, 3, 2}

// colorMatrix has steps for the quantizer that keep the colors at low bit rates.
var colorMatrix = [maxLevels][orientations]uint8{{20, 9, 15, 4}, {0, 6, 6, 4}, {0, 3, 3, 5}, {0, 3, 5, 1}, {0, 11, 10, 11}}

// coderPlane is a plane of the encoder.
type coderPlane struct {
	layout
	coefficients  coefficients[int32]
	width, height int // The size without the padding.
}

// coder makes VC-2 packets. Each picture is a full sequence with the high-quality syntax. The picture has slices, and each slice has
// its own quantizer.
type coder struct {
	parameters  avcodec.Parameters
	preset      int // The number of the video format, or 0 if the header has all parameters.
	fields      int // 2 if a picture has two fields.
	depth       int // The position in the list depths.
	program     string
	threads     picture.Threads
	wavelet     int
	matrix      [maxLevels][orientations]uint8
	hasMatrix   bool // The matrix is in the stream.
	number      uint32
	planes      [3]coderPlane
	quantizers  [len(scales)]divider
	rate        rateLimits
	slices      []coderSlice
	columns     int // The number of slices in a row.
	rows        int
	writers     []bitio.Writer // One for each row of slices.
	last        int            // The position of the last unit in the packet.
	isAfterEnd  bool           // The last unit is the end of a sequence.
	hasLastUnit bool
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const (
		usualRate = 600000000
		lastKind  = 3 // The number of the last matrix. It is the same as "flat".
	)
	bitRate := int64(options.Int("b", usualRate, 0, math.MaxInt))
	tolerance := options.Float("tolerance", 5, 0, 45)
	sliceWidth, sliceHeight := options.Int("slice_width", 32, 32, 1024), options.Int("slice_height", 16, 8, 1024)
	levels := options.Int("wavelet_depth", 4, 1, maxLevels)
	kind := options.NamedInt("wavelet_type", 0, 0, 7, map[string]int{"9_7": 0, "5_3": 1, "haar": 4, "haar_noshift": 3})
	matrix := options.NamedInt("qm", 0, 0, lastKind, map[string]int{"default": 0, "color": 1, "flat": 2})
	c := &coder{parameters: *frames, fields: 1, wavelet: kind, threads: picture.ReadThreads(options), program: avcodec.Version}
	if avcodec.IsBitExact(options) {
		c.program = "Lavc"
	}
	if frames.FieldOrder != avcodec.FieldUnknown && frames.FieldOrder != avcodec.FieldProgressive {
		c.fields = 2
	}
	switch {
	case sliceWidth&(sliceWidth-1) != 0 || sliceHeight&(sliceHeight-1) != 0:
		return picture.Encoding{}, picture.Unsupported("size of the slices that is not a power of two")
	case sliceWidth > frames.Width || sliceHeight > frames.Height:
		return picture.Encoding{}, picture.Unsupported("slice that is larger than the picture")
	case kind != 0 && kind != 1 && kind != 3 && kind != 4:
		return picture.Encoding{}, picture.Unsupported("type of the wavelet")
	}
	c.findPreset()
	if compliance := options.Compliance(); c.preset == 0 && compliance >= avutil.ComplianceStrict {
		return picture.Encoding{}, picture.Unsupported("video format that is not in the standard")
	}
	c.setMatrix(matrix, levels)

	d := frames.PixelFormat.Descriptor()
	for i := range c.planes {
		p := &c.planes[i]
		p.width, p.height = frames.Width, frames.Height
		if i > 0 {
			p.width, p.height = p.width>>d.ChromaShiftX, p.height>>d.ChromaShiftY
		}
		p.height /= c.fields
		p.setSize(p.width, p.height, levels)
		p.coefficients = *newStore[int32](p.layout.width, p.layout.height).(*coefficients[int32])
	}
	c.columns, c.rows = c.planes[0].layout.width/sliceWidth, c.planes[0].layout.height/sliceHeight
	if c.columns == 0 || c.rows == 0 {
		return picture.Encoding{}, picture.Unsupported("slice that is larger than the picture")
	}
	if !c.rate.set(bitRate/int64(c.fields), frames.TimeBase, c.columns*c.rows, len(c.program)+1, tolerance) {
		return picture.Encoding{}, picture.Unsupported("bit rate")
	}
	c.newSlices()
	for i, scale := range scales {
		c.quantizers[i] = newDivider(uint32(scale))
	}
	c.writers = make([]bitio.Writer, c.rows)
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// findPreset finds the video format of the standard that has the same parameters as the frames.
func (c *coder) findPreset() {
	p := &c.parameters
	c.depth = 1
	switch depth := p.PixelFormat.Descriptor().Component[0].Depth; {
	case depth > 10:
		c.depth = 4
	case depth > 8:
		c.depth = 3
	case p.Color.Range != avutil.RangeFull:
		c.depth = 2
	}
	for i, f := range presets {
		format := formats[f.chroma][max(int(f.depth)-2, 0)]
		if i > 0 && f.width == p.Width && f.height == p.Height && format == p.PixelFormat && f.interlaced == (c.fields > 1) &&
			rates[f.rate].Inverse() == p.TimeBase {
			c.preset = i
			return
		}
	}
}

// setMatrix selects the steps of the quantizer for each band.
//
// Parameters:
//   - kind: 0 for the matrix of the standard, 1 for good colors, and other numbers for a matrix without steps.
//   - levels: the number of levels of the transform.
func (c *coder) setMatrix(kind, levels int) {
	usual := &matrices[c.wavelet]
	c.hasMatrix = kind != 0 || levels > len(usual)
	switch kind {
	case 0:
		c.matrix = colorMatrix // The standard has no values for the last level.
		copy(c.matrix[:], usual[:])
	case 1:
		c.matrix = colorMatrix
	}
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	c.last, c.hasLastUnit, c.isAfterEnd = 0, false, false
	for field := range c.fields {
		c.threads.Each(len(c.planes), func(i int) {
			p, stride := &c.planes[i], f.Linesize[i]
			p.load(f.Data[i][field*stride:], stride*c.fields, depths[c.depth])
			p.decompose(&wavelets[c.wavelet])
		})
		c.selectQuantizers()

		c.startUnit(out, unitSequence)
		c.writeSequence(out)
		c.startUnit(out, unitAuxiliary)
		out.Data = append(append(out.Data, c.program...), 0)
		c.startUnit(out, unitHighQuality)
		out.Data = binary.BigEndian.AppendUint32(out.Data, c.number)
		c.number++
		c.writeTransform(out)
		c.writeSlices(out)
		c.startUnit(out, unitEnd)
	}
	return nil
}

// startUnit writes the header of a unit, and the position of this unit to the header of the last one.
//
// Parameters:
//   - out: the packet.
//   - kind: the type of the unit.
func (c *coder) startUnit(out *picture.Output, kind byte) {
	const nextOffset = 5 // The position of the distance to the next unit.
	distance := uint32(len(out.Data) - c.last)
	if c.hasLastUnit {
		binary.BigEndian.PutUint32(out.Data[c.last+nextOffset:], distance)
	}
	c.last, c.hasLastUnit = len(out.Data), true
	next := uint32(0)
	if kind == unitEnd {
		next = unitHeader
	}
	out.Data = append(out.Data, 'B', 'B', 'C', 'D', kind)
	out.Data = binary.BigEndian.AppendUint32(out.Data, next)
	out.Data = binary.BigEndian.AppendUint32(out.Data, distance)
}

// writeSequence writes the header of a sequence.
//
// Parameters:
//   - out: the packet.
func (c *coder) writeSequence(out *picture.Output) {
	const major, minor, highQuality = 2, 0, 3
	var w bitio.Writer
	level := cmp.Or(uint32(presetLevels[c.preset]), 3)
	for _, v := range [...]uint32{major, minor, highQuality, level, uint32(c.preset)} {
		w.Interleaved(v)
	}
	// field writes the numbers for a part of the format, or tells that the part is the same as in the standard.
	field := func(values ...uint32) {
		w.Flag(c.preset == 0)
		if c.preset == 0 {
			for _, v := range values {
				w.Interleaved(v)
			}
		}
	}
	p := &c.parameters
	chroma := uint32(0)
	for i, list := range formats {
		for _, format := range list {
			if format == p.PixelFormat {
				chroma = uint32(i)
			}
		}
	}
	field(uint32(p.Width), uint32(p.Height))
	field(chroma)
	field(uint32(c.fields - 1))
	field(0, uint32(p.TimeBase.Den), uint32(p.TimeBase.Num))
	field(0, uint32(p.SampleAspect.Num), uint32(p.SampleAspect.Den))
	w.Flag(false) // The program must show the full picture.
	field(uint32(c.depth))
	field(0)
	if c.preset == 0 {
		primaries := map[avutil.ColorPrimaries]uint32{avutil.PrimariesSMPTE170M: 1, avutil.PrimariesSMPTE240M: 1, avutil.PrimariesBT470BG: 2}
		spaces := map[avutil.ColorSpace]uint32{avutil.SpaceBT470BG: 1, avutil.SpaceYCgCo: 2, avutil.SpaceRGB: 3}
		transfers := map[avutil.ColorTransfer]uint32{avutil.TransferBT1361ECG: 1, avutil.TransferLinear: 2}
		field(primaries[p.Color.Primaries])
		field(spaces[p.Color.Space])
		field(transfers[p.Color.Transfer])
	}
	w.Interleaved(uint32(c.fields - 1)) // Each picture is a field.
	out.Data = append(out.Data, w.Bytes()...)
}

// writeTransform writes the parameters of the transform and of the slices.
//
// Parameters:
//   - out: the packet.
func (c *coder) writeTransform(out *picture.Output) {
	var w bitio.Writer
	levels := c.planes[0].levels
	const prefix = 0 // The number of bytes before each slice that have no meaning.
	for _, v := range [...]int{c.wavelet, levels, c.columns, c.rows, prefix, c.rate.unit} {
		w.Interleaved(uint32(v))
	}
	w.Flag(c.hasMatrix)
	if c.hasMatrix {
		c.planes[0].each(func(b *band) { w.Interleaved(uint32(c.matrix[b.level][b.orientation])) })
	}
	out.Data = append(out.Data, w.Bytes()...)
}

// load reads the pixels of a plane.
//
// Parameters:
//   - src: the pixels.
//   - stride: the distance between two rows of src.
//   - depth: the number of bits in a pixel.
func (p *coderPlane) load(src []byte, stride, depth int) {
	middle := int32(1) << (depth - 1)
	data := p.coefficients.data
	for y := range p.height {
		row := data[y*p.stride:][:p.stride]
		if depth == 8 {
			for x, v := range src[y*stride:][:p.width] {
				row[x] = int32(v) - middle
			}
		} else {
			for x, v := range avutil.View[uint16](src[y*stride:])[:p.width] {
				row[x] = int32(v) - middle
			}
		}
		clear(row[p.width:])
	}
	clear(data[p.height*p.stride:])
}

// decompose calculates the wavelet transform.
//
// Parameters:
//   - w: the transform. The function does its steps in the opposite direction.
func (p *coderPlane) decompose(w *wavelet) {
	for i := range p.levels {
		p.coefficients.decomposeLevel(w, p.layout.width>>i, p.layout.height>>i, p.stride<<i)
	}
}

// decomposeLevel calculates one level of the transform. It does all steps for some rows and then goes to the subsequent rows, because
// these rows are then in the cache.
//
// Parameters:
//   - w: the transform. It has a step for the high frequencies after a step for the low frequencies.
//   - width, height: the size of the level.
//   - stride: the distance between two rows.
func (c *coefficients[T]) decomposeLevel(w *wavelet, width, height, stride int) {
	const ahead = 4 // The number of rows after a high frequency that its step needs, with this row.
	n := &c.vertical
	run := choose[T, lift[T]](liftWords.Best, liftLongs.Best)
	row := func(y int) []T { return c.data[nearestRow(y, height)*stride:][:width] }
	ready := 0
	for y := 1; y < height+2; y += 2 {
		for ; ready < min(y+ahead, height); ready++ {
			c.decomposeRow(w, row(ready))
		}
		// The step for the low frequencies changes the values that the step for the subsequent high frequency does not need.
		for i, at := range [2]int{y, y - 3} {
			if at < 0 || at >= height {
				continue
			}
			s := &w.steps[1-i]
			t := s.opposite()
			for j := range (s.reach + 1) / 2 {
				n[j] = [2][]T{row(at - 2*j - 1), row(at + 2*j + 1)}
			}
			if s.isSingle {
				n[0] = [2][]T{row(at ^ 1), row(at ^ 1)}
			}
			run(row(at), n, &t, coefficientBits[T]())
		}
	}
}

// opposite returns the filter that removes the effect of a step.
func (s *lifting) opposite() taps {
	t := s.taps
	t.isNegative = !t.isNegative
	return t
}

// decomposeRow calculates the horizontal direction of the transform for one row.
//
// Parameters:
//   - w: the transform.
//   - row: the pixels. The function replaces them with the low frequencies and then the high frequencies.
func (c *coefficients[T]) decomposeRow(w *wavelet, row []T) {
	half := len(row) / 2
	low, high := c.spare[0][maxReach:][:half], c.spare[1][maxReach:][:half]
	for i := range low {
		pair := row[2*i:][:2]
		low[i], high[i] = int32(pair[0])<<w.shift, int32(pair[1])<<w.shift
	}
	for i := len(w.steps) - 1; i >= 0; i-- {
		t := w.steps[i].opposite()
		c.liftParts(&w.steps[i], &t, half)
	}
	for i, v := range low {
		row[i], row[half+i] = T(v), T(high[i])
	}
}
