// Random packets for the tests of the decoders for the videos of game studios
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

package gamevideo_test

import (
	"encoding/binary"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// nibbles puts commands with 4 bits between the other data of a packet.
type nibbles struct {
	*codectest.Maker
	at     int // The position of the current byte.
	isHalf bool
}

// put adds a command.
//
// Parameters:
//   - v: the command.
func (n *nibbles) put(v int) {
	if n.isHalf = !n.isHalf; n.isHalf {
		n.at = len(n.Data)
		add(n.Maker, v<<4)
	} else {
		n.Data[n.at] |= byte(v)
	}
}

// makeYOP makes a picture of Psygnosis.
//
// Parameters:
//   - m: the packet.
func makeYOP(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^1, 2), max(m.Height&^1, 2)
	if isFirst(m) {
		colors := 1 + m.IntN(255)
		m.Clip.Extradata = []byte{byte(colors), byte(m.IntN(257 - colors)), byte(m.IntN(257 - colors))}
	}
	add(m, m.IntN(2), 0, 0, 0)
	m.Noise(3 * int(m.Clip.Extradata[0]))
	counts := [15]int{4, 3, 3, 3, 3, 2, 2, 3, 3, 2, 2, 2, 2, 1, 2}
	vectors := [16][2]int{
		{-4, -4}, {-2, -4}, {0, -4}, {2, -4}, {-4, -2}, {-4, 0}, {-3, -3}, {-1, -3},
		{1, -3}, {3, -3}, {-3, -1}, {-2, -2}, {0, -2}, {2, -2}, {4, -2}, {-2, 0},
	}
	n := nibbles{Maker: m}
	for y := 0; y < m.Height; y += 2 {
		for x := 0; x < m.Width; x += 2 {
			v := m.IntN(16)
			if x, y := x+vectors[v][0], y+vectors[v][1]; x >= 0 && x+2 <= m.Width && y >= 0 && m.IntN(2) == 0 {
				n.put(15)
				n.put(v)
				continue
			}
			v = m.IntN(15)
			n.put(v)
			m.Noise(counts[v])
		}
	}
	m.Noise(1)
}

// makeHNM makes a palette or a picture of Cryo Interactive.
//
// Parameters:
//   - m: the packet.
func makeHNM(m *codectest.Maker) {
	m.Height = max(m.Height&^1, 2)
	if isFirst(m) {
		m.Clip.Extradata = []byte{byte(m.One(0x40, 0x4A))}
	}
	isA := m.Clip.Extradata[0] == 0x4A
	size := m.Width * m.Height
	kind := m.IntN(5)
	if len(m.Clip.Packets) == 1 {
		kind = 1
	}
	m.Little32(0)
	switch kind {
	case 0:
		m.Data = append(m.Data, 'P', 'L', 0, byte(m.IntN(2)<<7))
		for range 1 + m.IntN(4) {
			count := 1 + m.IntN(100)
			add(m, m.IntN(255), count)
			m.Noise(3 * count)
		}
		add(m, 255, 255)
	case 1:
		m.Data = append(m.Data, 'I', 'Z', 0, 0, 0, 0, 0, 0)
		f := newFlags(m, 32, true, false)
		for at := 0; at < size; {
			count := 2 + m.IntN(10)
			if at == 0 || m.IntN(3) == 0 || at+count >= size {
				f.put(1)
				m.Noise(1)
				at++
				continue
			}
			from := 1 + m.IntN(min(at, 255))
			f.put(0)
			if count < 6 && m.IntN(2) == 0 {
				f.put(0)
				f.put((count - 2) >> 1)
				f.put((count - 2) & 1)
				add(m, 0x100-from)
			} else {
				f.put(1)
				if from = 1 + m.IntN(min(at, 0x2000)); count > 9 || count == 2 {
					count = 3 + m.IntN(min(size-at-1, 100))
					m.Little((0x2000 - from) << 3)
					add(m, count-2)
				} else {
					m.Little((0x2000-from)<<3 | (count - 2))
				}
			}
			at += count
		}
	default:
		m.Data = append(m.Data, 'I', 'U', 0, 0)
		if isA {
			addChangesA(m, size)
		} else {
			addChanges(m, size)
		}
	}
}

// addChanges adds the commands of HNM 4.
//
// Parameters:
//   - m: the packet.
//   - size: the number of pixels.
func addChanges(m *codectest.Maker, size int) {
	for at := 0; at+2 <= size; {
		count := 1 + m.IntN(min((size-at)/2, 31))
		switch m.IntN(8) {
		case 0:
			add(m, 0)
			m.Noise(2)
			at += 2
		case 1:
			add(m, 1<<5, count)
			at += 2 * count
		case 2:
			add(m, 2<<5)
			m.Little(count)
			at += 2 * count
		case 3:
			add(m, 3<<5, count)
			m.Noise(1)
			at += 2 * count
		default:
			most := size/2 - count
			from := 2 * m.IntN(most+1)
			add(m, m.IntN(8)<<5|count)
			m.Little(from - at + 0x8000 | m.IntN(2))
			at += 2 * count
		}
	}
	add(m, 4<<5)
}

