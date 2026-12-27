// Random packets for the tests of the decoders for Smacker and Bink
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

package radvideo

import (
	"encoding/binary"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a packet for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){"binkvideo": makeBink, "smackvideo": makeSmacker}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	codectest.CompareRandom(t, "smackvid", "smackvideo", 60, 4, makeSmacker)
	codectest.CompareRandom(t, "binkvideo", "binkvideo", 200, 4, makeBink)
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

// treeCode is a code of a tree. The first bit is the lowest one.
type treeCode struct {
	value, bits uint32
	length      int
}

// writeTree writes a random tree. The first leaf has a code with zeros only.
//
// Parameters:
//   - m: the source of the random numbers.
//   - w: the destination.
//   - count: the number of leaves.
//   - code: the code of the node.
//   - leaf: writes the data of a leaf.
func writeTree(m *codectest.Maker, w *bitio.LittleWriter, count int, code treeCode, leaf func(code treeCode)) {
	if count == 1 {
		w.Bits(1, 0)
		leaf(code)
		return
	}
	w.Bits(1, 1)
	first := max(1+m.IntN(count-1), count-1-min(count-2, 1<<m.IntN(8)))
	second := treeCode{bits: code.bits | 1<<code.length, length: code.length + 1}
	writeTree(m, w, first, treeCode{bits: code.bits, length: code.length + 1}, leaf)
	writeTree(m, w, count-first, second, leaf)
}

// writeSmackerTree writes a tree for values with 16 bits.
//
// Parameters:
//   - m: the source of the random numbers.
//   - w: the destination.
//   - low: the first low bytes. The first leaf has the first byte.
func writeSmackerTree(m *codectest.Maker, w *bitio.LittleWriter, low []int) {
	var codes [2][]treeCode
	for i := range codes {
		w.Bits(1, 1)
		values := low
		if i > 0 || len(low) == 0 {
			for range 1 << m.IntN(5) {
				values = append(values, m.IntN(256))
			}
			low = nil
		}
		writeTree(m, w, len(values), treeCode{}, func(code treeCode) {
			code.value = uint32(values[len(codes[i])])
			w.Bits(8, code.value)
			codes[i] = append(codes[i], code)
		})
		w.Bits(1, 0)
	}
	for range 3 {
		// Some of the last values have no leaf. The value of the first leaf stays.
		w.Bits(16, codes[0][m.IntN(len(codes[0]))].value|uint32(m.IntN(512))<<8|1)
	}
	isFirst := true
	writeTree(m, w, 1<<m.IntN(7)+1, treeCode{}, func(treeCode) {
		for i := range codes {
			code := codes[i][m.IntN(len(codes[i]))]
			if isFirst && i == 0 {
				code = codes[0][0]
			}
			w.Bits(code.length, code.bits)
		}
		isFirst = false
	})
	w.Bits(1, 0)
}

// makeSmacker makes a packet of random bits. The trees in the header are correct, thus all bits select a leaf.
func makeSmacker(m *codectest.Maker) {
	const paletteSize = 3 * 256
	isFirst := len(m.Clip.Packets) == 0
	if isFirst {
		m.Clip.Tag = binary.LittleEndian.Uint32([]byte([2]string{"SMK2", "SMK4"}[m.IntN(2)]))
		w := bitio.NewLittleWriter(make([]byte, 0, 1<<12))
		for range 3 {
			hasTree := btoi(m.IntN(8) != 0)
			if w.Bits(1, uint32(hasTree)); hasTree != 0 {
				writeSmackerTree(m, &w, nil)
			}
		}
		w.Bits(1, 1)
		// The first command is for 2048 blocks of one color.
		writeSmackerTree(m, &w, []int{63<<2 | 2 | 1, m.IntN(60) << 2, m.IntN(8)<<2 | 1, m.IntN(8)<<2 | 2, m.IntN(8)<<2 | 3})
		header := make([]byte, 16)
		for i := range 4 {
			binary.LittleEndian.PutUint32(header[4*i:], 1<<12)
		}
		m.Clip.Extradata = append(header, w.Bytes()...)
	}
	m.Data = append(m.Data, byte(m.IntN(4)))
	m.Noise(paletteSize + 40 + m.IntN(400))
	if isFirst {
		clear(m.Data[1+paletteSize:][:16])
	}
}

