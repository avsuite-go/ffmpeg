// Decoder for Dirac and VC-2
// Copyright (C) 2007 Marco Gerards <marco@gnu.org>
// Copyright (C) 2009 David Conrad
// Copyright (C) 2011 Jordi Ortiz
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

// Ported to Go from libavcodec/diracdec.c in FFmpeg 9.1.

package dirac

import (
	"encoding/binary"
	"fmt"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "dirac", LongName: "BBC Dirac VC-2", ID: ID, Type: avcodec.Video, Options: []string{"threads"},
		},
		New: func(stream *avcodec.Parameters, options *avutil.Options) (avcodec.Decoder, error) {
			return &decoder{Base: picture.NewBase(stream), threads: picture.ReadThreads(options), next: -1}, nil
		},
	})
}

const (
	unitHeader    = 13 // The number of bytes in the header of a data unit: the start code, the type, and the distances to its neighbors.
	maxReferences = 8
	maxDelayed    = 5
)

// These are the types of data units. A type with the bit unitPicture is a picture.
const (
	unitSequence  = 0x00
	unitPicture   = 0x08
	unitEnd       = 0x10
	unitAuxiliary = 0x20
)

// reference is a decoded picture.
type reference struct {
	picture.Timed
	number      uint32 // The position in the display order.
	isReference bool   // Other pictures can use it.
	isDelayed   bool   // The decoder did not show it yet.
	planes      [3]halfPlanes
}

// plane has the data for one plane of the current picture.
type plane struct {
	layout
	store
	compensator
	visibleWidth, visibleHeight int
}

// decoder decodes a stream.
type decoder struct {
	picture.Base
	threads picture.Threads
	r       bitio.Reader // The data unit.
	data    []byte       // The data unit and the other units after it.

	header         SequenceHeader
	hasHeader      bool
	isOldEncoder   bool // The encoder did not write the change of the quantizer if a band has only one block.
	shiftX, shiftY uint
	planes         [3]plane

	pictures []*reference // All pictures in the memory.
	unused   []*reference // Old pictures. The decoder uses their memory again.
	kept     []*reference // The pictures that others can use.
	delayed  []*reference
	next     int64 // The number of the next picture to show. It is -1 at the start.
	current  *reference
	used     [2]*reference // The references of the current picture.

	unit
	transform
	prediction prediction
	motion     motionReader

	blockColumns, blockRows int
	slices                  []slice
}

// unit has the properties of the current picture that are in the type of the data unit.
type unit struct {
	references    int
	hasArithmetic bool
	hasSlices     bool
	isHighQuality bool // The slices have the high-quality syntax, and not the low-delay syntax.
	hasPrediction bool // The coefficients of the lowest frequencies are differences from their neighbors.
}

// transform has the parameters of the coefficients. They stay the same if a picture does not change them.
type transform struct {
	wavelet int
	levels  int
	isEmpty bool // There are no coefficients.

	// These parameters are for the core syntax.
	codeBlocks         [maxLevels + 1][2]int // The number of columns and rows of blocks in the bands of each level.
	hasBlockQuantizers bool

	// These parameters are for slices.
	columns, rows int
	matrix        [maxLevels][orientations]uint8 // The changes of the quantizer.
	sliceBytes    struct{ num, den int64 }       // The average size of a slice.
	prefixBytes   int
	sizeScale     uint32
}

// Close implements [avcodec.Closer].
func (d *decoder) Close() { d.reset() }

// reset removes all pictures.
func (d *decoder) reset() {
	for _, p := range d.pictures {
		p.Set(nil, nil)
	}
	d.pictures, d.kept, d.delayed, d.current, d.hasHeader = nil, nil, nil, nil, false
}

// removeUnused removes the pictures that the decoder does not need.
func (d *decoder) removeUnused() {
	left := d.pictures[:0]
	for _, p := range d.pictures {
		if p.isReference || p.isDelayed {
			left = append(left, p)
			continue
		}
		p.Set(nil, nil)
		d.unused = append(d.unused, p)
	}
	d.pictures = left
}