// addChangesA adds the commands of HNM 4A.
//
// Parameters:
//   - m: the packet.
//   - size: the number of pixels.
func addChangesA(m *codectest.Maker, size int) {
	for at := 0; at+m.Width < size-1; {
		most := size - m.Width - 1 - at
		count := 1 + m.IntN(min(most, 63))
		switch m.IntN(6) {
		case 0:
			add(m, 0, count)
			at += count
		case 1:
			add(m, 1<<6)
			m.Noise(2)
			at++
		case 2:
			add(m, 2<<6)
			at += m.Width
		default:
			from := m.IntN(size - m.Width - count)
			command := m.IntN(2)<<6 | count
			if from < at {
				command |= 0x80
			}
			add(m, command)
			m.Little(from - at)
			at += count
		}
	}
	add(m, 3<<6)
}

// mveMove returns a vector to a block that is completely in the picture.
//
// Parameters:
//   - m: the packet.
//   - x, y: the position of the current block.
//   - isAbove: the block must be above the current one.
func mveMove(m *codectest.Maker, x, y int, isAbove bool) (moveX, moveY int) {
	rows := m.Height - 8 + 1
	if isAbove {
		rows = y - 8 + 1
	}
	return m.IntN(m.Width-8+1) - x, m.IntN(rows) - y
}

// makeInterplay makes a picture with one of the three formats of Interplay.
//
// Parameters:
//   - m: the packet.
func makeInterplay(m *codectest.Maker) {
	number := len(m.Clip.Packets)
	if number == 0 {
		m.Clip.BitsPerCodedSample = m.One(8, 16)
	}
	if isFirst(m) {
		m.Width, m.Height = 8+m.Width&^7, 8+m.Height&^7
	}
	isDeep := m.Clip.BitsPerCodedSample == 16
	format := m.One(6, 0x10, 0x11)
	if isDeep {
		format = 0x11
	} else if number > 0 {
		format = int(m.Clip.Packets[0][0]) // The formats have different pages.
	}
	var codes, skips []int
	var vectors []byte // The pictures with 16 bits have some of the vectors after the pixels.
	pixels := apart(m, func() {
		if isDeep {
			m.Little(0)
		}
		for y := 0; y < m.Height; y += 8 {
			for x := 0; x < m.Width; x += 8 {
				if format == 0x11 {
					codes = append(codes, addMVEBlock(m, x, y, number, isDeep, &vectors))
					continue
				}
				isChange := format == 6 || number < 3 || m.IntN(3) != 0
				if skips = append(skips, 0); !isChange {
					continue
				}
				skips[len(skips)-1] = 1
				code := 0
				if kind := m.IntN(3); kind == 1 && y >= 8 {
					moveX, moveY := mveMove(m, x, y, true)
					code = 0x4000 + moveY*m.Width + moveX
				} else if kind == 2 && number > 0 {
					moveX, moveY := mveMove(m, x, y, false)
					code = 0xC000 + moveY*m.Width + moveX
				} else {
					m.Noise(64)
				}
				codes = append(codes, code)
			}
		}
		if isDeep {
			binary.LittleEndian.PutUint16(m.Data, uint16(len(m.Data)))
			m.Data = append(m.Data, vectors...)
		}
	})
	table := apart(m, func() {
		if format != 0x11 {
			m.Little(codes...)
			return
		}
		for i := 0; i < len(codes); i += 2 {
			add(m, append(codes, 0)[i]|append(codes, 0)[i+1]<<4)
		}
	})
	add(m, format, 1)
	flags := apart(m, func() {
		if format != 0x10 {
			return
		}
		// Each word has 15 flags, and a bit that shows the end.
		for ; len(skips) > 0; skips = skips[min(15, len(skips)):] {
			v := 0
			for _, skip := range skips[:min(15, len(skips))] {
				v = v<<1 | skip
			}
			used := min(15, len(skips))
			m.Little((v<<1 | 1) << (15 - used))
		}
	})
	if format == 6 {
		m.Little(14+len(table)+len(pixels), 0, 0)
		m.Noise(14)
		m.Data = append(append(m.Data, table...), pixels...)
		return
	}
	m.Little(14+len(pixels), len(table), len(flags))
	m.Noise(14)
	m.Data = append(append(append(m.Data, pixels...), table...), flags...)
}

