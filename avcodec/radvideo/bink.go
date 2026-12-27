// Bink video decoder
// Copyright (c) 2009 Konstantin Shishkov
// Copyright (C) 2011 Peter Ross <pross@xvid.org>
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

// Ported to Go from libavcodec/bink.c in FFmpeg 9.1.

package radvideo

import (
	"encoding/binary"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// The types of the blocks.
const (
	skipBlock    = iota
	largeBlock   // The block has 16x16 pixels, and a second type.
	moveBlock    // The pixels come from the last picture.
	runBlock     // The block has runs of equal pixels.
	residueBlock // A copy from the last picture and some differences.
	intraBlock   // The block has coefficients.
	fillBlock
	interBlock // A copy from the last picture and coefficients.
	patternBlock
	rawBlock
)

// blockSize is the number of rows and columns in a block.
const blockSize = 8

// oldBlocks converts the types of the version b.
var oldBlocks = [...]byte{skipBlock, runBlock, intraBlock, residueBlock, interBlock, fillBlock, patternBlock, moveBlock, rawBlock}

// factors has the factors of the coefficients, for blocks without a vector and for blocks with a vector.
type factors struct{ intra, inter *[16][64]int32 }

// oldFactors returns the factors for the version b.
var oldFactors = sync.OnceValue(func() factors {
	f := factors{new([16][64]int32), new([16][64]int32)}
	for k, position := range binkScan {
		for j := range 16 {
			scale := oldScale[position] * oldFractions[0][j]
			divisor := oldFractions[1][j] << 18
			f.intra[j][k] = int32(int64(oldIntraSeed[position]) * scale / divisor)
			f.inter[j][k] = int32(int64(oldInterSeed[position]) * scale / divisor)
		}
	}
	return f
})

// bink decodes the Bink format.
type bink struct {
	picture.Kept               // Only the version b changes the previous picture.
	last         *avutil.Frame // The last picture for the other versions, or nil.
	version      byte
	hasAlpha     bool
	isStarted    bool // There was a picture.
	bundles      *bundles
	factors      factors
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "binkvideo", Name: "binkvideo", LongName: "Bink video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) { return newBink(stream) })
}

// newBink starts the decoder.
//
// Parameters:
//   - stream: the parameters of the stream.
func newBink(stream *avcodec.Parameters) (picture.Reader, error) {
	const flagAlpha = 1 << 20
	if len(stream.Extradata) < 4 {
		return nil, picture.Invalid("size of the header")
	}
	if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
		return nil, err
	}
	d := &bink{Kept: picture.NewKept(stream), version: byte(stream.Tag >> 24)}
	d.Rows = 32 // A block with 16x16 pixels can be partially after the last row.
	d.hasAlpha = binary.LittleEndian.Uint32(stream.Extradata)&flagAlpha != 0
	if d.Stream.PixelFormat = avutil.PixelFormatYUV420P; d.hasAlpha {
		d.Stream.PixelFormat = avutil.PixelFormatYUVA420P
	}
	if d.Stream.Color.Range = avutil.RangeLimited; d.version == 'k' {
		d.Stream.Color.Range = avutil.RangeFull
	}
	sequence := []int{blockTypes, largeTypes, blockColors, patterns, moveX, moveY, intraDC, interDC, runLengths}
	d.factors = factors{&intraFactors, &interFactors}
	if d.isOld() {
		sequence, d.factors = nil, oldFactors()
		for _, v := range oldValues {
			sequence = append(sequence, v.kind)
		}
	}
	d.bundles = newBundles((stream.Width+7)/blockSize*((stream.Height+7)/blockSize), sequence)
	return d, nil
}

// isOld tells if the stream has the version b, or a version before it.
func (d *bink) isOld() bool { return d.version <= 'b' }

// Close implements [avcodec.Closer].
func (d *bink) Close() {
	if d.last != nil {
		d.last.Release()
		d.last = nil
	}
	d.Kept.Close()
}

// Flush implements [avcodec.Flusher].
func (d *bink) Flush() { d.isStarted = false }

// ReadPicture implements [picture.Reader].
func (d *bink) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	var f *avutil.Frame
	var err error
	if d.isOld() {
		f, err = d.Previous()
	} else {
		f, err = d.NewPaddedFrame(d.Rows)
	}
	if err != nil {
		return nil, err
	}
	r := bitio.NewLittleReader(packet.Data)
	d.bundles.LittleReader = &r
	if !d.readPlanes(f, &r) {
		if !d.isOld() {
			f.Release()
		}
		return nil, picture.Invalid("data of the picture")
	}
	if d.isOld() {
		return d.Show()
	}
	if d.last != nil {
		d.last.Release()
	}
	d.last = f.Share()
	return f, nil
}

// readPlanes reads all planes. It returns false if the data is not correct.
//
// Parameters:
//   - f: the picture.
//   - r: the packet.
func (d *bink) readPlanes(f *avutil.Frame, r *bitio.LittleReader) bool {
	hasSizes := d.version >= 'i' // The planes have a size of 32 bits, which the decoder does not need.
	if d.hasAlpha {
		if hasSizes {
			r.Skip(32)
		}
		if !d.readPlane(f, r, 3, false) {
			return false
		}
	}
	if hasSizes {
		r.Skip(32)
	}
	isFirst := !d.isStarted
	d.isStarted = true
	for i := range 3 {
		number := i
		if i > 0 && d.version >= 'h' {
			number = 3 - i
		}
		if !d.readPlane(f, r, number, isFirst) {
			return false
		}
		if r.Left() <= 0 {
			break
		}
	}
	return true
}
