// Smacker video decoder
// Copyright (c) 2006 Konstantin Shishkov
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

// Ported to Go from libavcodec/smacker.c in FFmpeg 9.1.

// Package radvideo decodes the videos of RAD Game Tools: Smacker and Bink.
package radvideo

import (
	"encoding/binary"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// smackerNode shows that an element of a tree is a node. The other bits are the distance to the second branch.
const smackerNode = 1 << 31

// smackerDamage is the value of a code after the end of the data. The C version uses its error number as a value.
const smackerDamage = -0x41444E49

// smackerRuns gives the number of blocks for a command.
var smackerRuns = func() (runs [64]int) {
	for i := range runs {
		if runs[i] = i + 1; i >= 59 {
			runs[i] = 128 << (i - 59)
		}
	}
	return runs
}()

// smackerTree is a Huffman tree for values with 16 bits. Three of the leaves have the last values.
type smackerTree struct {
	elements []uint32 // A node comes before its two branches.
	last     [3]int   // The positions of the leaves with the last values.
}

// smacker decodes the Smacker format. A picture has blocks with 4x4 pixels.
type smacker struct {
	picture.Kept
	masks, colors, pixels, types smackerTree
	hasModes                     bool // The version 4 has more types of blocks.
}

func init() {
	picture.Register(avcodec.Descriptor{ID: "smackvideo", Name: "smackvid", LongName: "Smacker video"},
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Reader, error) {
			if err := avutil.CheckImageSize(stream.Width, stream.Height); err != nil {
				return nil, err
			}
			if len(stream.Extradata) <= 16 {
				return nil, picture.Invalid("size of the header")
			}
			d := &smacker{Kept: picture.NewKept(stream)}
			d.Stream.PixelFormat = avutil.PixelFormatPAL8
			d.hasModes = d.Tag() == "SMK4"
			if !d.readTrees(stream.Extradata) {
				return nil, picture.Invalid("tree in the header")
			}
			return d, nil
		})
}

// readTrees reads the four trees. It returns false if the data is not correct.
//
// Parameters:
//   - header: the sizes of the trees, and the trees.
func (d *smacker) readTrees(header []byte) bool {
	r := bitio.NewLittleReader(header[16:])
	hasTree := false
	for i, tree := range []*smackerTree{&d.masks, &d.colors, &d.pixels, &d.types} {
		if !r.Flag() {
			*tree = smackerTree{elements: make([]uint32, 2), last: [3]int{1, 1, 1}}
			continue
		}
		hasTree = true
		size := binary.LittleEndian.Uint32(header[4*i:])
		if size >= 1<<28-1 || !tree.read(&r, int(size+3)/4) {
			return false
		}
	}
	return hasTree && r.Left() >= 0
}

// smackerTreeReader reads a [smackerTree].
type smackerTreeReader struct {
	*bitio.LittleReader
	tree    *smackerTree
	most    int           // The largest number of elements.
	bytes   [2]*bitio.VLC // The codes of the low bytes and of the high bytes, or nil.
	single  [2]uint32     // The only byte if there are no codes.
	escapes [3]uint32     // The values that show the positions of the last values.
}

// read reads a tree. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - most: the largest number of elements.
func (t *smackerTree) read(r *bitio.LittleReader, most int) bool {
	s := smackerTreeReader{LittleReader: r, tree: t, most: most}
	for i := range s.bytes {
		if !r.Flag() {
			continue
		}
		var lengths []int8
		var values []uint8
		if !readByteTree(r, 0, &lengths, &values) {
			return false
		}
		r.Skip(1)
		if len(values) == 1 {
			s.single[i] = uint32(values[0])
			continue
		}
		codes, err := bitio.NewSwappedVLC(9, bitio.CodesFromLengths(lengths, values))
		if err != nil {
			return false
		}
		s.bytes[i] = codes
	}
	for i := range s.escapes {
		s.escapes[i] = r.Bits(16)
	}
	t.last = [3]int{-1, -1, -1}
	if !s.readElement(0) {
		return false
	}
	r.Skip(1)
	for i := range t.last {
		if t.last[i] < 0 {
			t.last[i] = len(t.elements)
			t.elements = append(t.elements, 0)
		}
	}
	return true
}

// readByteTree reads a tree with bytes. It returns false if the data is not correct.
//
// Parameters:
//   - r: the data.
//   - length: the number of bits before this node.
//   - lengths, values: the lengths of the codes and the bytes.
func readByteTree(r *bitio.LittleReader, length int8, lengths *[]int8, values *[]uint8) bool {
	const longest = 27
	if length > longest {
		return false
	}
	if r.Flag() {
		return readByteTree(r, length+1, lengths, values) && readByteTree(r, length+1, lengths, values)
	}
	if len(*values) == 256 || r.Left() < 8 {
		return false
	}
	*lengths, *values = append(*lengths, length), append(*values, uint8(r.Bits(8)))
	return true
}

// readElement reads a leaf, or a node with its branches. It returns false if the data is not correct.
//
// Parameters:
//   - depth: the number of nodes above this element.
func (s *smackerTreeReader) readElement(depth int) bool {
	const deepest = 500
	t := s.tree
	at := len(t.elements)
	if depth > deepest || at >= s.most || s.Left() <= 0 {
		return false
	}
	if s.Flag() {
		t.elements = append(t.elements, 0)
		if !s.readElement(depth + 1) {
			return false
		}
		t.elements[at] = smackerNode | uint32(len(t.elements)-at-1)
		return s.readElement(depth + 1)
	}
	var value uint32
	for i, codes := range s.bytes {
		v := s.single[i]
		if codes != nil {
			v = uint32(s.VLC(codes))
		}
		value |= v << (8 * i)
	}
	for i, escape := range s.escapes {
		if value == escape {
			t.last[i], value = at, 0
			break
		}
	}
	t.elements = append(t.elements, value)
	return true
}