// addMVEBlock adds the data of a block with an operation code. It returns the code.
//
// Parameters:
//   - m: the packet.
//   - x, y: the position of the block.
//   - number: the number of the picture.
//   - isDeep: the pixels have 16 bits.
//   - vectors: the vectors that are not between the pixels.
func addMVEBlock(m *codectest.Maker, x, y, number int, isDeep bool, vectors *[]byte) int {
	code := m.IntN(16)
	if number < 2 && (code < 2 || code == 2 || code == 6 || code == 15) || number == 0 && code < 7 || !isDeep && code == 6 {
		code = 7 + m.IntN(8)
	}
	switch code {
	case 0, 1:
	case 2, 3, 4:
		v := m.IntN(256)
		moveX, moveY := v&15-8, v>>4-8
		if code != 4 {
			if moveX, moveY = 8+v%7, v/7; v >= 56 {
				moveX, moveY = (v-56)%29-14, (v-56)/29+8
			}
			if code == 3 {
				moveX, moveY = -moveX, -moveY
			}
		}
		if x+moveX < 0 || x+moveX+8 > m.Width || y+moveY < 0 || y+moveY+8 > m.Height {
			add(m, make([]int, 64)...)
			if isDeep {
				m.Noise(64)
			}
			return 11
		}
		if isDeep {
			*vectors = append(*vectors, byte(v))
		} else {
			add(m, v)
		}
	case 5, 6:
		moveX, moveY := mveMove(m, x, y, false)
		add(m, moveX, moveY)
	case 11:
		m.Noise(64)
		if isDeep {
			m.Noise(64)
		}
	default:
		// The number of bytes depends on the colors.
		size := 1
		if isDeep {
			size = 2
		}
		colors := make([]int, 4)
		color := func(count int) (isSplit bool) {
			for i := range count {
				colors[i] = m.IntN(1 << (8 * size))
				add(m, colors[i])
				if isDeep {
					add(m, colors[i]>>8)
				}
			}
			if isDeep {
				return colors[0]&0x8000 != 0
			}
			return colors[0] > colors[1]
		}
		switch code {
		case 7:
			if color(2) {
				m.Noise(2)
			} else {
				m.Noise(8)
			}
		case 8, 10:
			count := 2 + (code - 8)
			if color(count) {
				m.Noise(2 * count)
				color(count)
				m.Noise(2 * count)
				break
			}
			m.Noise(count)
			for range 3 {
				color(count)
				m.Noise(count)
			}
		case 9:
			isWide := color(4)
			isHigh := colors[2] > colors[3]
			if isDeep {
				isHigh = colors[2]&0x8000 != 0
			}
			switch {
			case isWide:
				m.Noise(8)
			case isHigh:
				m.Noise(4)
			default:
				m.Noise(16)
			}
		case 12:
			m.Noise(16 * size)
		case 13:
			m.Noise(4 * size)
		case 14:
			m.Noise(size)
		case 15:
			if !isDeep {
				m.Noise(2)
			}
		}
	}
	return code
}

// addLCW adds commands of the "format 80" of Westwood Studios with random bytes.
//
// Parameters:
//   - m: the packet.
//   - size: the number of bytes after the decompression.
func addLCW(m *codectest.Maker, size int) {
	isRelative := m.IntN(2) == 0
	if isRelative {
		add(m, 0)
	} else {
		add(m, 0x81)
		m.Noise(1)
		size--
	}
	at := 1
	if isRelative {
		at = 0
	}
	for size += at; at < size; {
		left := size - at
		position := func(from int) {
			if isRelative {
				from = at - from
			}
			m.Little(from)
		}
		kind, count := m.IntN(5), 3+m.IntN(62)
		if at == 0 || left < 70 {
			kind = 0
		}
		from := m.IntN(max(min(at, 0xFFFF), 1))
		switch kind {
		case 0:
			count = min(count, left, 63)
			add(m, 0x80|count)
			m.Noise(count)
		case 1:
			count = 3 + m.IntN(7)
			from = 1 + m.IntN(min(at, 0xFFF))
			add(m, (count-3)<<4|from>>8, from)
		case 2:
			add(m, 0xC0|(count-3))
			position(from)
		case 3:
			count = 1 + m.IntN(left)
			add(m, 0xFE)
			m.Little(count)
			m.Noise(1)
		default:
			count = 1 + m.IntN(left)
			add(m, 0xFF)
			m.Little(count)
			position(from)
		}
		at += count
	}
	add(m, 0x80)
}

// addChunk adds a chunk with a name and a size.
//
// Parameters:
//   - m: the packet.
//   - name: the name.
//   - fill: adds the data.
func addChunk(m *codectest.Maker, name string, fill func()) {
	data := apart(m, fill)
	m.Data = append(m.Data, name...)
	m.Big32(len(data))
	m.Data = append(m.Data, data...)
	if len(data)%2 != 0 {
		add(m, 0)
	}
}