// binkMaker makes the bits of a Bink picture. It has a decoder that reads the same bits, thus it knows the position of each value. All
// bits are random until the function put changes them.
type binkMaker struct {
	*codectest.Maker
	*bink
	*bitio.LittleReader
	data []byte
	last [kinds]bool // There are no more values of these kinds.
}

// btoi changes a Boolean value to 0 or 1.
//
// Parameters:
//   - v: the value.
func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

// put writes a value at a position.
//
// Parameters:
//   - at: the position.
//   - n: the number of bits.
//   - v: the value.
func (b *binkMaker) put(at, n int, v int) {
	for i := range n {
		mask := byte(1) << ((at + i) & 7)
		if b.data[(at+i)>>3] &^= mask; v>>i&1 != 0 {
			b.data[(at+i)>>3] |= mask
		}
	}
}

// change writes new random bits after the position of the decoder.
//
// Parameters:
//   - end: the position after the last bit.
func (b *binkMaker) change(end int) {
	for i := b.Position(); i < end; i++ {
		b.put(i, 1, b.IntN(2))
	}
}

// add writes a value at the position of the decoder, and reads it.
//
// Parameters:
//   - n: the number of bits.
//   - v: the value.
func (b *binkMaker) add(n, v int) {
	b.put(b.Position(), n, v)
	b.Skip(n)
}

// makeBink makes a packet with correct values.
func makeBink(m *codectest.Maker) {
	const (
		flagAlpha = 1 << 20
		mostBytes = 1 << 15
	)
	isFirst := len(m.Clip.Packets) == 0
	if isFirst {
		version := "bfghik"[m.IntN(6)]
		flags := m.IntN(2) * flagAlpha
		if version == 'b' {
			flags = 0 // The C version reads such a plane incorrectly.
		}
		if version == 'b' || version == 'k' {
			// The pixels after the end of a row or a column have no known value in the C version.
			m.Width, m.Height = (m.Width+15)&^15, (m.Height+15)&^15
		}
		m.Clip.Tag = binary.LittleEndian.Uint32([]byte{'B', 'I', 'K', version})
		m.Clip.Extradata = binary.LittleEndian.AppendUint32(nil, uint32(flags))
	}
	reader, err := newBink(&avcodec.Parameters{Width: m.Width, Height: m.Height, Tag: m.Clip.Tag, Extradata: m.Clip.Extradata})
	if err != nil {
		panic(err)
	}
	b := &binkMaker{Maker: m, bink: reader.(*bink)}
	defer b.bink.Close()
	m.Noise(mostBytes)
	b.data = m.Data
	r := bitio.NewLittleReader(b.data)
	b.LittleReader, b.bundles.LittleReader = &r, &r
	f, err := b.NewPaddedFrame(b.Rows)
	if err != nil {
		panic(err)
	}
	defer f.Release()
	if !isFirst {
		b.bink.last = f.Share()
	}
	hasSizes := b.version >= 'i'
	if b.hasAlpha {
		if hasSizes {
			r.Skip(32)
		}
		b.addPlane(f, 3, isFirst)
	}
	if hasSizes {
		r.Skip(32)
	}
	for i := range 3 {
		if i > 0 && b.version >= 'h' {
			i = 3 - i
		}
		b.addPlane(f, i, isFirst)
	}
	m.Data = b.data[:r.Position()/8+4]
}