// reset clears the last values at the start of a picture.
func (t *smackerTree) reset() {
	for _, at := range t.last {
		t.elements[at] = 0
	}
}

// next reads a value and changes the last values. After the end of the data, the result is smackerDamage.
//
// Parameters:
//   - r: the data.
func (t *smackerTree) next(r *bitio.LittleReader) int {
	const most = 57 // The number of correct bits in a window.
	elements := t.elements
	at, v := 0, elements[0]
	for v&smackerNode != 0 {
		count := min(most, r.Left())
		if count <= 0 {
			return smackerDamage
		}
		window, used := r.Window(), 0
		for ; v&smackerNode != 0 && used < count; used++ {
			// The first branch is immediately after the node.
			at += 1 + int(v&^smackerNode)&-int(window&1)
			window >>= 1
			v = elements[at]
		}
		r.Skip(used)
	}
	if last := &t.last; v != elements[last[0]] {
		elements[last[2]] = elements[last[1]]
		elements[last[1]] = elements[last[0]]
		elements[last[0]] = v
	}
	return int(v)
}

// ReadPicture implements [picture.Reader].
func (d *smacker) ReadPicture(packet *avcodec.Packet) (*avutil.Frame, error) {
	const (
		headerSize = 1 + 3*256
		isKey      = 2
	)
	data := packet.Data
	if len(data) <= headerSize {
		return nil, picture.Invalid("size of the packet")
	}
	f, err := d.Previous()
	if err != nil {
		return nil, err
	}
	if f.Key, f.Picture = data[0]&isKey != 0, avutil.PictureP; f.Key {
		f.Picture = avutil.PictureI
	}
	colors := bitio.NewBytes(data[1:headerSize])
	for i, palette := 0, picture.Palette(f); i < len(palette); i++ {
		palette[i] = picture.Opaque | colors.Big24()
	}
	for _, tree := range []*smackerTree{&d.masks, &d.colors, &d.pixels, &d.types} {
		tree.reset()
	}
	if r := bitio.NewLittleReader(data[headerSize:]); !d.readBlocks(f, &r) {
		return nil, picture.Invalid("data of the picture")
	}
	return d.Show()
}

// readBlocks reads the blocks of a picture. It returns false if the data is too short.
//
// Parameters:
//   - f: the picture.
//   - r: the data.
func (d *smacker) readBlocks(f *avutil.Frame, r *bitio.LittleReader) bool {
	const (
		twoColors = 0
		complete  = 1
		skip      = 2
		oneColor  = 3
	)
	stride, columns := f.Linesize[0], f.Width/4
	for block, blocks := 0, columns*(f.Height/4); block < blocks; {
		command := d.types.next(r)
		if command < 0 {
			return false
		}
		count := min(smackerRuns[command>>2&0x3F], blocks-block)
		kind, mode := command&3, 0
		if kind == skip {
			block += count
			continue
		}
		if kind == complete && d.hasModes {
			if r.Left() < 1 {
				return false
			}
			if r.Flag() {
				mode = 1
			} else if r.Flag() {
				mode = 2
			}
		}
		for range count {
			dst := f.Data[0][block/columns*4*stride+block%columns*4:]
			switch kind {
			case twoColors:
				d.readTwoColors(dst, stride, r)
			case complete:
				d.readPixels(dst, stride, mode, r)
			default:
				color := uint32(command>>8&0xFF) * 0x01010101
				for y := range 4 {
					binary.LittleEndian.PutUint32(dst[y*stride:], color)
				}
			}
			block++
		}
	}
	return true
}

// readTwoColors reads a block with two colors.
//
// Parameters:
//   - dst, stride: the pixels, and the distance between two rows.
//   - r: the data.
func (d *smacker) readTwoColors(dst []byte, stride int, r *bitio.LittleReader) {
	colors := d.colors.next(r)
	mask := uint32(d.masks.next(r))
	low := uint32(colors&0xFF) * 0x01010101
	change := low ^ uint32(colors>>8&0xFF)*0x01010101
	for y := range 4 {
		// Each bit of the mask selects the color for one byte.
		bits := (mask&1 | mask&2<<7 | mask&4<<14 | mask&8<<21) * 0xFF
		binary.LittleEndian.PutUint32(dst[y*stride:], low^change&bits)
		mask >>= 4
	}
}

// readPixels reads a block with different pixels.
//
// Parameters:
//   - dst, stride: the pixels, and the distance between two rows.
//   - mode: 0 if the block has all pixels, 1 if a pixel has two rows and two columns, and 2 if a pixel has two rows.
//   - r: the data.
func (d *smacker) readPixels(dst []byte, stride, mode int, r *bitio.LittleReader) {
	rows := 2
	if mode == 0 {
		rows = 1
	}
	for y := 0; y < 4; y += rows {
		var row uint32
		if v := uint32(d.pixels.next(r)); mode == 1 {
			row = (v&0xFF | v&0xFF00<<8) * 0x0101
		} else {
			row = v<<16 | uint32(d.pixels.next(r))&0xFFFF
		}
		for i := range rows {
			binary.LittleEndian.PutUint32(dst[(y+i)*stride:], row)
		}
	}
}