// makeWestwood makes a picture of Westwood Studios.
//
// Parameters:
//   - m: the packet.
func makeWestwood(m *codectest.Maker) {
	if isFirst(m) {
		m.Width, m.Height = 4+m.Width&^3, 4+m.Height&^3
		m.Clip.Extradata = make([]byte, 42)
		h := m.Clip.Extradata
		h[0] = byte(1 + m.IntN(2))
		binary.LittleEndian.PutUint16(h[6:], uint16(m.Width))
		binary.LittleEndian.PutUint16(h[8:], uint16(m.Height))
		h[10], h[11], h[13], h[14] = 4, byte(m.One(2, 4)), byte(1+m.IntN(3)), byte(m.IntN(2))
	}
	h := m.Clip.Extradata
	blocks, isDeep := m.Width/4*(m.Height/int(h[11])), h[14] == 0
	if !isDeep && m.IntN(3) != 0 {
		addChunk(m, "CPL0", func() { m.Noise(3 * (1 + m.IntN(256))) })
	}
	switch size := 1000 + m.IntN(60000); {
	case isFirst(m) || m.IntN(3) == 0:
		addChunk(m, "CBFZ", func() { addLCW(m, size) })
	case m.IntN(3) == 0:
		addChunk(m, "CBF0", func() { m.Noise(size) })
	}
	if !isDeep {
		addChunk(m, "VPTZ", func() { addLCW(m, 2*blocks) })
		addChunk(m, "CBP0", func() { m.Noise(1 + m.IntN(3000)) })
		return
	}
	addChunk(m, "VPTR", func() {
		for y := 0; y < m.Height; y += int(h[11]) {
			for left := m.Width / 4; left > 0; {
				kind, block, count := m.IntN(7), m.IntN(0x2000), 1
				if kind == 0 && isFirst(m) || kind < 3 && left < 1+kind {
					kind = 3
				}
				switch kind {
				case 0:
					block = 1 + m.IntN(left)
					count = block
				case 1, 2:
					groups := m.IntN(min((left-1-kind)/2, 31) + 1)
					block, count = groups<<8|block&0xFF, 2*groups+1+kind
				}
				m.Little(kind<<13 | block)
				if kind == 2 {
					m.Noise(count - 1)
				} else if kind > 4 {
					count = 1 + m.IntN(left)
					add(m, count)
				}
				left -= count
			}
		}
	})
}

// addXan adds commands of the compression that Origin Systems and Electronic Arts use.
//
// Parameters:
//   - m: the packet.
//   - size: the number of bytes after the decompression.
//   - noise: makes a new byte.
func addXan(m *codectest.Maker, size int, noise func() int) {
	literals := func(count int) {
		for range count {
			add(m, noise())
		}
	}
	for at := 0; at < size; {
		left := size - at
		if at == 0 || left < 120 || m.IntN(4) == 0 {
			if left < 4 {
				add(m, 0xFC|left)
				literals(left)
				return
			}
			count := 4 * (1 + m.IntN(min(left/4, 28)))
			add(m, 0xE0|(count-4)>>2)
			literals(count)
			at += count
			continue
		}
		plain := m.IntN(4)
		at += plain
		from := func(most int) int { return m.IntN(min(at, most)) }
		switch m.IntN(3) {
		case 0:
			count, back := 3+m.IntN(8), from(0x400)
			add(m, back>>8<<5|(count-3)<<2|plain, back)
			literals(plain)
			at += count
		case 1:
			count, back := 4+m.IntN(64), from(0x4000)
			add(m, 0x80|(count-4), plain<<6|back>>8, back)
			literals(plain)
			at += count
		default:
			count, back := 5+m.IntN(min(left-plain-4, 0x400)), from(0x20000)
			add(m, 0xC0|back>>16<<4|(count-5)>>8<<2|plain, back>>8, back, count-5)
			literals(plain)
			at += count
		}
	}
	add(m, 0xFC)
}

// tree is a random Huffman tree. The numbers below the number of symbols are symbols, and the other numbers are nodes. The root is
// the last node.
type tree struct {
	symbols int
	nodes   [][2]int
}

// newTree makes a tree.
//
// Parameters:
//   - m: gives the random numbers.
//   - symbols: the number of symbols.
func newTree(m *codectest.Maker, symbols int) *tree {
	t := &tree{symbols: symbols}
	items := m.Perm(symbols)
	for len(items) > 1 {
		i := m.IntN(len(items) - 1)
		t.nodes = append(t.nodes, [2]int{items[i], items[i+1]})
		items[i+1] = symbols + len(t.nodes) - 1
		items = append(items[:i], items[i+1:]...)
	}
	return t
}

// codes returns the bits of the code for each symbol, from the root.
func (t *tree) codes() [][]int {
	codes := make([][]int, t.symbols)
	var visit func(node int, bits []int)
	visit = func(node int, bits []int) {
		if node < t.symbols {
			codes[node] = append([]int(nil), bits...)
			return
		}
		visit(t.nodes[node-t.symbols][0], append(bits, 0))
		visit(t.nodes[node-t.symbols][1], append(bits, 1))
	}
	visit(t.symbols+len(t.nodes)-1, nil)
	return codes
}