// addPlane adds a plane.
//
// Parameters:
//   - f: the picture of the decoder.
//   - number: the number of the plane.
//   - isFirst: this is the first picture, which cannot use other pictures.
func (b *binkMaker) addPlane(f *avutil.Frame, number int, isFirst bool) {
	width, _, columns, rows := planeSize(f, number)
	p := plane{bink: b.bink, LittleReader: b.LittleReader, pixels: f.Data[number], source: f.Data[number], stride: f.Linesize[number]}
	p.limit = ((rows-1)*p.stride + columns - 1) * blockSize
	b.last = [kinds]bool{}
	isEmpty := b.version == 'k' && b.IntN(6) == 0
	switch {
	case b.isOld():
		for i := range b.bundles.all {
			b.bundles.all[i].size = 13
			b.bundles.all[i].reset()
		}
	case b.version == 'k':
		if b.add(1, btoi(isEmpty)); isEmpty {
			b.Skip(8)
			rows = 0
		}
	}
	if !b.isOld() && !isEmpty {
		b.bundles.setSizes(max(width, blockSize), columns)
		b.addTrees()
	}
	above := make([]bool, columns) // The large blocks of the row before.
	for y := range rows {
		b.addRow(y, columns, rows, isFirst, above)
		start, bundles := b.Position(), b.bundles.all
		for !p.readBlocks(y, columns) {
			// In the version b, the random bits can give a run that is too long.
			end := b.Position()
			b.SetPosition(start)
			b.bundles.all = bundles
			b.change(end)
		}
	}
	b.SetPosition((b.Position() + 31) &^ 31)
}

// addTrees adds the codes of a plane. The bundles with values that the program selects have the first tree, with codes of 4 bits.
func (b *binkMaker) addTrees() {
	for kind := blockTypes; kind <= runLengths; kind++ {
		s := &b.bundles.all[kind]
		switch kind {
		case blockColors:
			for i := range b.bundles.high {
				b.bundles.high[i].read(b.LittleReader)
			}
			b.bundles.last = 0
			s.nibbles.read(b.LittleReader)
		case patterns:
			s.nibbles.read(b.LittleReader)
		case intraDC, interDC:
		default:
			b.put(b.Position(), 4, 0)
			s.nibbles.read(b.LittleReader)
		}
		s.reset()
	}
}

// addRow selects the types of the blocks in a row, and adds the values for them.
//
// Parameters:
//   - y: the number of the row.
//   - columns, rows: the number of blocks.
//   - isFirst: refer to addPlane.
//   - above: the large blocks of the row before.
func (b *binkMaker) addRow(y, columns, rows int, isFirst bool, above []bool) {
	var values [kinds][]int
	count := func(kind, n int) { values[kind] = append(values[kind], make([]int, n)...) }
	block := func(kind int) {
		switch kind {
		case runBlock:
			for left := 64; left > 1 && !b.isOld(); {
				run := min(1+b.IntN(16), left)
				left -= run
				values[runLengths] = append(values[runLengths], run-1)
			}
			count(blockColors, 32)
		case intraBlock:
			count(intraDC, 1)
			count(intraFactor, 1)
		case fillBlock:
			count(blockColors, 1)
		case patternBlock:
			count(blockColors, 2)
			count(patterns, 8)
		case rawBlock:
			count(blockColors, 64)
		}
	}
	for x := 0; x < columns; x++ {
		if y&1 != 0 && above[x] {
			values[blockTypes] = append(values[blockTypes], largeBlock)
			above[x] = false
			x++
			continue
		}
		kind := b.selectType(isFirst)
		if (x|y)&1 == 0 && x+1 < columns && y+1 < rows && !b.isOld() && !b.last[largeTypes] && b.IntN(4) == 0 {
			values[blockTypes] = append(values[blockTypes], largeBlock)
			for kind = b.selectType(true); b.last[runLengths] && kind == runBlock; {
				kind = b.selectType(true)
			}
			values[largeTypes] = append(values[largeTypes], kind)
			block(kind)
			above[x] = true
			x++
			continue
		}
		values[blockTypes] = append(values[blockTypes], kind)
		switch kind {
		case moveBlock, residueBlock, interBlock:
			// The vector must stay in the picture.
			values[moveX] = append(values[moveX], min(max(b.IntN(31)-15, -8*x), 8*(columns-1-x)))
			values[moveY] = append(values[moveY], min(max(b.IntN(31)-15, -8*y), 8*(rows-1-y)))
		}
		switch block(kind); kind {
		case residueBlock:
			count(residueCount, 1)
		case interBlock:
			count(interDC, 1)
			count(interFactor, 1)
		}
	}
	if b.isOld() {
		b.addOldValues(&values)
		return
	}
	for kind := blockTypes; kind <= runLengths; kind++ {
		b.addValues(kind, values[kind])
	}
}

