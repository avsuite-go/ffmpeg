// ASUS V1 and V2 encoder
// Copyright (c) 2003 Michael Niedermayer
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

// Ported to Go from libavcodec/asvenc.c in FFmpeg 9.1.

package asv

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/losslessvideo"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

func init() {
	for i := range formats {
		registerEncoder(&formats[i], [2]func() blockWriter{
			func() blockWriter { return new(writer1) }, func() blockWriter { return new(writer2) },
		}[i])
	}
}

// registerEncoder adds the encoder of one version.
//
// Parameters:
//   - f: the version.
//   - newWriter: makes the object that writes the blocks.
func registerEncoder(f *format, newWriter func() blockWriter) {
	support := picture.Formats(avutil.PixelFormatYUV420P)
	support.Ranges = []avutil.ColorRange{avutil.RangeLimited}
	picture.RegisterEncoder(avcodec.Descriptor{
		Name: string(f.id), LongName: f.longName, Options: []string{"q", "global_quality", "threads"},
	}, support, func(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
		const usual, one = 4, 128 // The quality 1 has the number 128 here, although the option "q" uses a different scale.
		scale := avcodec.ReadQuality(options)
		if scale <= 0 {
			scale = usual * one
		}
		// The decoder reads only the first byte of the quality.
		quality := min(max((32*f.scale*one+scale/2)/scale, 1), math.MaxUint8)
		e := picture.Encoding{Parameters: *frames, Threads: picture.ReadThreads(options)}
		e.Parameters.Extradata = append(binary.LittleEndian.AppendUint32(nil, uint32(quality)), "ASUS"...)
		factors := new([64]int32)
		for i := range factors {
			weight := f.weight(uint8(i))
			factors[i] = (int32(quality)<<16 + weight/2) / weight
		}
		e.New = func() picture.Coder { return &coder{factors: factors, blockWriter: newWriter()} }
		return e, options.Err()
	})
}

// blockWriter writes the blocks of one version.
type blockWriter interface {
	// start starts a packet.
	//
	// Parameters:
	//   - buffer: the memory for the packet.
	start(buffer []byte)
	// write writes a block of levels.
	write(b *blocks.Block)
	// finish returns the packet. Its size must be a multiple of four bytes.
	finish() []byte
}

// coder compresses pictures.
type coder struct {
	blockWriter
	factors *[64]int32 // The multipliers for the coefficients, with a precision of 16 bits.
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	c.start(out.Data)
	macroblocks(f.Width, f.Height, func(m macroblock) bool {
		for i := range blockCount {
			var b blocks.Block
			m.load(&b, f, i)
			blocks.Forward.Best(&b)
			c.quantize(&b)
			c.write(&b)
		}
		return true
	})
	out.Data = c.finish()
	return nil
}

// load reads the pixels of a block. The last visible pixels replace the invisible ones. A block without visible pixels is zero.
//
// Parameters:
//   - b: gets the pixels.
//   - f: the picture.
//   - i: the number of the block.
func (m macroblock) load(b *blocks.Block, f *avutil.Frame, i int) {
	const half = size / 2
	src, stride, width, height := m.block(f, i)
	if width == half && height == half {
		blocks.Read.Best(b, src, stride)
		return
	}
	if width <= 0 || height <= 0 {
		return
	}
	for y := range half {
		row := src[min(y, height-1)*stride:][:width]
		for x := range half {
			b[y*half+x] = int16(row[min(x, width-1)])
		}
	}
}

// quantize changes the coefficients into levels. A level has 8 bits.
//
// Parameters:
//   - b: the block.
func (c *coder) quantize(b *blocks.Block) {
	mean := (b[0] + 32) >> 6
	for i, factor := range c.factors {
		b[i] = int16(min(max((int32(b[i])*factor+1<<15)>>16, math.MinInt8), math.MaxInt8))
	}
	b[0] = mean
}

// findPattern returns the pattern of a group.
//
// Parameters:
//   - b: the levels.
//   - group: the number of the group.
func findPattern(b *blocks.Block, group int) (pattern int) {
	for _, position := range order[4*group:][:4] {
		pattern <<= 1
		if b[position] != 0 {
			pattern |= 1
		}
	}
	return pattern
}

// writer1 writes the blocks of version 1.
type writer1 struct {
	bitio.Writer
	words []byte
}

// start implements [blockWriter].
func (w *writer1) start(buffer []byte) { w.Writer, w.words = bitio.NewWriter(w.words), buffer }

// finish implements [blockWriter].
func (w *writer1) finish() []byte {
	w.Bits(-w.Len()&31, 0)
	data := w.Bytes()
	packet := losslessvideo.SwapWords(w.words, data)
	w.words = data
	return packet
}

// put writes a code.
//
// Parameters:
//   - code: the code.
func (w *writer1) put(code bitio.Code) { w.Bits(code.Length, code.Bits) }

// write implements [blockWriter].
func (w *writer1) write(b *blocks.Block) {
	w.Bits(8, uint32(b[0]))
	b[0] = 0
	empty := 0 // The groups before this one that do not have their codes yet. The end of the block does not need them.
	for group := range groups1 {
		pattern := findPattern(b, group)
		if pattern == 0 {
			empty++
			continue
		}
		for ; empty > 0; empty-- {
			w.put(patterns1[0])
		}
		w.put(patterns1[pattern])
		for _, position := range order[4*group:][:4] {
			if level := int(b[position]); level < -escape1 || level > escape1 {
				w.put(levels1[escape1])
				w.Bits(8, uint32(level))
			} else if level != 0 {
				w.put(levels1[level+escape1])
			}
		}
	}
	w.put(patterns1[endOfBlock])
}

// writer2 writes the blocks of version 2.
type writer2 struct{ bitio.LittleWriter }

// start implements [blockWriter].
func (w *writer2) start(buffer []byte) { w.LittleWriter = bitio.NewLittleWriter(buffer) }

// finish implements [blockWriter].
func (w *writer2) finish() []byte {
	w.Bits(-w.Len()&31, 0)
	return w.Bytes()
}

// put writes a code.
//
// Parameters:
//   - code: the code.
func (w *writer2) put(code bitio.Code) { w.Bits(code.Length, code.Bits) }

// write implements [blockWriter].
func (w *writer2) write(b *blocks.Block) {
	mean := uint32(b[0])
	b[0] = 0
	last := len(order)/4 - 1
	for last > 0 && findPattern(b, last) == 0 {
		last--
	}
	w.Bits(4, uint32(last))
	w.Bits(8, mean)
	table := firstPatterns2
	for group := range last + 1 {
		w.put(table[findPattern(b, group)])
		table = patterns2
		for _, position := range order[4*group:][:4] {
			if level := int(b[position]); level < -escape2 || level > escape2 {
				w.put(levels2[escape2])
				w.Bits(8, uint32(level))
			} else if level != 0 {
				w.put(levels2[level+escape2])
			}
		}
	}
}