// makeXan makes a picture of the game "Wing Commander III".
//
// Parameters:
//   - m: the packet.
func makeXan(m *codectest.Maker) {
	if isFirst(m) || m.IntN(4) == 0 {
		addChunk(m, "PALT", func() { m.Noise(3 * 256) })
	}
	if m.IntN(3) == 0 {
		addChunk(m, "SHOT", func() { m.Little32(m.IntN(3)) })
	}
	size := m.Width * m.Height
	var commands []int
	pixels := 0
	var sizes, vectors []byte
	for at, isKept := 0, false; at < size; {
		left := size - at
		count, isVector := 1+m.IntN(min(left, 400)), !isFirst(m) && m.IntN(3) == 0
		first := 0
		if isVector {
			first, isKept = 10, false
			moveX, moveY := m.IntN(16)-8, m.IntN(16)-8
			x, y := at%m.Width+moveX, at/m.Width+moveY
			if x < 0 || x >= m.Width || y < 0 || y*m.Width+x+count > size {
				moveX, moveY = 0, 0
			}
			vectors = append(vectors, byte(moveX<<4|moveY&15))
		} else {
			if !isKept && isFirst(m) {
				commands = append(commands, 0)
				isKept = true
			}
			if isKept = !isKept; !isKept {
				pixels += count
			}
		}
		switch {
		case count <= 8 && (!isVector || count >= 2):
			commands = append(commands, first+count)
		case count < 256 && m.IntN(3) != 0:
			commands = append(commands, first+9)
			sizes = append(sizes, byte(count))
		case m.IntN(2) == 0:
			commands = append(commands, first+10)
			sizes = append(sizes, byte(count>>8), byte(count))
		default:
			commands = append(commands, first+11)
			sizes = append(sizes, 0, byte(count>>8), byte(count))
		}
		at += count
	}
	const end = 22
	t := newTree(m, end+1)
	w := bitio.NewLittleWriter(nil)
	codes := t.codes()
	for _, command := range append(commands, end) {
		for _, bit := range codes[command] {
			w.Bits(1, uint32(bit))
		}
	}
	addChunk(m, "VGA ", func() {
		m.Little(0, 0, 0, 0)
		part := func(number int, fill func()) {
			binary.LittleEndian.PutUint16(m.Data[2*number:], uint16(len(m.Data)))
			fill()
		}
		part(0, func() {
			add(m, len(t.nodes))
			for branch := range 2 {
				for _, node := range t.nodes {
					add(m, node[branch])
				}
			}
			m.Data = append(m.Data, w.Bytes()...)
		})
		part(1, func() { m.Data = append(append(m.Data, sizes...), 0) })
		part(2, func() { m.Data = append(append(m.Data, vectors...), 0) })
		part(3, func() {
			if m.IntN(2) == 0 {
				add(m, 1)
				m.Noise(pixels)
				return
			}
			add(m, 2)
			addXan(m, pixels, func() int { return m.IntN(256) })
		})
	})
}

// makeXXan makes a picture of the game "Wing Commander IV".
//
// Parameters:
//   - m: the packet.
func makeXXan(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^1, 2), max(m.Height, 8)
	kind := m.IntN(2)
	if isFirst(m) {
		kind = 0
	}
	m.Little32(kind, 0, 0)
	if kind == 1 {
		m.Noise(4)
	}
	const end = 40
	t := newTree(m, end+1)
	add(m, len(t.nodes), end)
	for _, node := range t.nodes {
		add(m, node[0], node[1])
	}
	w := bitio.NewWriter(nil)
	codes := t.codes()
	put := func(symbol int) {
		for _, bit := range codes[symbol] {
			w.Bits(1, uint32(bit))
		}
	}
	for range m.Width * m.Height / 2 {
		put(m.IntN(end))
	}
	put(end)
	m.Data = append(m.Data, w.Bytes()...)
	if isFirst(m) || m.IntN(3) == 0 {
		binary.LittleEndian.PutUint32(m.Data[4:], uint32(len(m.Data)-4))
		mode, colors, least := m.IntN(2), 1+m.IntN(255), 0
		if isFirst(m) {
			least = 1 // The number 0 does not change the color.
		}
		m.Little(mode, colors)
		m.Noise(2 * colors)
		addXan(m, m.Width*m.Height/4, func() int { return least + m.IntN(colors+1-least) })
	}
	if kind == 0 && m.IntN(2) == 0 {
		binary.LittleEndian.PutUint32(m.Data[8:], uint32(len(m.Data)-8))
		addXan(m, m.Width*m.Height/2, func() int { return m.IntN(4) })
	}
}