// newPicture allocates a picture.
//
// Parameters:
//   - packet: the packet of the picture, or nil.
func (d *decoder) newPicture(packet *avcodec.Packet) (*reference, error) {
	if len(d.pictures) == maxReferences+maxDelayed+1 {
		return nil, picture.Invalid("number of pictures")
	}
	f, err := d.NewBlockFrame(d.header.Width, d.header.Height)
	if err != nil {
		return nil, err
	}
	p := new(reference)
	if n := len(d.unused); n > 0 {
		p, d.unused = d.unused[n-1], d.unused[:n-1]
	}
	p.isReference, p.isDelayed, p.number = false, false, 0
	p.Set(f, packet)
	for i := range p.planes {
		p.planes[i].set(f, i, d.planes[i].visibleWidth, d.planes[i].visibleHeight)
	}
	d.pictures = append(d.pictures, p)
	return p, nil
}

// remove removes the picture with a number from a list. The result is nil if there is no such picture.
//
// Parameters:
//   - list: the list.
//   - number: the number.
func remove(list *[]*reference, number uint32) *reference {
	for i := len(*list) - 1; i >= 0; i-- {
		if p := (*list)[i]; p.number == number {
			*list = append((*list)[:i], (*list)[i+1:]...)
			return p
		}
	}
	return nil
}

// first returns the lowest number in a list that is not empty.
//
// Parameters:
//   - list: the list.
func first(list []*reference) uint32 {
	lowest := list[0].number
	for _, p := range list {
		lowest = min(lowest, p.number)
	}
	return lowest
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	d.removeUnused()
	d.current = nil
	if packet == nil {
		for len(d.delayed) > 0 {
			if err := d.showDelayed(first(d.delayed), avutil.NoTimestamp, emit); err != nil {
				return err
			}
		}
		return nil
	}
	data := packet.Data
	for at := 0; at+unitHeader < len(data); {
		if string(data[at:at+4]) != "BBCD" {
			at++
			continue
		}
		size := int(binary.BigEndian.Uint32(data[at+5:]))
		if size == 0 || size > len(data)-at {
			at += 4
			continue
		}
		if err := d.readUnit(data[at:], size, packet); err != nil {
			return err
		}
		at += size
	}
	p := d.current
	if p == nil {
		return nil
	}
	switch number := int64(p.number); {
	case number == d.next:
		d.next++
		return d.Show(&p.Timed, packet.DTS, emit)
	case number > d.next:
		p.isDelayed = true
		show := uint32(d.next)
		isReady := false
		for _, other := range d.delayed {
			isReady = isReady || other.number == show
		}
		if !isReady && len(d.delayed) == maxDelayed {
			show, isReady = first(d.delayed), true // There are too many pictures.
		}
		d.delayed = append(d.delayed, p)
		if isReady {
			d.next = int64(show) + 1
			return d.showDelayed(show, packet.DTS, emit)
		}
	}
	return nil
}

// showDelayed gives a picture to the user that was not the next one before.
//
// Parameters:
//   - number: the number of the picture.
//   - time, emit: refer to [picture.Base.Show].
func (d *decoder) showDelayed(number uint32, time int64, emit func(*avutil.Frame) error) error {
	p := remove(&d.delayed, number)
	p.isDelayed = false
	return d.Show(&p.Timed, time, emit)
}

// readUnit reads a data unit.
//
// Parameters:
//   - data: the data from the start of the unit. There can be other units after it.
//   - size: the number of bytes in the unit.
//   - packet: the packet of the unit.
func (d *decoder) readUnit(data []byte, size int, packet *avcodec.Packet) error {
	if size < unitHeader {
		return picture.Invalid("size of a data unit")
	}
	kind := data[4]
	content := data[unitHeader:size]
	switch {
	case kind == unitSequence:
		return d.startSequence(content)
	case kind == unitEnd:
		d.reset()
	case kind == unitAuxiliary:
		var major, minor, patch int
		if len(content) > 0 && content[0] == 1 {
			if n, _ := fmt.Sscanf(string(content[1:]), "Schroedinger %d.%d.%d", &major, &minor, &patch); n == 3 {
				d.isOldEncoder = d.isOldEncoder || major == 1 && minor == 0 && patch <= 7
			}
		}
	case kind&unitPicture != 0:
		if !d.hasHeader {
			return picture.Invalid("order of the data, because there is no sequence header")
		}
		d.r, d.data = bitio.NewReader(content), data[unitHeader:]
		return d.readPicture(kind, packet)
	}
	return nil
}

