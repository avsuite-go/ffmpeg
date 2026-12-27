// Hap decoder
// Copyright (C) 2015 Vittorio Giovara <vittorio.giovara@gmail.com>
// Copyright (C) 2015 Tom Butterworth <bangnoise@gmail.com>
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

// Ported to Go from libavcodec/hapdec.c and libavcodec/hap.c in FFmpeg 9.1.

package hap

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avcodec/texture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/snappy"
)

// These are the types of the sections in the decode instructions.
const (
	sectionInstructions = 1
	sectionCompressors  = 2
	sectionSizes        = 3
	sectionOffsets      = 4
)

// These are the high 4 bits in the type of a texture. They tell how the packet keeps the texture.
const (
	storeRaw     = 0xA0
	storeSnappy  = 0xB0
	storeComplex = 0xC0 // The texture has parts, and the decode instructions tell where they are.
	storeMask    = 0xF0
)

// layer is one of the textures in a packet.
type layer struct {
	*texture.Format
	kinds []byte // The types that the section can have.
}

// variant is the pixel format and the textures for a stream tag.
type variant struct {
	format avutil.PixelFormat
	layers []layer
}

// variants are the types of Hap.
var variants = map[string]variant{
	"Hap1": {avutil.PixelFormatRGB0, []layer{{texture.DXT1, []byte{0xB}}}},
	"Hap5": {avutil.PixelFormatRGBA, []layer{{texture.DXT5, []byte{0xE}}}},
	"HapY": {avutil.PixelFormatRGB0, []layer{{texture.DXT5YS, []byte{sectionColor}}}},
	"HapA": {avutil.PixelFormatGRAY8, []layer{{texture.Gray, []byte{sectionAlpha}}}},
	"HapM": {avutil.PixelFormatRGBA, []layer{
		{texture.DXT5YS, []byte{sectionAlpha, sectionColor}}, {texture.Alpha, []byte{sectionAlpha, sectionColor}},
	}},
}

func init() {
	picture.Register(avcodec.Descriptor{Name: "hap", LongName: "Vidvox Hap", Options: []string{"threads"}},
		func(stream *avcodec.Parameters, options *avutil.Options) (picture.Reader, error) {
			d := &decoder{Base: picture.NewBase(stream), threads: picture.ReadThreads(options)}
			d.variant = variants[d.Tag()]
			if d.layers == nil {
				return nil, picture.Unsupported("type of Hap")
			}
			d.Stream.PixelFormat = d.format
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			return d, options.Err()
		})
}

// decoder decodes Hap.
type decoder struct {
	picture.Base
	variant
	threads picture.Threads
	chunks  []chunk
	texture []byte // The blocks after the decompression.
}

// chunk is a part of a texture.
type chunk struct {
	store        byte // One of the store constants.
	offset, size int  // The position in the packet.
	output       int  // The position in the texture.
}

// ReadPicture implements [picture.Reader].
func (d *decoder) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	r, start := bitio.NewBytes(packet.Data), 0
	if len(d.layers) > 1 {
		if kind, _, err := readSection(&r); err != nil {
			return nil, err
		} else if kind&formatMask != sectionMultiple {
			return nil, errSection
		}
		start = 4
	}
	f, err := d.NewBlockFrame(d.Stream.Width, d.Stream.Height)
	if err != nil {
		return nil, err
	}
	columns, rows := (f.Width+texture.Size-1)/texture.Size, (f.Height+texture.Size-1)/texture.Size
	for i := range d.layers {
		r.Seek(start)
		l := &d.layers[i]
		blocks, size, err := d.readTexture(&r, l, columns*rows*l.BlockSize)
		if err != nil {
			f.Release()
			return nil, err
		}
		l.Unpack(f.Data[0], f.Linesize[0], blocks, columns, rows, d.threads)
		start += size + 4
	}
	return f, nil
}