// makeRoQ makes a picture of id Software.
//
// Parameters:
//   - m: the packet.
func makeRoQ(m *codectest.Maker) {
	if isFirst(m) {
		m.Width, m.Height = 16+m.Width&^15, 16+m.Height&^15
	}
	if isFirst(m) || m.IntN(2) == 0 {
		cells, groups := 1+m.IntN(256), 1+m.IntN(256)
		if isFirst(m) {
			cells, groups = 256, 256
		}
		size := 6*cells + 4*groups
		m.Little(0x1002)
		m.Little32(size)
		add(m, groups, cells)
		m.Noise(size)
	}
	moveX, moveY := m.IntN(9)-4, m.IntN(9)-4
	at := len(m.Data)
	m.Little(0x1011)
	m.Little32(0)
	add(m, moveY, moveX)
	var words []int // The positions of the words with commands.
	count := 0
	var block func(x, y, size int)
	block = func(x, y, size int) {
		if count%8 == 0 {
			words = append(words, len(m.Data))
			m.Little(0)
		}
		command, word := 2+m.IntN(2), words[len(words)-1]
		if !isFirst(m) {
			command = m.IntN(4)
		}
		v := binary.LittleEndian.Uint16(m.Data[word:]) | uint16(command)<<(14-count%8*2)
		binary.LittleEndian.PutUint16(m.Data[word:], v)
		count++
		switch {
		case command == 1, command == 2:
			m.Noise(1)
		case command == 3 && size == 4:
			m.Noise(4)
		case command == 3:
			for i := range 4 {
				block(x+i&1*4, y+i>>1*4, 4)
			}
		}
	}
	for y := 0; y < m.Height; y += 16 {
		for x := 0; x < m.Width; x += 16 {
			for i := range 4 {
				block(x+i&1*8, y+i>>1*8, 8)
			}
		}
	}
	binary.LittleEndian.PutUint32(m.Data[at+2:], uint32(len(m.Data)-at-8))
}

// queue puts groups of bits between the other data of a packet. It starts with 32 bits, and gets 16 bits when 16 or fewer remain.
type queue struct {
	*codectest.Maker
	slots []int // The positions of the bytes for the next bits.
	used  int   // The number of bits in the first of these bytes.
}

// reserve adds space for more bits.
//
// Parameters:
//   - count: the number of bytes.
func (q *queue) reserve(count int) {
	for range count {
		q.slots = append(q.slots, len(q.Data))
		add(q.Maker, 0)
	}
}

// put adds bits.
//
// Parameters:
//   - count: the number of bits.
//   - v: the bits. The first bit is the least significant one.
func (q *queue) put(count, v int) int {
	for i := range count {
		q.Data[q.slots[0]] |= byte(v >> i & 1 << q.used)
		if q.used++; q.used == 8 {
			q.slots, q.used = q.slots[1:], 0
		}
	}
	if 8*len(q.slots)-q.used <= 16 {
		q.reserve(2)
	}
	return v
}

// makeGremlin makes a picture of Gremlin Interactive.
//
// Parameters:
//   - m: the packet.
func makeGremlin(m *codectest.Maker) {
	const preamble = 4096
	kind, scale, size := m.One(0, 1, 2, 3, 5, 6, 6, 8, 8), m.IntN(4), m.Width*m.Height
	if isFirst(m) {
		kind = m.IntN(2)
	}
	skip := 0
	if kind > 4 && m.IntN(3) == 0 {
		skip = m.IntN(size)
	}
	m.Little32(kind | scale<<4 | skip<<8)
	f, q := newFlags(m, 8, true, false), &queue{Maker: m}
	tag := func(v int) int {
		f.put(v >> 1)
		f.put(v & 1)
		return v
	}
	copies := func() int {
		count := m.IntN(16)
		m.Noise(1)
		m.Data[len(m.Data)-1] = byte(m.IntN(16)<<4 | count)
		m.Noise(1)
		return count + 3
	}
	switch kind {
	case 0, 1:
		m.Noise(768)
	case 2, 5:
		for at := skip; at < size; {
			switch v := tag(m.IntN(kind/2 + 2)); {
			case kind == 2 && v == 3:
			case v == 0:
				m.Noise(1)
				at++
			case v == 1:
				at += copies()
			case v == 2 && kind == 2:
				count := m.IntN(20)
				add(m, count)
				at += count + 2
			case v == 2:
				count := 1 + m.IntN(20)
				if m.IntN(4) == 0 {
					add(m, 255)
					m.Little(count)
				} else {
					add(m, count)
				}
				at += count + 1
			default:
				count := m.IntN(4)
				add(m, m.IntN(64)<<2|count)
				at += count + 2
			}
		}
		m.Noise(2)
	case 6, 8:
		q.reserve(4)
		for at := skip; at < size; {
			at += addGremlin(m, q, kind == 8)
		}
		m.Noise(3)
	}
}