// selectType selects a random type for which the bundles can have values.
//
// Parameters:
//   - isIndependent: the block does not use other pictures.
func (b *binkMaker) selectType(isIndependent bool) int {
	all := []int{runBlock, intraBlock, fillBlock, patternBlock, rawBlock}
	if !isIndependent {
		all = append(all, skipBlock, moveBlock, residueBlock, interBlock)
	}
	for {
		kind := all[b.IntN(len(all))]
		isMove := kind == moveBlock || kind == residueBlock || kind == interBlock
		if !(isMove && (b.last[moveX] || b.last[moveY]) || kind == runBlock && b.last[runLengths]) {
			return kind
		}
	}
}

// addValues adds the values of one kind for a row, and gives them to the bundle.
//
// Parameters:
//   - kind: the kind.
//   - values: the values. Only the types, the vectors and the runs use them. The other kinds have random values.
func (b *binkMaker) addValues(kind int, values []int) {
	s := &b.bundles.all[kind]
	if s.isComplete || s.written > s.read {
		return
	}
	width := 1
	if kind == intraDC || kind == interDC {
		width = 2
	}
	count := min(len(values), 1<<s.size-1, (s.end-s.written)/width)
	if count == 0 {
		b.add(s.size, 0)
		s.isComplete, b.last[kind] = true, true
		return
	}
	coded := count
	if b.version == 'k' && kind <= largeTypes {
		coded ^= 0xBB
	}
	b.add(s.size, coded)
	start := b.Position()
	if width == 2 {
		// The values can become too large.
		for !b.bundles.readDCs(s, count, kind == interDC) {
			b.SetPosition(start)
			b.change(start + 24*count)
		}
		return
	}
	switch kind {
	case blockTypes, largeTypes, moveX, moveY, runLengths:
		b.add(1, 0)
		for i := 0; i < count; i++ {
			v := values[i]
			run := 0
			for kind <= largeTypes && i > 0 && i+run < count && values[i+run] == values[i-1] && run < 12 {
				run++
			}
			switch {
			case run >= 4:
				b.add(4, 11+run/4)
				i += run/4*4 - 1
			case (kind == moveX || kind == moveY) && v != 0:
				b.add(4, max(v, -v))
				b.add(1, btoi(v < 0))
			default:
				b.add(4, v)
			}
		}
		b.SetPosition(start)
	}
	if !b.bundles.readValues(b.bundles.memory[s.written:][:count], s, kind, b.version) {
		panic("the values are not correct")
	}
	s.written += count
}

// addOldValues adds the values for a row in the version b, and gives them to the bundles.
//
// Parameters:
//   - values: refer to addValues.
func (b *binkMaker) addOldValues(values *[kinds][]int) {
	start := b.Position()
	for _, v := range oldValues {
		s := &b.bundles.all[v.kind]
		if s.isComplete || s.written > s.read {
			continue
		}
		width := 1
		if v.bits > 8 {
			width = 2
		}
		count := min(len(values[v.kind]), (s.end-s.written)/width)
		b.add(s.size, count)
		b.last[v.kind] = count == 0
		for _, value := range values[v.kind][:count] {
			switch v.kind {
			case blockTypes:
				for i, kind := range oldBlocks {
					if int(kind) == value {
						b.put(b.Position(), v.bits, i)
					}
				}
			case moveX, moveY:
				b.put(b.Position(), v.bits, value+16)
			}
			b.Skip(v.bits)
		}
	}
	b.SetPosition(start)
	if !b.bundles.readOldRow() {
		panic("the values are not correct")
	}
}
