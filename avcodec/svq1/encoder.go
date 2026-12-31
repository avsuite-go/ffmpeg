// Sorenson Video 1 encoder
// Copyright (c) 2004 Mike Melanson <melanson@pcisys.net>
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

// Ported to Go from libavcodec/svq1enc.c in FFmpeg 9.1.

package svq1

import (
	"math"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegenc"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: "svq1", LongName: "Sorenson Vector Quantizer 1 / Sorenson Video 1 / SVQ1", Options: append(slices.Clone(mpegenc.MotionOptions), "motion-est"),
	}, avcodec.VideoSupport{
		PixelFormats: []avutil.PixelFormat{avutil.PixelFormatYUV410P}, Ranges: []avutil.ColorRange{avutil.RangeLimited},
	}, openCoder)
}

// macroblock has the two methods to store a macroblock of the current plane.
type macroblock struct {
	mpegenc.MotionBlock
	x, y         int // The position in pixels.
	intra, inter tree
}

// coder makes Sorenson Video 1 packets.
type coder struct {
	*tables
	width, height int
	keyDistance   int
	number        int // The number of the next picture.
	quality       int // The Lagrange factor.
	lambda        int // The weight of one bit.
	threads       picture.Threads
	planes        [3]*mpegenc.MotionField
	macroblocks   []macroblock
	w             bitio.Writer
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const (
		largest   = 1<<12 - 1
		precision = 7 // The number of bits for the fraction of the Lagrange factor.
	)
	if frames.Width > largest || frames.Height > largest {
		return picture.Encoding{}, picture.Unsupported("size larger than 4095")
	}
	// The option of this encoder has a different name than that of the encoders for MPEG.
	options.Set("motion_est", options.String("motion-est", "epzs"))
	quality := avcodec.ReadQuality(options)
	c := &coder{
		tables: newTables(), width: frames.Width, height: frames.Height, quality: quality, lambda: quality * quality >> (2 * precision),
		keyDistance: options.Int("g", 12, 0, 1<<31-1), threads: picture.ReadThreads(options),
	}
	for i := range c.planes {
		width, height := c.planeSize(i)
		if width == 0 || height == 0 {
			return picture.Encoding{}, picture.Unsupported("size smaller than 4")
		}
		var err error
		if c.planes[i], err = mpegenc.NewMotionField(width, height, options); err != nil {
			return picture.Encoding{}, err
		}
	}
	c.macroblocks = make([]macroblock, align(c.width)*align(c.height)/(macroblockSize*macroblockSize))

	p := *frames
	p.Extradata = makeExtradata(options)
	return picture.Encoding{Parameters: p, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// makeExtradata makes the data for the header of a QuickTime file. It contains the name of the program.
//
// Parameters:
//   - options: the options of the encoder.
func makeExtradata(options *avutil.Options) []byte {
	program := avcodec.Version
	if avcodec.IsBitExact(options) {
		program = "Lavc"
	}
	return append([]byte{0, 0, 0, byte(8 + len(program)), 'S', 'V', 'Q', '1'}, program...)
}

// planeSize returns the size of a plane.
//
// Parameters:
//   - i: the number of the plane.
func (c *coder) planeSize(i int) (width, height int) {
	if i == 0 {
		return c.width, c.height
	}
	return c.width / 4, c.height / 4
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	isIntra := c.keyDistance == 0 || c.number%c.keyDistance == 0
	c.number++
	stats := avcodec.QualityStats{Lambda: c.quality, Picture: avutil.PictureP}
	if isIntra {
		stats.Picture = avutil.PictureI
	}
	out.SideData.Set(avcodec.SideQualityStats, stats.Pack())
	out.Dependent = !isIntra

	c.w.Truncate(0)
	c.writeHeader(isIntra)
	for i, plane := range c.planes {
		plane.Load(mpegenc.Plane{Pixels: f.Data[i], Stride: f.Linesize[i]})
		if !isIntra {
			plane.Find(c.quality)
		}
		width, height := c.planeSize(i)
		c.writePlane(plane, isIntra, align(width)/macroblockSize, align(height)/macroblockSize)
	}
	const unit = 4 // The size of the packet is a multiple of this number.
	out.Data = append(out.Data, c.w.Bytes()...)
	out.Data = append(out.Data, make([]byte, -len(out.Data)&(unit-1))...)
	return nil
}

// writeHeader writes the header of a picture.
//
// Parameters:
//   - isIntra: the picture has no reference.
func (c *coder) writeHeader(isIntra bool) {
	w := &c.w
	w.Bits(22, 0x20)
	w.Bits(8, 0) // The number of the picture. The decoder does not need it.
	if !isIntra {
		w.Bits(2, 1)
		w.Bits(2, 0) // There is no checksum and no more information.
		return
	}
	w.Bits(2, 0)
	w.Bits(5, 2) // The meaning of these bits is not known. The decoder of QuickTime needs them.
	if i := slices.Index(sizes[:], [2]int{c.width, c.height}); i >= 0 {
		w.Bits(3, uint32(i))
	} else {
		w.Bits(3, uint32(len(sizes)))
		w.Bits(12, uint32(c.width))
		w.Bits(12, uint32(c.height))
	}
	w.Bits(2, 0)
}

// writePlane compresses a plane.
//
// Parameters:
//   - plane: the plane.
//   - isIntra: the plane has no reference.
//   - columns, rows: the number of macroblocks.
func (c *coder) writePlane(plane *mpegenc.MotionField, isIntra bool, columns, rows int) {
	// The slow part does not depend on the other macroblocks. Thus different threads can do it at the same time.
	c.threads.Each(rows, func(y int) {
		predicted := make([]byte, macroblockSize*plane.Reference().Stride)
		for x := range columns {
			b := &c.macroblocks[y*columns+x]
			b.MotionBlock = mpegenc.MotionBlock{CanBeIntra: true}
			if !isIntra {
				b.MotionBlock = plane.Block(x, y)
			}
			b.x, b.y = x*macroblockSize, y*macroblockSize
			c.compress(b, plane, predicted)
		}
	})
	for y := range rows {
		for x := range columns {
			b := &c.macroblocks[y*columns+x]
			if isIntra {
				c.intra.write(&c.w, &b.intra)
				b.draw(plane, &c.intra, &b.intra, true)
				continue
			}
			b.Predicted = plane.Predict(x, y)
			if !c.writeMacroblock(b, plane) {
				plane.RemoveVector()
			}
		}
	}
}

// compress finds the vectors for a macroblock with and without a prediction.
//
// Parameters:
//   - b: the macroblock.
//   - plane: the plane.
//   - predicted: memory for a macroblock. It has the same distance between two rows as the plane.
func (c *coder) compress(b *macroblock, plane *mpegenc.MotionField, predicted []byte) {
	var values residual
	source := plane.Source()
	pixels := source.Pixels[b.y*source.Stride+b.x:]
	if b.CanBeIntra {
		values.load(pixels, nil, source.Stride)
		c.intra.compress(&b.intra, &values, c.lambda, true)
	}
	if b.CanBeInter {
		b.predict(predicted, plane)
		values.load(pixels, predicted, source.Stride)
		c.inter.compress(&b.inter, &values, c.lambda, false)
	}
}

// predict copies the pixels of the reference.
//
// Parameters:
//   - dst: gets the pixels. It has the same distance between two rows as the plane.
//   - plane: the plane.
func (b *macroblock) predict(dst []byte, plane *mpegenc.MotionField) {
	reference, v := plane.Reference(), b.Vector
	src := reference.Pixels[(b.y+v.Y>>1)*reference.Stride+b.x+v.X>>1:]
	blocks.HalfPels[blocks.Put][blocks.Size16][v.Y&1<<1|v.X&1].Best(dst, src, reference.Stride, macroblockSize)
}

// writeMacroblock writes a macroblock of a plane that has a reference. The result is true if the macroblock has a motion vector.
//
// Parameters:
//   - b: the macroblock.
//   - plane: the plane.
func (c *coder) writeMacroblock(b *macroblock, plane *mpegenc.MotionField) bool {
	kind, score := intraMacroblock, math.MaxInt
	if b.CanBeIntra {
		score = b.intra.score + c.lambda*int(typeCodes[intraMacroblock].Length)
	}
	if b.CanBeInter {
		if s := b.inter.score + c.lambda*(int(typeCodes[interMacroblock].Length)+b.Size()); s <= score {
			kind, score = interMacroblock, s
		}
		if b.Vector == (mpegenc.Vector{}) && b.inter.squares+c.lambda*int(typeCodes[skippedMacroblock].Length) < score {
			kind = skippedMacroblock
		}
	}
	c.w.Bits(int(typeCodes[kind].Length), uint32(typeCodes[kind].Bits))
	switch kind {
	case intraMacroblock:
		c.intra.write(&c.w, &b.intra)
		b.draw(plane, &c.intra, &b.intra, true)
	case interMacroblock:
		b.Write(&c.w)
		c.inter.write(&c.w, &b.inter)
		b.draw(plane, &c.inter, &b.inter, false)
		return true
	default:
		b.predict(b.decoded(plane), plane)
	}
	return false
}

// decoded returns the pixels of the macroblock that the decoder shows.
//
// Parameters:
//   - plane: the plane.
func (b *macroblock) decoded(plane *mpegenc.MotionField) []byte {
	decoded := plane.Decoded()
	return decoded.Pixels[b.y*decoded.Stride+b.x:]
}

// draw makes the pixels that the decoder shows.
//
// Parameters:
//   - plane: the plane.
//   - t: the tables.
//   - vectors: the vectors.
//   - isIntra: the macroblock has no prediction.
func (b *macroblock) draw(plane *mpegenc.MotionField, t *vectorTables, vectors *tree, isIntra bool) {
	dst, stride := b.decoded(plane), plane.Decoded().Stride
	if !isIntra {
		b.predict(dst, plane)
	}
	t.draw(dst, stride, vectors, isIntra)
}