// addGremlin adds a command of the types 6 and 8. It returns the number of pixels.
//
// Parameters:
//   - m: the packet.
//   - q: the bits.
//   - hasLongCopies: the type is 8.
func addGremlin(m *codectest.Maker, q *queue, hasLongCopies bool) int {
	switch q.put(2, m.IntN(4)) {
	case 0:
		if q.put(1, m.IntN(2)) == 0 {
			m.Noise(1)
			return 1
		}
		count := 2
		for size := 1; ; size++ {
			v := m.IntN(1 << size)
			if size == 6 {
				v = 0
			}
			q.put(size, v)
			if count += v; v != 1<<size-1 {
				break
			}
		}
		m.Noise(count)
		return count
	case 1:
		if q.put(1, m.IntN(2)) == 0 {
			return q.put(4, m.IntN(16)) + 2
		}
		v := m.IntN(0x80)
		if m.IntN(4) != 0 {
			add(m, v)
			return v + 18
		}
		add(m, 0x80|v&1, 2*v)
		return v&1<<8 + 2*v + 146
	case 2:
		size := q.put(2, m.IntN(4))
		if size == 3 {
			m.Noise(1)
			return 2 + int(m.Data[len(m.Data)-1])>>7
		}
		offset := m.IntN(0xFFF)
		if m.IntN(3) == 0 {
			offset = 0xF80 + m.IntN(0x7F)
		}
		q.put(4, offset>>8)
		add(m, offset)
		if size != 0 || offset <= 0xF80 {
			return size + 3
		}
		return (offset&15 + 2) * 2
	}
	v := m.IntN(256)
	add(m, v)
	count := v>>4 + 6
	switch {
	case !hasLongCopies && v>>4 == 15:
		m.Noise(1)
		count = int(m.Data[len(m.Data)-1]) + 21
	case hasLongCopies && v >= 0x80:
		q.put(4, m.IntN(16))
		if count = v&0x3F + 14; v >= 0xC0 {
			count = v&0x3F + 8
		}
	}
	m.Noise(1)
	return count
}

// makeUlti makes a picture of IBM.
//
// Parameters:
//   - m: the packet.
func makeUlti(m *codectest.Maker) {
	if isFirst(m) {
		m.Width, m.Height = 8+m.Width&^7, 8+m.Height&^7
	}
	isDetailed, isOnce, hasColors := false, false, false
	for left := m.Width * m.Height / 64; left > 0; {
		switch m.IntN(8) {
		case 0:
			isDetailed = !isDetailed
			v := 0
			if isDetailed {
				v = 1
			}
			add(m, 0x70, v)
		case 1:
			isOnce = true
			add(m, 0x71)
		case 2:
			hasColors = !hasColors
			add(m, 0x72)
		case 3:
			if !isFirst(m) {
				count := m.IntN(10)
				add(m, 0x74, count)
				if count < left {
					left -= count
				}
			}
		default:
			kinds, apiece := 0, hasColors || isOnce
			for i := range 4 {
				kind := 1 + m.IntN(3)
				if !isFirst(m) {
					kind = m.IntN(4)
				}
				kinds |= kind << (2 * i)
			}
			if kinds&0xF8 == 0x70 {
				continue
			}
			add(m, kinds)
			if !apiece && kinds != 0 {
				m.Noise(1)
			}
			for i := range 4 {
				kind := kinds >> (6 - 2*i) & 3
				if apiece && kind != 0 {
					m.Noise(1)
				}
				sizes := [4]int{0, 1, 2, 4}
				if isDetailed {
					sizes = [4]int{0, 1, 3, 12}
				}
				m.Noise(sizes[kind])
			}
			isOnce = false
			left--
		}
	}
	add(m, 0x73)
}

// makeTGV makes a picture of Electronic Arts.
//
// Parameters:
//   - m: the packet.
func makeTGV(m *codectest.Maker) {
	if isFirst(m) {
		m.Width, m.Height = 4+m.Width&^3, 4+m.Height&^3
	}
	if isFirst(m) || m.IntN(4) == 0 {
		m.Data = append(m.Data, "kVGT\x00\x00\x00\x00"...)
		colors := m.IntN(257)
		m.Little(m.Width, m.Height, 0, colors, 0, 0)
		m.Noise(3 * colors)
		size := m.Width * m.Height
		if m.IntN(2) == 0 {
			add(m, 0x10, 0xFB)
		} else {
			add(m, 0x11, 0xFB, 0, 0, 0)
		}
		add(m, size>>16, size>>8, size)
		addXan(m, size, func() int { return m.IntN(256) })
		return
	}
	m.Data = append(m.Data, "fVGT\x00\x00\x00\x00"...)
	vectors, plain, packed := m.IntN(50), 1+m.IntN(20), m.IntN(20)
	size := bits.Len(uint(vectors + plain + packed))
	m.Little(vectors, plain, packed, size, 0, 0)
	w := bitio.NewLittleWriter(nil)
	moves := make([][2]int, vectors)
	for i := range moves {
		moves[i] = [2]int{m.IntN(33) - 16, m.IntN(17) - 8}
		w.Bits(10, uint32(moves[i][0]&0x3FF))
		w.Bits(10, uint32(moves[i][1]&0x3FF))
	}
	m.Data = append(m.Data, w.Bytes()...)
	for (len(m.Data)-20)%4 != 0 {
		add(m, 0)
	}
	m.Noise(16*plain + 8*packed)
	w = bitio.NewLittleWriter(nil)
	for y := 0; y < m.Height; y += 4 {
		for x := 0; x < m.Width; x += 4 {
			number := m.IntN(vectors + plain + packed)
			if number < vectors {
				if x, y := x+moves[number][0], y+moves[number][1]; x < 0 || x+4 > m.Width || y < 0 || y+4 > m.Height {
					number = vectors
				}
			}
			w.Bits(size, uint32(number))
		}
	}
	m.Data = append(m.Data, w.Bytes()...)
}

