// Chinese AVS video decoder
// Copyright (c) 2006  Stefan Gehrer <stefan.gehrer@gmx.de>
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

// Ported to Go from libavcodec/cavsdec.c and libavcodec/cavs.c in FFmpeg 9.1.

// Package cavs has the decoder and the parser for Chinese AVS video (AVS1-P2). The codec is similar to H.264, but its smallest block
// has 8x8 pixels.
package cavs

import (
	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	avcodec.RegisterDecoder(&avcodec.DecoderDescriptor{
		Descriptor: avcodec.Descriptor{
			Name: "cavs", LongName: "Chinese AVS (Audio Video Standard) (AVS1-P2, JiZhun profile)", ID: "cavs", Type: avcodec.Video,
		},
		New: func(stream *avcodec.Parameters, _ *avutil.Options) (avcodec.Decoder, error) {
			d := &decoder{Base: picture.NewBase(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatYUV420P
			d.current, d.references = &d.pictures[0], [2]*reference{&d.pictures[1], &d.pictures[2]}
			return d, nil
		},
	})
}

// These are the start codes.
const (
	codeLastSlice = 0x1AF
	codeSequence  = 0x1B0
	codeIntra     = 0x1B3 // An I-picture.
	codeInter     = 0x1B6 // A P-picture or a B-picture.
)

// mainProfile is the number of the profile that the decoder supports. Its name is Jizhun.
const mainProfile = 0x20

// macroblockSize is the number of columns and rows in a macroblock.
const macroblockSize = 16

// reference is a picture that can predict other pictures.
type reference struct {
	picture.Timed
	planes [3]blocks.Plane
	order  int // The position in the display order. It has 9 bits.
}

// sequence has the data from the header of a sequence.
type sequence struct {
	profile       int
	width, height int
	rate          avutil.Rational
	lowDelay      bool // There are no B-pictures.
}

// read reads the header.
//
// Parameters:
//   - r: the data after the start code.
func (s *sequence) read(r *bitio.Reader) {
	s.profile = int(r.Bits(8))
	r.Skip(8 + 1) // The level, and if all pictures are progressive.
	s.width, s.height = int(r.Bits(14)), int(r.Bits(14))
	r.Skip(2 + 3 + 4) // The format of the chroma, the precision and the shape of the pixels.
	code := r.Bits(4)
	if code == 0 || code > 13 {
		code = 1
	}
	s.rate = mpegvideo.FrameRates[code]
	r.Skip(18 + 1 + 12) // The bit rate.
	s.lowDelay = r.Flag()
}

// header has the data from the header of a picture.
type header struct {
	kind          avutil.PictureType
	isProgressive bool
	isFrame       bool // The picture has no separate fields.
	isQuantizerFixed,
	isLastReference, // All vectors of a P-picture use the last reference.
	hasSkipCounts, // There is a number of macroblocks without data. If not, each macroblock has a type.
	isFilterOff bool
	strengthOffset, flatOffset int // The changes of the quantizer for the limits of the loop filter.
}

// decoder decodes a stream.
type decoder struct {
	picture.Base
	sequence
	header
	pictures          [3]reference
	current           *reference
	references        [2]*reference // The last reference in the stream is first.
	hasKey            bool          // There was an I-picture.
	isNewRevision     bool          // The stream is not from the first encoder, which used different rules.
	distances         [2]int        // The distance between the current picture and each reference in the display order.
	mbWidth, mbHeight int

	r bitio.Reader
	macroblock
	motionState
	intraState
	residualState

	quantizer      int
	hasQuantizer   bool    // The quantizer is the same for all macroblocks in the slice.
	leftQuantizer  int     // The quantizer of the macroblock to the left.
	aboveQuantizer []uint8 // The quantizers of the row above.

	spare  []byte // Memory for blocks that are partially outside of the reference.
	second []byte // Memory for the prediction from the second reference.
}

// macroblock is the position of the current macroblock.
type macroblock struct {
	x, y      int
	index     int
	neighbors neighbor
	pixels    [3]int // The position of the first pixel in each plane.
}

// neighbor is a set of the macroblocks that the current one can use.
type neighbor uint8

const (
	hasLeft neighbor = 1 << iota
	hasAbove
	hasAboveRight
	hasAboveLeft
)

// Close implements [avcodec.Closer].
func (d *decoder) Close() {
	for i := range d.pictures {
		d.pictures[i].Set(nil, nil)
	}
}

// Decode implements [avcodec.Decoder].
func (d *decoder) Decode(packet *avcodec.Packet, emit func(*avutil.Frame) error) error {
	if packet == nil {
		if d.lowDelay {
			return nil
		}
		defer d.references[0].Set(nil, nil)
		return d.Show(&d.references[0].Timed, avutil.NoTimestamp, emit)
	}
	var shown *reference // Only the last picture in a packet is visible.
	pictures := 0
	state := uint32(1<<32 - 1)
	for at := 0; ; {
		var used int
		used, state = avcodec.NextCode(packet.Data[at:], state)
		if at += used; state&0xFFFFFE00 != 0 || at == len(packet.Data) {
			break
		}
		d.r = bitio.NewReader(packet.Data[at:])
		switch state {
		case codeSequence:
			// As in FFmpeg, the decoder ignores a header that is not correct.
			_ = d.startSequence()
		case codeIntra, codeInter:
			if state == codeIntra && !d.hasKey {
				d.references[0].Set(nil, nil)
				d.references[1].Set(nil, nil)
				d.hasKey = true
			}
			if pictures++; pictures > 2 {
				return picture.Invalid("number of pictures in a packet")
			}
			if shown = nil; !d.hasKey {
				continue
			}
			if err := d.decodePicture(state == codeInter, packet); err != nil {
				continue // As in FFmpeg, there is no picture, and the next one in the packet can be correct.
			}
			shown = d.current
			if d.kind != avutil.PictureB {
				d.references[0], d.references[1], d.current = d.current, d.references[0], d.references[1]
				if shown = d.references[0]; !d.lowDelay {
					shown = d.references[1]
				}
			}
		}
	}
	if shown == nil {
		return nil
	}
	return d.Show(&shown.Timed, packet.DTS, emit)
}

// startSequence reads the header of a sequence.
func (d *decoder) startSequence() error {
	var s sequence
	s.read(&d.r)
	if s.profile != mainProfile {
		return picture.Unsupported("profile")
	}
	if d.width|d.height != 0 && (d.width != s.width || d.height != s.height) {
		return picture.Unsupported("change of the size")
	}
	if s.width == 0 || s.height == 0 {
		return picture.Invalid("size")
	}
	d.lowDelay = s.lowDelay
	if err := avutil.CheckImageSize(s.width, s.height); err != nil {
		return err
	}
	isFirst := d.width == 0
	d.sequence = s
	d.Stream.Width, d.Stream.Height, d.Stream.FrameRate = s.width, s.height, s.rate
	if !isFirst {
		return nil
	}
	d.mbWidth, d.mbHeight = (s.width+macroblockSize-1)/macroblockSize, (s.height+macroblockSize-1)/macroblockSize
	d.aboveQuantizer = make([]uint8, d.mbWidth)
	d.motionState.setSize(d.mbWidth, d.mbHeight)
	d.intraState.setSize(d.mbWidth)
	return nil
}

// readHeader reads the header of a picture.
//
// Parameters:
//   - isInter: the picture has the start code of P-pictures and B-pictures.
func (d *decoder) readHeader(isInter bool) error {
	r := &d.r
	r.Skip(16) // The delay of the input buffer.
	h := header{kind: avutil.PictureI}
	if isInter {
		types := [4]avutil.PictureType{avutil.PictureI, avutil.PictureP, avutil.PictureB, avutil.PictureUnknown}
		h.kind = types[r.Bits(2)]
		if h.kind == avutil.PictureUnknown {
			return picture.Invalid("type of picture")
		}
		if d.references[0].Frame == nil || d.references[1].Frame == nil && h.kind == avutil.PictureB {
			return picture.Invalid("order of the pictures, because a reference is absent")
		}
	} else {
		if r.Flag() {
			r.Skip(24) // The time code.
		}
		// The first encoder made only progressive pictures with B-pictures. The bits for the order and the number of the fields must
		// then be zero. If not, the header has one more bit.
		if d.lowDelay || r.Peek(9)&1 == 0 || r.Peek(11)&3 != 0 {
			d.isNewRevision = true
		}
		if d.isNewRevision {
			r.Skip(1)
		}
	}
	if r.Left() < 23 {
		return errEnd
	}
	d.current.order = int(r.Bits(8)) * 2
	if err := d.setDistances(h.kind); err != nil {
		return err
	}
	if d.lowDelay {
		readCode(r, 0) // The number of checks of the input buffer.
	}
	h.isProgressive = r.Flag()
	h.isFrame = h.isProgressive || r.Flag()
	if !h.isFrame && isInter {
		r.Skip(1) // The advanced prediction is off.
	}
	r.Skip(2) // The order of the fields, and if there is a repeated field.
	h.isQuantizerFixed = r.Flag()
	d.hasQuantizer, d.quantizer = h.isQuantizerFixed, int(r.Bits(6))
	h.isLastReference, h.hasSkipCounts = d.isLastReference, d.hasSkipCounts
	if h.kind == avutil.PictureI {
		if !h.isFrame {
			r.Skip(1)
		}
		r.Skip(4)
	} else {
		if h.kind != avutil.PictureB || !h.isFrame {
			h.isLastReference = r.Flag()
		}
		r.Skip(4)
		h.hasSkipCounts = r.Flag()
	}
	h.isFilterOff = r.Flag()
	if !h.isFilterOff && r.Flag() {
		h.strengthOffset, h.flatOffset = int(readSigned(r)), int(readSigned(r))
	}
	d.header = h
	if max(h.strengthOffset, -h.strengthOffset, h.flatOffset, -h.flatOffset) > 64 {
		return picture.Invalid("offset of the loop filter")
	}
	return nil
}

// decodePicture decodes one picture into the current picture.
//
// Parameters:
//   - isInter: refer to [decoder.readHeader].
//   - packet: the packet of the picture.
func (d *decoder) decodePicture(isInter bool, packet *avcodec.Packet) error {
	if d.width == 0 {
		return picture.Invalid("order of the data, because there is no sequence header")
	}
	if err := d.readHeader(isInter); err != nil {
		return err
	}
	f, err := d.NewBlockFrame(d.width, d.height)
	if err != nil {
		return err
	}
	d.current.Set(f, packet)
	f.Picture = d.kind
	for i := range d.current.planes {
		shift := min(i, 1)
		d.current.planes[i] = blocks.Plane{
			Pix: f.Data[i], Stride: f.Linesize[i], Width: macroblockSize * d.mbWidth >> shift, Height: macroblockSize * d.mbHeight >> shift,
		}
	}
	const rows = macroblockSize + 5 // The largest filter reads five more rows.
	if size := rows * f.Linesize[0]; len(d.spare) != size {
		d.spare, d.second = make([]byte, size), make([]byte, size)
	}
	d.macroblock = macroblock{}
	d.startMotion()
	d.clearLeftModes()
	skipped := -1 // The number of macroblocks without data before the next one with data.
	for {
		if d.findSlice() {
			skipped = -1
		}
		if err := d.decodeMacroblock(&skipped); err != nil {
			return err
		}
		if !d.nextMacroblock() {
			return nil
		}
	}
}

// findSlice reads the header of a slice, if there is one at the start of a row of macroblocks. The result is true if there is a new
// slice.
func (d *decoder) findSlice() bool {
	if d.x != 0 {
		return false
	}
	r := &d.r
	spare := -r.Position() & 7
	if spare == 0 && r.Peek(8) == 0x80 {
		spare = 8 // This byte fills the space.
	}
	if r.Peek(24+spare)&0xFFFFFF != 1 {
		return false
	}
	r.Skip(24 + spare)
	row := int(r.Bits(8))
	if row >= d.mbHeight {
		return false
	}
	d.y, d.index = row, row*d.mbWidth
	d.neighbors &^= hasAbove | hasAboveRight
	if !d.isQuantizerFixed {
		d.hasQuantizer, d.quantizer = r.Flag(), int(r.Bits(6))
	}
	if d.kind != avutil.PictureI || !d.isFrame && d.y >= d.mbWidth/2 {
		r.Skip(1) // The weighted prediction, which FFmpeg ignores.
	}
	return true
}

// errEnd shows that the picture has not sufficient data.
var errEnd = picture.Invalid("size of the picture")

// decodeMacroblock decodes the next macroblock.
//
// Parameters:
//   - skipped: the number of macroblocks without data before the next one with data. It is negative if the number comes next in the
//     stream.
func (d *decoder) decodeMacroblock(skipped *int) error {
	if d.kind == avutil.PictureI {
		return d.decodeIntra(-1)
	}
	first, last, decode := kindSkipped, kindQuarters, d.decodeInter
	if d.kind == avutil.PictureB {
		first, last, decode = kindBothSkipped, kindBothQuarters, d.decodeBoth
	}
	if d.hasSkipCounts {
		if *skipped < 0 {
			if d.r.Left() < 1 {
				return errEnd
			}
			if *skipped = readCode(&d.r, 0); *skipped < 0 {
				return errCode
			}
		}
		if *skipped--; *skipped >= 0 {
			return decode(first)
		}
		first++
	}
	if d.r.Left() < 1 {
		return errEnd
	}
	code := readCode(&d.r, 0)
	if code < 0 {
		return errCode
	}
	if t := int(first) + code; t > int(last) {
		return d.decodeIntra(t - int(last) - 1)
	}
	return decode(first + kind(code))
}

// nextMacroblock goes to the next macroblock. The result is false at the end of the picture.
func (d *decoder) nextMacroblock() bool {
	d.neighbors |= hasLeft
	d.keepVectors(d.x)
	d.index++
	d.x++
	for i := range d.pixels {
		d.pixels[i] += macroblockSize >> min(i, 1)
	}
	if d.x < d.mbWidth {
		return true
	}
	d.neighbors = hasAbove | hasAboveRight
	d.clearLeftModes()
	d.clearLeftVectors()
	d.x = 0
	d.y++
	for i := range d.pixels {
		d.pixels[i] = d.y * macroblockSize >> min(i, 1) * d.current.planes[i].Stride
	}
	return d.y < d.mbHeight
}
