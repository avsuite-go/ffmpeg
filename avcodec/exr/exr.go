// OpenEXR pictures
// Copyright (c) 2006 Industrial Light & Magic, a division of Lucas Digital Ltd. LLC
// Copyright (c) 2009 Jimmy Christensen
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

// Ported to Go from libavcodec/exr.c and libavcodec/exrdsp.c in FFmpeg 9.1.

// Package exr decodes and encodes OpenEXR pictures.
package exr

import (
	"encoding/binary"
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

func init() {
	picture.Register(avcodec.Descriptor{Name: "exr", LongName: "OpenEXR image", Options: []string{"layer", "part", "threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			r := &reader{Base: picture.NewBase(stream), threads: picture.ReadThreads(options)}
			r.layer = options.String("layer", "")
			r.part = options.Int("part", 0, 0, math.MaxInt32)
			return r, nil
		})
}

// reader decodes the pictures.
type reader struct {
	picture.Base
	header
	threads picture.Threads

	rows    int    // The number of rows in a block of a picture without tiles.
	table   []byte // The table with the positions of the blocks, if the file has no correct table.
	workers sync.Pool
}

// formats gives the pixel format for each type of samples. The index is 1 for a picture without colors, plus 2 for a picture with
// transparent parts.
var formats = [samples][4]avutil.PixelFormat{
	sampleUint: {avutil.PixelFormatRGB48LE, avutil.PixelFormatGRAY16LE, avutil.PixelFormatRGBA64LE, avutil.PixelFormatYA16LE},
	sampleHalf: {avutil.PixelFormatGBRPF16LE, avutil.PixelFormatGRAYF16LE, avutil.PixelFormatGBRAPF16LE, avutil.PixelFormatYAF16LE},
	sampleFloat: {avutil.PixelFormatGBRPF32LE, avutil.PixelFormatGRAYF32LE, avutil.PixelFormatGBRAPF32LE,
		avutil.PixelFormatYAF32LE},
}

// ReadPicture implements [picture.Reader].
func (r *reader) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r.frameRate = r.Stream.FrameRate
	if err := r.read(packet.Data); err != nil {
		return nil, err
	}
	r.Stream.FrameRate = r.frameRate
	if err := r.setFormat(); err != nil {
		return nil, err
	}
	columns, rows := r.xMax-r.xMin+1, r.yMax-r.yMin+1
	blocks := (rows + r.rows - 1) / r.rows
	blockColumns, blockRows := columns, min(r.rows, rows)
	if r.isTiled {
		blocks = ((columns + r.tileWidth - 1) / r.tileWidth) * ((rows + r.tileHeight - 1) / r.tileHeight)
		blockColumns, blockRows = min(columns, r.tileWidth), min(rows, r.tileHeight)
	}
	if r.Left()/8 < blocks || blocks > math.MaxInt32/(blockColumns*blockRows) {
		return nil, picture.Invalid("OpenEXR picture size")
	}
	table := r.Rest()
	if !r.isTiled && binary.LittleEndian.Uint64(table) == 0 {
		table = r.makeTable(blocks)
	}
	f, err := r.NewFrame()
	if err != nil {
		return nil, err
	}
	f.Metadata = r.metadata
	// A damaged block does not change the other blocks.
	r.threads.Each(blocks, func(i int) {
		w, _ := r.workers.Get().(*worker)
		if w == nil {
			w = new(worker)
		}
		w.header = &r.header
		if b, ok := r.findBlock(binary.LittleEndian.Uint64(table[i*8:])); ok {
			if data, err := w.unpack(&b, r.rows); err == nil {
				r.show(f, &b, data)
			}
		}
		r.workers.Put(w)
	})
	return f, nil
}

// setFormat calculates the properties of the stream from the header.
func (r *reader) setFormat() error {
	if r.compression == compressionDWAA || r.compression == compressionDWAB {
		for _, c := range r.channels {
			if c != r.kind {
				return picture.Unsupported("OpenEXR DWA compression of different types")
			}
		}
	}
	if !r.isKind {
		return picture.Invalid("OpenEXR channel list")
	}
	format := 0
	if r.isLuma {
		format = 1
	}
	if r.offsets[channelAlpha] >= 0 {
		format |= 2
		r.Stream.Color.Alpha = avutil.AlphaPremultiplied
	}
	r.Stream.PixelFormat = formats[r.kind][format]
	r.Stream.Color.Transfer = avutil.TransferLinear
	if int(r.compression) >= len(blockRows) {
		return picture.Unsupported("OpenEXR compression")
	}
	r.rows = blockRows[r.compression]
	if !r.hasWindow {
		return picture.Invalid("OpenEXR data window")
	}
	if err := r.SetSize(r.width, r.height); err != nil {
		return err
	}
	r.Stream.SampleAspect = avutil.FromFloat(float64(r.aspect), 255)
	if avutil.CheckAspect(r.width, r.height, r.Stream.SampleAspect) != nil {
		r.Stream.SampleAspect = avutil.Rational{Num: 0, Den: 1}
	}
	return nil
}

// makeTable calculates the position of each block from the sizes of the blocks before it.
//
// Parameters:
//   - blocks: the number of blocks.
func (r *reader) makeTable(blocks int) []byte {
	next := uint64(r.Position() + blocks*8)
	r.table = r.table[:0]
	data := bitio.NewBytes(r.data)
	for range blocks {
		r.table = binary.LittleEndian.AppendUint64(r.table, next)
		data.Seek(int(int32(next + 4))) // The size is after the number of the row.
		next += uint64(data.Little32() + 8)
	}
	return r.table
}

// block is a part of the picture.
type block struct {
	data          []byte // The compressed data.
	x, y          int    // The position in the visible picture.
	width, height int    // The size in pixels.
	rowSize       int    // The number of bytes in a row of all channels.
	isTile        bool
}

// size returns the number of bytes of the block without compression.
func (b *block) size() int { return b.rowSize * b.height }

// findBlock reads the start of a block.
//
// Parameters:
//   - position: the position in the packet.
func (r *reader) findBlock(position uint64) (b block, ok bool) {
	start := 8
	if r.isTiled {
		start = 20
	}
	if position > math.MaxInt32 || int(position)+start > len(r.data) {
		return b, false
	}
	data := bitio.NewBytes(r.data)
	data.Seek(int(position))
	if r.isMultipart {
		data.Skip(4) // The number of the picture.
	}
	// The limit does not include the number of the picture. Thus the data can be incomplete.
	mostBytes := len(r.data) - int(position) - start
	b.isTile = r.isTiled
	var size int
	if r.isTiled {
		column, row := int(data.Little32()), int(data.Little32())
		levels := data.Little64()
		size = int(data.Little32())
		if levels != 0 || column != 0 && r.tileWidth+max(r.xMin, 0) >= math.MaxInt32/column ||
			row != 0 && r.tileHeight+max(r.yMin, 0) >= math.MaxInt32/row {
			return b, false
		}
		x, y := column*r.tileWidth, row*r.tileHeight
		b.x, b.y = r.xMin+x, r.yMin+y
		b.width, b.height = min(r.tileWidth, r.xMax-b.x+1), min(r.tileHeight, r.yMax-b.y+1)
	} else {
		b.x, b.y = r.xMin, int(int32(data.Little32()))
		size = int(data.Little32())
		b.width, b.height = r.xMax-r.xMin+1, min(r.rows, r.yMax-b.y+1)
	}
	if size == 0 || size > mostBytes || b.y < r.yMin || b.y > r.yMax || b.x > r.xMax {
		return b, false
	}
	b.rowSize = b.width * r.channelSize
	if b.rowSize > math.MaxInt32 || avutil.CheckImageSize(b.width, b.height) != nil {
		return b, false
	}
	if b.data = data.Next(size); len(b.data) < size {
		b.data = append(b.data, make([]byte, size-len(b.data))...)
	}
	if !r.isTiled && (size > b.size() || r.compression == compressionRaw && size != b.size()) {
		return b, false
	}
	return b, true
}

// show copies the visible part of a block to the picture.
//
// Parameters:
//   - f: the picture.
//   - b: the block.
//   - data: the values of the block. Each row contains all values of the first channel, then those of the next one.
func (r *reader) show(f *avutil.Frame, b *block, data []byte) {
	left, right := max(b.x, 0), min(b.x+b.width, f.Width)
	top, bottom := max(b.y, 0), min(b.y+b.height, f.Height)
	if left >= right {
		return
	}
	descriptor := f.PixelFormat.Descriptor()
	for i := range descriptor.Components {
		channel := i
		if r.isLuma {
			channel = [...]int{channelGreen, channelAlpha}[i]
		}
		c := &descriptor.Component[i]
		size := r.kind.size()
		start := b.width*r.offsets[channel] + (left-b.x)*size
		for y := top; y < bottom; y++ {
			src := data[(y-b.y)*b.rowSize+start:][:(right-left)*size]
			dst := picture.Row(f, c.Plane, y)[left*c.Step+c.Offset:]
			switch {
			case r.kind == sampleUint:
				for ; len(src) >= 4; src = src[4:] {
					binary.LittleEndian.PutUint16(dst, uint16(binary.LittleEndian.Uint32(src)>>16)) // The picture has only the high bits.
					dst = dst[min(c.Step, len(dst)):]
				}
			case c.Step == size:
				copy(dst, src)
			default: // A picture with brightness and alpha.
				for x := range right - left {
					copy(dst[x*c.Step:][:size], src[x*size:])
				}
			}
		}
	}
}