// makeMotionPixels makes a picture of Sirius Publishing.
//
// Parameters:
//   - m: the packet.
func makeMotionPixels(m *codectest.Maker) {
	if isFirst(m) {
		m.Clip.Extradata = []byte{byte(m.One(4, 5)), byte(m.One(0, 2))}
	}
	w := bitio.NewWriter(nil)
	position := bits.Len(uint(m.Width * m.Height))
	hasFirst := false // A rectangle starts at the first pixel.
	for kind := range 2 {
		if kind == 0 && m.Clip.Extradata[1] == 0 {
			continue
		}
		counts := [2]int{m.IntN(4), m.IntN(10)}
		if kind == 0 && isFirst(m) {
			counts = [2]int{} // These parts do not change.
		}
		w.Bits(12, uint32(counts[0]))
		w.Bits(12, uint32(counts[1]))
		for i, size := range []int{8, 4} {
			for range counts[i] {
				at := m.IntN(m.Width * m.Height)
				hasFirst = hasFirst || at == 0
				w.Bits(position, uint32(at))
				w.Bits(size, uint32(m.IntN(16)))
				w.Bits(size, uint32(m.IntN(16)))
				if kind == 1 {
					w.Bits(15, uint32(m.IntN(1<<15)))
				}
			}
		}
	}
	count := 1 + m.IntN(15)
	w.Bits(4, uint32(count))
	if !hasFirst {
		w.Bits(15, uint32(m.IntN(1<<15)))
	}
	if count == 1 {
		w.Bits(4, uint32(m.IntN(16)))
	} else {
		w.Bits(4, 15)
		for range count {
			w.Bits(4, uint32(m.IntN(15)))
		}
		var node func(count int)
		node = func(count int) {
			if count == 1 {
				w.Bits(1, 0)
				return
			}
			left := 1 + m.IntN(count-1)
			w.Bits(1, 1)
			node(left)
			node(count - left)
		}
		node(count)
	}
	w.Bits(18, 1)
	if m.Clip.Extradata[0] != 5 {
		w.Bits(18, 1)
	}
	m.Data = append(m.Data, w.Bytes()...)
	m.Noise(m.Width*m.Height*4 + 4)
	m.Data = m.Data[:len(m.Data)&^3]
	for i := 0; i < len(m.Data); i += 4 {
		binary.BigEndian.PutUint32(m.Data[i:], binary.LittleEndian.Uint32(m.Data[i:]))
	}
}

// makeMovie makes a packet of 4X Movie.
func makeMovie(m *codectest.Maker) {
	if isFirst(m) {
		m.Width, m.Height = (m.Width+15)&^15, (m.Height+15)&^15
		m.Clip.Extradata = []byte{byte(m.IntN(256)), 0, byte(1 + m.IntN(3)), 0}
	}
	isOld := m.Clip.Extradata[2] == 1
	kind := []string{"ifr2", "ifrm", "pfrm", "pfr2", "cfrm"}[m.IntN(5)]
	if isOld && kind == "cfrm" {
		kind = "pfrm"
	}
	m.Data = append(m.Data, kind...)
	m.Little32(0)
	blocks := m.Width / 16 * (m.Height / 16)
	switch kind {
	case "ifr2":
		m.Noise(8*blocks + 12)
	case "ifrm":
		const values, prefixes, table = 800, 400, 20
		m.Little32(0, values*blocks)
		m.Noise(values * blocks)
		m.Little32((table + prefixes*blocks) / 4)
		m.Noise(4)
		// The symbols 0 to 15 have no runs, thus they are correct for all coefficients.
		add(m, 0, 15)
		for range 16 {
			add(m, 1+m.IntN(255))
		}
		add(m, 0, 0)
		m.Noise(prefixes * blocks)
	default:
		types, words, vectors := 128*blocks, 1024*blocks, 256*blocks
		if isOld {
			m.Little(types, words)
		} else {
			if m.Little32(m.IntN(3)); kind == "cfrm" {
				m.Little32(0)
			}
			m.Noise(8)
			m.Little32(types, words, vectors)
		}
		m.Noise(types + words)
		for range vectors {
			switch {
			case m.IntN(300) == 0:
				m.Noise(1)
			case isOld:
				add(m, 0x88)
			default:
				add(m, 0)
			}
		}
	}
}