// startSequence reads the header of a sequence. If there already is a header, the function ignores this one.
//
// Parameters:
//   - data: the header.
func (d *decoder) startSequence(data []byte) error {
	if d.hasHeader {
		return nil
	}
	h, err := ReadSequenceHeader(data)
	if err != nil {
		return err
	}
	if err := avutil.CheckImageSize(h.Width, h.Height); err != nil {
		return err
	}
	s := &d.Stream
	s.Width, s.Height, s.PixelFormat, s.Color, s.FrameRate = h.Width, h.Height, h.PixelFormat, h.Color, h.FrameRate
	s.Profile, s.Level = avcodec.KnownGrade(h.Profile), avcodec.KnownGrade(h.Level)
	s.SampleAspect = avutil.Rational{}
	if avutil.CheckAspect(h.Width, h.Height, h.Aspect) == nil {
		s.SampleAspect = h.Aspect
	}
	format := h.PixelFormat.Descriptor()
	d.header, d.hasHeader = h, true
	d.shiftX, d.shiftY = uint(format.ChromaShiftX), uint(format.ChromaShiftY)
	for i := range d.planes {
		width, height := h.Width, h.Height
		if i > 0 {
			width, height = width>>d.shiftX, height>>d.shiftY
		}
		p := &d.planes[i]
		p.visibleWidth, p.visibleHeight = width, height
		if h.BitDepth > 8 {
			p.store = newStore[int32](width, height)
		} else {
			p.store = newStore[int16](width, height)
		}
	}
	return nil
}

// readPicture decodes a picture.
//
// Parameters:
//   - kind: the type of the data unit.
//   - packet: the packet of the picture.
func (d *decoder) readPicture(kind uint8, packet *avcodec.Packet) error {
	d.unit = unit{
		references:    int(kind & 3),
		hasArithmetic: kind&0x48 == 0x08,
		hasSlices:     kind&0x88 == 0x88,
		isHighQuality: kind&0xF8 == 0xE8,
		hasPrediction: kind&0x28 == 0x08,
	}
	if d.references > 2 {
		return picture.Invalid("number of references")
	}
	isLowDelay := kind&0xF8 == 0xC8 || d.header.Minor == 2 && kind == 0x88
	if d.hasSlices && !d.isHighQuality && !isLowDelay {
		return picture.Invalid("type of a picture")
	}
	if d.references > 0 && d.header.BitDepth > 8 {
		return picture.Unsupported("prediction with more than 8 bits for each pixel")
	}
	p, err := d.newPicture(packet)
	if err != nil {
		return err
	}
	d.current = p
	p.isReference = kind&0x0C == 0x0C
	p.Frame.Key = d.references == 0
	p.Frame.Picture = [...]avutil.PictureType{avutil.PictureI, avutil.PictureP, avutil.PictureB}[d.references]
	if err := d.readPictureHeader(); err != nil {
		return err
	}
	return d.drawPicture()
}

// readPictureHeader reads the data before the coefficients of a picture.
func (d *decoder) readPictureHeader() error {
	r, p := &d.r, d.current
	p.number = r.Bits(32)
	if d.next < 0 {
		d.next = int64(p.number)
	}
	for i := range d.references {
		if err := d.findReference(i, p.number+uint32(d.readSigned())); err != nil {
			return err
		}
	}
	if p.isReference {
		if old := p.number + uint32(d.readSigned()); old != p.number {
			if q := remove(&d.kept, old); q != nil {
				q.isReference = false
			}
		}
		if len(d.kept) == maxReferences {
			remove(&d.kept, d.kept[0].number).isReference = false
		}
		d.kept = append(d.kept, p)
	}
	if d.references > 0 {
		if err := d.readPrediction(); err != nil {
			return err
		}
		if err := d.readMotion(); err != nil {
			return err
		}
	}
	if err := d.readTransform(); err != nil {
		return err
	}
	for i := range d.planes {
		p := &d.planes[i]
		p.setSize(p.visibleWidth, p.visibleHeight, d.levels)
	}
	return nil
}

// findReference selects the picture with the nearest number. If there are no pictures, the function makes one.
//
// Parameters:
//   - i: the index of the reference.
//   - number: the number of the picture.
func (d *decoder) findReference(i int, number uint32) error {
	d.used[i] = nil
	nearest := int64(1 << 62)
	for _, p := range d.kept {
		distance := int64(p.number) - int64(number)
		if distance = max(distance, -distance); distance < nearest {
			d.used[i], nearest = p, distance
		}
	}
	if d.used[i] != nil {
		return nil
	}
	p, err := d.newPicture(nil)
	if err != nil {
		return err
	}
	for i := range p.planes {
		clear(p.planes[i].planes[0].Pix)
	}
	d.used[i] = p
	return nil
}