// readTexture returns the blocks of a texture and the size of its section.
//
// Parameters:
//   - r: the packet at the start of the section.
//   - l: the properties of the texture.
//   - want: the number of bytes in the blocks.
func (d *decoder) readTexture(r *bitio.Bytes, l *layer, want int) (blocks []byte, size int, err error) {
	kind, size, err := readSection(r)
	if err != nil {
		return nil, 0, err
	}
	isKnown := false
	for _, k := range l.kinds {
		isKnown = isKnown || k == kind&formatMask
	}
	if !isKnown {
		return nil, 0, errSection
	}
	switch store := kind & storeMask; store {
	case storeRaw, storeSnappy:
		d.chunks = append(d.chunks[:0], chunk{store: store, size: size})
	case storeComplex:
		if err := d.readInstructions(r); err != nil {
			return nil, 0, err
		}
	default:
		return nil, 0, errSection
	}
	total, isContinuous := 0, true
	for i := range d.chunks {
		c := &d.chunks[i]
		if c.offset+c.size > r.Left() {
			return nil, 0, errSection
		}
		isContinuous = isContinuous && c.store == storeRaw && c.offset == total
		c.output = total
		output := c.size
		if c.store == storeSnappy {
			if output, err = snappy.Size(r.Rest()[c.offset:][:c.size]); err != nil {
				return nil, 0, err
			}
		} else if c.store != storeRaw {
			return nil, 0, errSection
		}
		if total += output; total > math.MaxInt32 {
			return nil, 0, errSection
		}
	}
	switch {
	case total != want:
		return nil, 0, errSection
	case isContinuous && min(size, r.Left()) < want:
		return nil, 0, errSection
	case isContinuous:
		return r.Rest()[:want], size, nil
	}
	blocks, err = d.decompress(r.Rest(), total)
	return blocks, size, err
}

// readInstructions reads the tables with the properties of the chunks.
//
// Parameters:
//   - r: the packet at the start of the instructions.
func (d *decoder) readInstructions(r *bitio.Bytes) error {
	kind, size, err := readSection(r)
	if err != nil {
		return err
	}
	if kind != sectionInstructions {
		return errSection
	}
	var found [sectionOffsets + 1]bool
	d.chunks = d.chunks[:0]
	isFirst := true
	for size > 0 {
		left := r.Left()
		kind, table, err := readSection(r)
		if err != nil {
			return err
		}
		size -= left - r.Left() + table
		count := table
		switch kind {
		case sectionCompressors:
		case sectionSizes, sectionOffsets:
			count /= 4
		default:
			continue
		}
		if isFirst {
			d.chunks = append(d.chunks, make([]chunk, count)...)
		} else if count != len(d.chunks) {
			return errSection // All tables must have the same number of chunks.
		}
		isFirst, found[kind] = false, true
		for i := range d.chunks {
			switch c := &d.chunks[i]; kind {
			case sectionCompressors:
				c.store = r.Byte() << 4
			case sectionSizes:
				c.size = int(r.Little32())
			case sectionOffsets:
				c.offset = int(r.Little32())
			}
		}
	}
	if !found[sectionSizes] || !found[sectionCompressors] {
		return errSection
	}
	if !found[sectionOffsets] {
		next := 0
		for i := range d.chunks {
			d.chunks[i].offset = next
			if next += d.chunks[i].size; next > math.MaxUint32 {
				return errSection
			}
		}
	}
	return nil
}

// decompress returns the blocks of a texture with chunks.
//
// Parameters:
//   - data: the chunks.
//   - size: the number of bytes after the decompression.
func (d *decoder) decompress(data []byte, size int) ([]byte, error) {
	if cap(d.texture) < size {
		d.texture = make([]byte, size)
	}
	blocks := d.texture[:size]
	clear(blocks)
	failures := make([]error, len(d.chunks))
	d.threads.Each(len(d.chunks), func(i int) {
		c := &d.chunks[i]
		src, end := data[c.offset:][:c.size], size
		if i+1 < len(d.chunks) {
			end = d.chunks[i+1].output
		}
		if dst := blocks[c.output:end]; c.store == storeRaw {
			copy(dst, src)
		} else {
			failures[i] = snappy.Decode(dst, src)
		}
	})
	for _, err := range failures {
		if err != nil {
			return nil, err
		}
	}
	return blocks, nil
}