// readTransform reads the parameters of the coefficients.
func (d *decoder) readTransform() error {
	r, t := &d.r, &d.transform
	r.Align()
	if t.isEmpty = d.references > 0 && r.Flag(); t.isEmpty {
		return nil
	}
	index := r.Interleaved()
	if index >= uint32(len(wavelets)) {
		return picture.Invalid("type of the wavelet")
	}
	t.wavelet = int(index)
	levels := r.Interleaved()
	if levels < 1 || levels > maxLevels {
		return picture.Invalid("number of levels")
	}
	if t.levels = int(levels); d.hasSlices {
		return d.readSliceParameters()
	}
	if !r.Flag() {
		for i := range t.levels + 1 {
			t.codeBlocks[i] = [2]int{1, 1}
		}
		return nil
	}
	for i := range t.levels + 1 {
		shift := t.levels - i
		for j, limit := range [2]int{d.header.Width >> shift, d.header.Height >> shift} {
			count := r.Interleaved()
			if count < 1 || int64(count) > int64(limit) {
				return picture.Invalid("number of blocks in a band")
			}
			t.codeBlocks[i][j] = int(count)
		}
	}
	mode := r.Interleaved()
	if mode > 1 {
		return picture.Invalid("mode of the quantizers")
	}
	t.hasBlockQuantizers = mode == 1
	return nil
}

// readSliceParameters reads the parameters for coefficients in slices.
func (d *decoder) readSliceParameters() error {
	r, t := &d.r, &d.transform
	columns, rows := r.Interleaved(), r.Interleaved()
	if columns == 0 || rows == 0 || columns > uint32(d.header.Width) || rows > uint32(d.header.Height) {
		t.columns, t.rows = 0, 0
		return picture.Invalid("number of slices")
	}
	t.columns, t.rows = int(columns), int(rows)
	first, second := r.Interleaved(), r.Interleaved()
	if d.isHighQuality {
		if first >= (1<<31-1)/8 {
			return picture.Invalid("size of a slice")
		}
		t.prefixBytes, t.sizeScale = int(first), second
	} else {
		if t.sliceBytes.num, t.sliceBytes.den = int64(int32(first)), int64(int32(second)); t.sliceBytes.den <= 0 {
			return picture.Invalid("size of a slice")
		}
	}
	if r.Flag() {
		for level := range t.levels {
			for i := min(level, 1); i < orientations; i++ {
				t.matrix[level][i] = uint8(r.Interleaved())
			}
		}
		return nil
	}
	if t.levels > len(matrices[0]) {
		return picture.Invalid("number of levels, because there is no table for the quantizers")
	}
	for level := range t.levels {
		for i, v := range matrices[t.wavelet][level] {
			if t.wavelet == 3 {
				v += uint8(4 * (t.levels - 1 - level)) // The Haar transform without a shift has larger coefficients.
			}
			t.matrix[level][i] = v
		}
	}
	return nil
}

// drawPicture reads the coefficients and calculates the pixels. The planes are independent.
func (d *decoder) drawPicture() error {
	hasCoefficients := !d.isEmpty
	if !d.isHighQuality && (d.hasSlices || hasCoefficients) {
		for i := range d.planes {
			d.planes[i].clear(&d.planes[i].layout)
		}
	}
	if d.hasSlices && hasCoefficients {
		if err := d.readSlices(); err != nil {
			return err
		}
	}
	if !d.hasSlices && hasCoefficients {
		for i := range d.planes {
			if err := d.readBandHeaders(&d.planes[i]); err != nil {
				return err
			}
		}
	}
	var errs [3]error
	d.threads.Each(len(d.planes), func(i int) { errs[i] = d.drawPlane(i) })
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// drawPlane calculates the pixels of a plane.
//
// Parameters:
//   - i: the index of the plane.
func (d *decoder) drawPlane(i int) error {
	p, f := &d.planes[i], d.current.Frame
	if !d.hasSlices && !d.isEmpty {
		if err := d.readCore(p); err != nil {
			return err
		}
	}
	w := &wavelets[d.wavelet]
	if d.references > 0 {
		p.compose(w, &p.layout, p.visibleHeight)
		d.compensate(i, f.Data[i], f.Linesize[i])
		return nil
	}
	p.compose(w, &p.layout, pad(p.visibleHeight, 4))
	p.put(f.Data[i], f.Linesize[i], p.visibleWidth, p.visibleHeight, p.stride, d.header.BitDepth)
	return nil
}
