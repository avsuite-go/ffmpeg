// Random packets for the tests of the decoders for old computer games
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
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// makers gives the function that makes a packet for each codec.
var makers = map[avcodec.ID]func(m *codectest.Maker){
	"4xm":             makeMovie,
	"bethsoftvid":     makeBethsoft,
	"bfi":             makeBFI,
	"bmv_video":       makeBMV,
	"c93":             makeC93,
	"cmv":             makeCMV,
	"dfa":             makeDFA,
	"dsicinvideo":     makeCIN,
	"dxa":             makeDXA,
	"idcin":           makeIDCIN,
	"jv":              makeJV,
	"kmvc":            makeKMVC,
	"mmvideo":         makeMM,
	"paf_video":       makePAF,
	"rl2":             makeRL2,
	"tiertexseqvideo": makeTiertex,
	"tmv":             makeTMV,
	"vmdvideo":        makeVMD,
	"gdv":             makeGremlin,
	"hnm4video":       makeHNM,
	"interplayvideo":  makeInterplay,
	"motionpixels":    makeMotionPixels,
	"roq":             makeRoQ,
	"tgv":             makeTGV,
	"ulti":            makeUlti,
	"ws_vqa":          makeWestwood,
	"xan_wc3":         makeXan,
	"xan_wc4":         makeXXan,
	"yop":             makeYOP,
}

// names has the decoders with a name that is different from the codec.
var names = map[avcodec.ID]string{"cmv": "eacmv", "idcin": "idcinvideo", "roq": "roqvideo", "tgv": "eatgv", "ulti": "ultimotion", "ws_vqa": "vqavideo"}

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) {
	for id, fill := range makers {
		name, count := string(id), 60
		if names[id] != "" {
			name = names[id]
		}
		if id == "bmv_video" {
			count = 10 // The pictures are large.
		}
		codectest.CompareRandom(t, name, id, count, 4, fill)
	}
}

// FuzzDecoders sends damaged packets to the decoders.
func FuzzDecoders(f *testing.F) { codectest.FuzzRandom(f, makers) }

// add adds bytes to a packet.
//
// Parameters:
//   - m: the packet.
//   - values: the bytes.
func add(m *codectest.Maker, values ...int) {
	for _, v := range values {
		m.Data = append(m.Data, byte(v))
	}
}

// apart makes data that is not a part of the packet.
//
// Parameters:
//   - m: the packet.
//   - fill: adds the data to the packet.
func apart(m *codectest.Maker, fill func()) []byte {
	saved := m.Data
	m.Data = nil
	fill()
	data := m.Data
	m.Data = saved
	return data
}

// isFirst tells if the packet is the first one of a clip.
//
// Parameters:
//   - m: the packet.
func isFirst(m *codectest.Maker) bool { return len(m.Clip.Packets) == 0 }

// flags puts flags between the other data of a packet.
type flags struct {
	*codectest.Maker
	size   int  // The number of bits in a group of flags.
	isHigh bool // The first flag is in the highest bit.
	isSoon bool // The next group comes immediately after the last flag.
	at     int  // The position of the current group.
	used   int  // The number of used bits.
}

// newFlags starts the first group of flags.
//
// Parameters:
//   - m: the packet.
//   - size: the number of bits in a group.
//   - isHigh, isSoon: refer to [flags].
func newFlags(m *codectest.Maker, size int, isHigh, isSoon bool) *flags {
	f := &flags{Maker: m, size: size, isHigh: isHigh, isSoon: isSoon, used: size}
	if isSoon {
		f.start()
	}
	return f
}

// start starts a group.
func (f *flags) start() {
	f.at, f.used = len(f.Data), 0
	f.Data = append(f.Data, make([]byte, f.size/8)...)
}

// put adds a flag, and returns it.
//
// Parameters:
//   - v: the flag, 0 or 1.
func (f *flags) put(v int) int {
	if f.used == f.size {
		f.start()
	}
	bit := f.used
	if f.isHigh {
		bit = f.size - 1 - bit
	}
	f.Data[f.at+bit/8] |= byte(v << (bit % 8))
	if f.used++; f.used == f.size && f.isSoon {
		f.start()
	}
	return v
}

// makeBethsoft makes a picture of Bethesda Softworks.
//
// Parameters:
//   - m: the packet.
func makeBethsoft(m *codectest.Maker) {
	if !isFirst(m) && m.IntN(3) == 0 {
		add(m, 2)
		m.Noise(768)
		return
	}
	kind, left := m.One(1, 3, 3, 4), m.Width*m.Height
	if isFirst(m) {
		kind = 3
	}
	add(m, kind)
	if kind == 4 {
		y := m.IntN(m.Height)
		m.Little(y)
		left -= y * m.Width
	}
	for left > 0 {
		count := 1 + m.IntN(min(left, 127))
		if left -= count; m.IntN(8) == 0 {
			count = min(count+m.IntN(20), 127)
		}
		switch {
		case m.IntN(2) == 0:
			add(m, count)
			m.Noise(count)
		case kind == 3:
			add(m, count|0x80, m.IntN(256))
		default:
			add(m, count|0x80)
		}
	}
	m.Noise(m.IntN(2))
}

// makeBFI makes a picture of the game "Brute Force & Ignorance".
//
// Parameters:
//   - m: the packet.
func makeBFI(m *codectest.Maker) {
	m.Width &^= 1
	m.Width = max(m.Width, 2)
	if m.Clip.Extradata == nil {
		m.Clip.Extradata = apart(m, func() { m.Noise(3 * (1 + m.IntN(256))) })
	}
	m.Noise(4)
	size := m.Width * m.Height
	for at := 0; at < size; {
		kind := m.IntN(4)
		if isFirst(m) {
			kind = m.One(0, 1, 3) // The C version starts with a screen that is not black.
		}
		unit := []int{1, 4, 1, 2}[kind]
		most := (size - at) / unit
		if most == 0 {
			kind, unit, most = 0, 1, size-at
		}
		count := 1 + m.IntN(min(most, 60))
		isLong := m.IntN(3) == 0
		if isLong {
			count = 1 + m.IntN(min(most, 250))
		}
		at += count * unit
		offset := 1 + m.IntN(max(at-count*unit, 1))
		switch {
		case kind == 1 && isLong:
			add(m, 1<<6, count)
			m.Little(offset)
		case kind == 1:
			add(m, 1<<6|count, min(offset, 255))
		case isLong:
			add(m, kind<<6)
			m.Little(count)
		default:
			add(m, kind<<6|count)
		}
		switch kind {
		case 0:
			m.Noise(count)
		case 3:
			m.Noise(2)
		}
	}
	m.Noise(1)
}

// makeBMV makes a picture of the game "Discworld II".
//
// Parameters:
//   - m: the packet.
func makeBMV(m *codectest.Maker) {
	m.Width, m.Height = 640, 429
	size := m.Width * m.Height
	header, offset := m.One(0, 3, 4, 4, 4), 0
	switch header {
	case 3:
		offset = -m.Width
	case 4:
		offset = m.One(m.IntN(3000), -m.IntN(640), -m.IntN(3000), -1, 1)
	}
	header |= m.IntN(16) << 4
	if m.IntN(2) == 0 {
		header |= 8
	}
	add(m, header)
	if header&0x20 != 0 {
		add(m, 1)
		m.Noise(65)
	}
	if header&0x10 != 0 {
		m.Noise(10 - header>>7*2)
	}
	if header&8 != 0 {
		m.Noise(768)
	}
	if header&4 != 0 {
		m.Little(offset)
	}
	isForward := offset >= 0 || offset <= -m.Width
	pixels := apart(m, func() {
		half := -1 // The position of a byte with 4 free bits.
		put := func(v int) {
			if half >= 0 {
				m.Data[half] |= byte(v << 4)
				half = -1
				return
			}
			half = len(m.Data)
			add(m, v)
		}
		for left, mode := size, 0; left > 0; {
			count := 1 + m.IntN(min(left, m.One(6, 100, 20000)))
			first := size - left
			if !isForward {
				first = left - count
			}
			canCopy := first+m.Width >= offset && first+m.Width+offset >= 0 && size-first >= offset+count
			bit := m.IntN(2)
			if next := (mode+bit)%3 + 1; next == 1 && !canCopy {
				bit ^= 1
			}
			mode = (mode+bit)%3 + 1
			for v := (count+1)<<1 | bit; ; v >>= 2 {
				if v < 16 {
					put(v)
					break
				}
				put(v & 3)
			}
			if mode == 2 {
				m.Noise(count)
			}
			left -= count
		}
	})
	if !isForward {
		slices.Reverse(pixels)
	}
	m.Data = append(m.Data, pixels...)
}

// makeC93 makes a picture of the game "Cyberia".
//
// Parameters:
//   - m: the packet.
func makeC93(m *codectest.Maker) {
	m.Width, m.Height = 320, 192
	header := m.IntN(4)
	add(m, header)
	position := func() { m.Little(m.IntN(185)*320 + m.IntN(320)) }
	kinds := []int{8, 10, 11, 13, 15, 2, 6, 7, 14}
	if number := len(m.Clip.Packets); number < 2 {
		kinds = kinds[:5+2*number] // The C version starts with two screens that are not black.
	}
	for range 320 * 192 / 64 / 2 {
		pair := [2]int{}
		for i := range pair {
			pair[i] = m.One(kinds...)
		}
		add(m, pair[0]|pair[1]<<4)
		for _, kind := range pair {
			switch kind {
			case 2:
				position()
			case 6, 7:
				for range 4 {
					position()
				}
			case 8:
				m.Noise(10)
			case 10:
				m.Noise(16)
			case 11:
				m.Noise(24)
			case 13:
				m.Noise(32)
			case 15:
				m.Noise(64)
			}
		}
	}
	if header&1 != 0 {
		m.Noise(768)
	}
}

// makeCMV makes a picture of Electronic Arts.
//
// Parameters:
//   - m: the packet.
func makeCMV(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^3, 4), max(m.Height&^3, 4)
	if isFirst(m) || m.IntN(4) == 0 {
		colors := m.IntN(256)
		first := m.IntN(257 - colors)
		m.Data = append(m.Data, "MVIh"...)
		m.Little32(24 + 3*colors)
		m.Noise(4)
		m.Little(m.Width, m.Height, 0, 15, first, colors)
		m.Noise(3 * colors)
	}
	m.Data = append(m.Data, "MVIf"...)
	m.Little32(0)
	if isFirst(m) || m.IntN(4) == 0 {
		m.Little(0)
		m.Noise(m.Width * m.Height)
		return
	}
	m.Little(1)
	var extra []byte
	for range m.Width * m.Height / 16 {
		switch m.IntN(4) {
		case 0:
			add(m, 0xFF)
			extra = append(extra, 0xFF)
			extra = append(extra, apart(m, func() { m.Noise(16) })...)
		case 1:
			add(m, 0xFF)
			extra = append(extra, byte(m.IntN(255)))
		default:
			add(m, m.IntN(255))
		}
	}
	m.Data = append(m.Data, extra...)
}

// makeDFA makes a picture of the game "Chronomaster".
//
// Parameters:
//   - m: the packet.
func makeDFA(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^1, 8), max(m.Height&^1, 4)
	if isFirst(m) && m.IntN(4) == 0 {
		m.Width &^= 3
		m.Height &^= 3
		m.Clip.Extradata = []byte{0, 1}
	}
	size := m.Width * m.Height
	for range 1 + m.IntN(4) {
		kind := 1 + m.IntN(9)
		chunk := apart(m, func() { makeDFAChunk(m, kind, size) })
		m.Noise(4)
		m.Little32(len(chunk), kind)
		m.Data = append(m.Data, chunk...)
	}
	m.Little32(0, 0, 0)
}

// makeDFAChunk makes the data of a chunk.
//
// Parameters:
//   - m: the data.
//   - kind: the type of the chunk.
//   - size: the number of pixels.
func makeDFAChunk(m *codectest.Maker, kind, size int) {
	// words adds commands with a flag for each command. It returns the number of commands.
	words := func(at, unit, bits int) int {
		f := newFlags(m, 16, false, false)
		count := 0
		for ; size-at >= 16*unit+m.Width && m.IntN(100) != 0; count++ {
			if f.put(m.IntN(2)) != 0 {
				if bits > 1 {
					f.put(m.IntN(2))
				}
				length := m.IntN(8)
				m.Little(length<<13 | m.IntN(min(at/(2*unit), 0x1FFF)+1))
				at += (length + 2) * 2 * unit
				continue
			}
			if bits > 1 && f.put(m.IntN(2)) != 0 {
				skip := m.IntN(6)
				if unit > 1 {
					skip = 0
				}
				m.Little(skip)
				at += skip
				continue
			}
			m.Noise(2)
			at += 2 * unit
		}
		return count
	}
	switch kind {
	case 1:
		m.Noise(768)
	case 2:
		m.Noise(size)
	case 3:
		at := m.IntN(size)
		data := apart(m, func() { m.Little32(words(at, 1, 1)) })
		count := data[len(data)-4:]
		m.Data = append(m.Data, count...)
		m.Little32(at)
		m.Data = append(m.Data, data[:len(data)-4]...)
	case 7, 9:
		data := apart(m, func() { m.Little(words(0, kind/9+1, 2)) })
		count := data[len(data)-2:]
		m.Data = append(append(m.Data, count...), data[:len(data)-2]...)
	case 4:
		first := m.IntN(m.Height)
		count := m.IntN(m.Height - first + 1)
		m.Little(first, count)
		for range count {
			add(m, 2)
			addDFAParts(m, 1)
		}
	case 5:
		count := m.IntN(m.Height + 1)
		m.Little(count)
		for y, left := 0, m.Height-count; count > 0; count-- {
			if left > 0 && m.IntN(3) == 0 {
				skip := 1 + m.IntN(left)
				m.Little(-skip)
				left -= skip
				y += skip
			}
			if m.IntN(4) == 0 {
				m.Little(0x8000 | m.IntN(256))
			}
			m.Little(2)
			addDFAParts(m, 2)
		}
	case 6:
		at := 0
		data := apart(m, func() {
			count := 0
			for ; size-at > 24; count++ {
				a, b := m.IntN(7), m.IntN(6)
				add(m, a, b)
				m.Noise(2 * a)
				at += 2 * (a + b)
			}
			m.Little32(count)
		})
		m.Data = append(append(m.Data, data[len(data)-4:]...), data[:len(data)-4]...)
	}
}

// addDFAParts adds two parts of a row.
//
// Parameters:
//   - m: the data.
//   - unit: the number of bytes in a value.
func addDFAParts(m *codectest.Maker, unit int) {
	most := m.Width / 2 / unit
	for range 2 {
		skip := m.IntN(2)
		count := m.IntN(most - skip + 1 - (most-skip+1)/3)
		if skip+count*unit > m.Width/2 {
			skip, count = 0, 0
		}
		if add(m, skip); m.IntN(2) == 0 {
			add(m, count)
			m.Noise(count * unit)
		} else {
			add(m, -count)
			m.Noise(unit)
		}
	}
}

// makeCIN makes a picture of Delphine Software.
//
// Parameters:
//   - m: the packet.
func makeCIN(m *codectest.Maker) {
	size := m.Width * m.Height
	isIndexed, colors, kind := m.IntN(2), m.IntN(256), m.One(9, 34, 35, 36, 37, 38, 39)
	add(m, isIndexed)
	m.Little(colors)
	add(m, kind)
	m.Noise(colors * (3 + isIndexed))
	data := apart(m, func() {
		switch kind {
		case 37:
			m.Noise(size)
		case 38, 39:
			for at := 0; at < size; {
				f := newFlags(m, 8, false, false)
				for i := 0; i < 8 && at < size; i++ {
					if at == 0 || m.IntN(2) == 0 {
						f.put(1)
						m.Noise(1)
						at++
						continue
					}
					f.put(0)
					count := m.IntN(16)
					m.Little(m.IntN(min(at, 4096))<<4 | count)
					at += count + 2
				}
			}
		default:
			for left := size; left > 0; {
				count := 1 + m.IntN(min(left, 128))
				if left -= count; m.IntN(2) == 0 {
					add(m, count+0x7F)
					m.Noise(1)
				} else {
					add(m, count-1)
					m.Noise(count)
				}
			}
		}
	})
	if kind < 35 || kind > 37 {
		m.Data = append(m.Data, data...)
		return
	}
	if len(data) > size { // The memory for these bytes has the size of the picture.
		data = data[:size]
	}
	table := apart(m, func() { m.Noise(15) })
	m.Data = append(m.Data, table...)
	var codes []byte
	for _, v := range data {
		if at := bytes.IndexByte(table, v); at >= 0 {
			codes = append(codes, byte(at))
		} else {
			codes = append(codes, 15, v>>4, v&15)
		}
	}
	codes = append(codes, 0, 0)
	for i := 0; i+1 < len(codes); i += 2 {
		m.Data = append(m.Data, codes[i]<<4|codes[i+1])
	}
}

// makeDXA makes a picture for ScummVM.
//
// Parameters:
//   - m: the packet.
func makeDXA(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^3, 4), max(m.Height&^3, 4)
	if m.IntN(2) == 0 {
		m.Data = append(m.Data, "CMAP"...)
		m.Noise(768)
	}
	kind := m.One(2, 3, 5, 12, 13, 13)
	if isFirst(m) {
		kind = 2
	} else if m.IntN(8) == 0 {
		m.Data = append(m.Data, "NULL"...)
		return
	}
	m.Data = append(m.Data, "FRAM"...)
	add(m, kind)
	m.Noise(4)
	data := apart(m, func() {
		if kind < 12 {
			m.Noise(m.Width * m.Height)
			return
		}
		var codes, colors, vectors, masks []byte
		noise := func(dst *[]byte, count int) { *dst = append(*dst, apart(m, func() { m.Noise(count) })...) }
		for y := 0; y < m.Height; y += 4 {
			for x := 0; x < m.Width; x += 4 {
				vector := func(x, y, size int) {
					for {
						v := m.IntN(256)
						moveX, moveY := v>>4, v&15
						if moveX >= 8 {
							moveX = 8 - moveX
						}
						if moveY >= 8 {
							moveY = 8 - moveY
						}
						if x+moveX >= 0 && x+moveX <= m.Width-size && y+moveY >= 0 && y+moveY <= m.Height-size {
							vectors = append(vectors, byte(v))
							return
						}
					}
				}
				code := m.One(0, 1, 2, 3, 4, 5, 8, 10, 11, 12, 13, 14, 15, 32, 33, 34)
				codes = append(codes, byte(code))
				switch code {
				case 1:
					noise(&masks, 2)
					noise(&colors, 16)
				case 2:
					noise(&colors, 1)
				case 3:
					noise(&colors, 16)
				case 4:
					vector(x, y, 4)
				case 8:
					kinds := m.IntN(256)
					masks = append(masks, byte(kinds))
					for i := range 4 {
						switch kinds >> (6 - 2*i) & 3 {
						case 1:
							noise(&colors, 1)
						case 2:
							vector(x+i&1*2, y+i&2, 2)
						case 3:
							noise(&colors, 4)
						}
					}
				case 10, 11, 12, 13, 14, 15:
					noise(&masks, 1)
					noise(&colors, 8)
				case 32:
					noise(&masks, 2)
					noise(&colors, 2)
				case 33, 34:
					noise(&masks, 4)
					noise(&colors, code-30)
				}
			}
		}
		m.Big32(len(colors), len(vectors), len(masks))
		m.Data = slices.Concat(m.Data, codes, colors, vectors, masks)
		m.Data = m.Data[:min(len(m.Data), 2*m.Width*m.Height)]
	})
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write(data)
	w.Close()
	m.Data = append(m.Data, b.Bytes()...)
}

// makeIDCIN makes a picture of the game "Quake II".
//
// Parameters:
//   - m: the packet.
func makeIDCIN(m *codectest.Maker) {
	if m.Clip.Extradata == nil {
		m.Clip.Extradata = apart(m, func() {
			for range 256 {
				mask := m.One(255, 3, 1)
				for range 256 {
					add(m, m.IntN(256)&mask)
				}
			}
		})
	}
	m.Noise(m.Width * m.Height * 3 / 2)
}

// makeJV makes a picture of "The Bitmap Brothers".
//
// Parameters:
//   - m: the packet.
func makeJV(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^7, 8), max(m.Height&^7, 8)
	kind, size := m.One(0, 1, 1, 2), m.Width*m.Height*5/4 // This is sufficient for all blocks.
	switch {
	case isFirst(m):
		kind = 2 // The C version starts with a screen that is not black.
	case m.IntN(6) == 0:
		size = 0
	}
	m.Little32(size)
	add(m, kind)
	m.Noise(size + 1 + m.IntN(2)*768)
}

// makeKMVC makes a picture of the game "Worms".
//
// Parameters:
//   - m: the packet.
func makeKMVC(m *codectest.Maker) {
	if isFirst(m) {
		m.Width = m.One(m.Width, 320)
		m.Clip.Extradata = apart(m, func() {
			m.Noise(10)
			m.Little(m.IntN(256))
			m.Noise(m.One(0, 1024))
		})
	}
	method := m.One(0, 1, 3, 4, 4, 4)
	if isFirst(m) {
		method = 3
	}
	header, colors := m.IntN(4)<<6|method, int(binary.LittleEndian.Uint16(m.Clip.Extradata[10:]))
	add(m, header)
	if header&0x40 != 0 {
		m.Noise(3 * colors)
		add(m, 8)
	} else if m.IntN(4) == 0 {
		add(m, 127)
		m.Noise(127*4 + 2)
	} else {
		add(m, 8)
	}
	if method < 3 {
		return
	}
	f := newFlags(m, 8, true, true)
	var parts func(at, size int)
	parts = func(at, size int) {
		for i := range 4 {
			part := at + i>>1*size*320 + i&1*size
			switch {
			case size == 1:
				m.Noise(1)
			case f.put(m.IntN(2)) != 0:
				parts(part, size/2)
			case f.put(m.IntN(2)) == 0:
				m.Noise(1)
			default:
				for {
					v := m.IntN(256)
					from := part - v>>4*320 - v&15
					if method == 4 {
						from = part + (v>>4-8)*320 + v&15 - 8
					}
					if from >= 0 && from <= 320*(200-size+1)-size || m.IntN(400) == 0 {
						add(m, v)
						break
					}
					if method == 3 && part < 320 {
						add(m, 0)
						break
					}
				}
			}
		}
	}
	for y := 0; y < m.Height; y += 8 {
		for x := 0; x < m.Width; x += 8 {
			switch {
			case f.put(m.IntN(2)) != 0:
				parts(y*320+x, 4)
			case method == 3 || f.put(m.IntN(2)) == 0:
				m.Noise(1)
			}
		}
	}
	m.Noise(2)
}

// makeMM makes a picture of "American Laser Games".
//
// Parameters:
//   - m: the packet.
func makeMM(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width&^1, 2), max(m.Height&^1, 2)
	kind := m.One(2, 5, 8, 12, 13, 14, 15, 0x31)
	if isFirst(m) {
		kind = 2
	}
	m.Little(kind)
	m.Noise(4)
	scaleX, scaleY := 1, 1
	if kind >= 12 {
		scaleX = 2
	}
	if kind >= 14 {
		scaleY = 2
	}
	switch kind {
	case 2:
		m.Noise(m.Width * m.Height)
	case 0x31:
		count := 1 + m.IntN(200)
		m.Little(m.IntN(256), count)
		m.Noise(3 * count)
	case 8, 12, 14:
		for range m.Height / scaleY {
			for left := m.Width / scaleX; left > 0; {
				count := 1 + m.IntN(min(left, 129))
				if left -= count; count == 1 {
					add(m, 0x80|m.IntN(128))
				} else {
					add(m, count-2, m.IntN(256)*m.IntN(2))
				}
			}
		}
	default:
		colors := 0
		commands := apart(m, func() {
			for y := 0; y < m.Height; {
				if m.IntN(4) == 0 {
					skip := m.IntN(3)
					add(m, m.One(0, 0), skip)
					y += skip
					continue
				}
				count := 1 + m.IntN(max(m.Width/8/scaleX, 1))
				add(m, count, m.IntN(m.Width))
				m.Noise(count)
				colors += count * 8
				y += scaleY
			}
		})
		m.Little(len(commands))
		m.Data = append(m.Data, commands...)
		m.Noise(colors)
	}
}

// makePAF makes a picture of "Amazing Studio".
//
// Parameters:
//   - m: the packet.
func makePAF(m *codectest.Maker) {
	if isFirst(m) {
		m.Width = m.One(m.Width, 256, 320)
	}
	m.Width, m.Height = max(m.Width&^3, 4), max(m.Height&^3, 4)
	size, kind := m.Width*m.Height, m.One(0, 0, 0, 1, 2, 4)
	header := m.IntN(4)<<4 | kind
	if isFirst(m) || m.IntN(8) == 0 {
		header |= 0x40
	}
	add(m, header)
	if header&0x40 != 0 {
		first := m.IntN(256)
		count := 1 + m.IntN(256-first)
		add(m, first, count-1)
		m.Noise(3 * count)
	}
	position := func() { m.Big(m.IntN(4)<<14 | m.IntN(122)<<7 | m.IntN(min(m.Width/2, 128))) }
	switch kind {
	case 0:
		groups := m.IntN(3)
		add(m, groups)
		for groups > 0 && header&0x10 != 0 && len(m.Data)&3 != 0 {
			add(m, 0)
		}
		for range groups {
			count := m.IntN(20)
			m.Big(m.IntN(4)<<14 | m.IntN(80)<<7 | m.IntN(min(m.Width/2, 128)))
			m.Little(count)
			m.Noise(max(count, 1) * 16)
		}
		for range size / 16 {
			position()
		}
		var types []byte
		changes := apart(m, func() {
			sequences := [16]string{"", "2", "57", "5", "6", "5757", "575", "576", "55", "3", "66", "24", "2457", "245", "246", "245757"}
			for range m.Height / 4 {
				for range m.Width / 4 {
					kind := m.IntN(16)
					types = append(types, byte(kind))
					for _, command := range sequences[kind] {
						switch command {
						case '2', '3':
							m.Noise(1)
						case '5', '6':
							position()
						}
						m.Noise(1)
					}
				}
				if len(types)&1 != 0 {
					// The first type of a row is always in the high bits. An odd row uses only one half of its last byte.
					types = append(types, 0)
				}
			}
		})
		m.Little(len(types)/2, 0)
		if m.Width/4&1 != 0 {
			// With an odd number of blocks, the next row reads the same byte again. Random types are sufficient.
			m.Noise(len(types) / 2)
			m.Noise(size * 2)
			return
		}
		for i := 0; i < len(types); i += 2 {
			m.Data = append(m.Data, types[i]<<4|types[i+1])
		}
		m.Data = append(m.Data, changes...)
	case 1:
		m.Noise(2 + size)
	case 2:
		add(m, m.IntN(4))
	case 4:
		m.Noise(2)
		for left := size; left > 0; {
			count := 1 + m.IntN(min(left, 128))
			if left -= count; m.IntN(2) == 0 {
				add(m, count-1)
				m.Noise(count)
			} else {
				add(m, 1-count)
				m.Noise(max(1, count*((130-count)/129))) // The number 0 is not a run.
			}
		}
	}
}

// addRL2Runs adds runs of equal pixels.
//
// Parameters:
//   - m: the packet.
//   - size: the number of pixels.
func addRL2Runs(m *codectest.Maker, size int) {
	for left := size; left > 0; {
		if m.IntN(2) == 0 {
			add(m, m.IntN(128))
			left--
			continue
		}
		count := 1 + m.IntN(255)
		add(m, 0x80|m.IntN(128)*m.IntN(2), count)
		left -= count
	}
}

// makeRL2 makes a picture of the game "Voyeur".
//
// Parameters:
//   - m: the packet.
func makeRL2(m *codectest.Maker) {
	const size = 320 * 200
	m.Width, m.Height = 320, 200
	if m.Clip.Extradata == nil {
		m.Clip.Extradata = apart(m, func() {
			hasBackground := m.IntN(2)
			m.Little(m.IntN(size) * hasBackground)
			m.Noise(4 + 768)
			if hasBackground != 0 {
				addRL2Runs(m, m.IntN(size+200))
			}
		})
	}
	if len(m.Clip.Extradata) == 6+768 {
		addRL2Runs(m, m.One(size, size+300)) // The C version does not clear the other pixels.
	} else {
		addRL2Runs(m, m.One(1000, size, size+300))
	}
	if m.IntN(4) == 0 {
		add(m, 0x80, 0)
	}
}

// makeTiertex makes a picture of the game "Flashback".
//
// Parameters:
//   - m: the packet.
func makeTiertex(m *codectest.Maker) {
	m.Width, m.Height = 256, 128
	header := m.IntN(4)
	if isFirst(m) {
		header = 3
	}
	add(m, header)
	if header&1 != 0 {
		m.Noise(768)
	}
	if header&2 == 0 {
		return
	}
	f := &flags{Maker: m, size: 1024}
	f.start()
	for range 512 {
		kind := m.IntN(4)
		if isFirst(m) {
			kind = 2 // The C version starts with a screen that is not black.
		}
		f.put(kind & 1)
		f.put(kind >> 1)
		switch kind {
		case 1:
			if m.IntN(2) == 0 {
				colors := 1 + m.IntN(127)
				size := 1
				for 1<<size < colors {
					size++
				}
				add(m, colors)
				m.Noise(colors + 8*size)
				continue
			}
			mode := m.IntN(4)
			if add(m, 0x80|mode); mode == 0 || mode == 3 {
				continue
			}
			var counts []int
			for left := 64; left > 0; {
				count := m.IntN(16) - 8
				if len(counts) > 40 {
					count = 7
				}
				counts = append(counts, count)
				left -= max(count, -count)
			}
			for i := 0; i < len(counts); i += 2 {
				v := counts[i] & 15
				if i+1 < len(counts) {
					v |= counts[i+1] & 15 << 4
				}
				add(m, v)
			}
			for _, count := range counts {
				if count < 0 {
					count = 1
				}
				m.Noise(count)
			}
		case 2:
			m.Noise(64)
		case 3:
			for range m.IntN(5) {
				add(m, m.IntN(128), m.IntN(256))
			}
			add(m, 128|m.IntN(128), m.IntN(256))
		}
	}
}

// makeTMV makes a picture with characters.
//
// Parameters:
//   - m: the packet.
func makeTMV(m *codectest.Maker) {
	m.Width, m.Height = max(m.Width, 8), max(m.Height, 8)
	m.Noise(2*(m.Width/8)*(m.Height/8) + m.IntN(2))
}

// makeVMD makes a picture of Sierra.
//
// Parameters:
//   - m: the packet.
func makeVMD(m *codectest.Maker) {
	if m.Clip.Extradata == nil {
		m.Clip.Extradata = apart(m, func() { m.Noise(0x330) })
		binary.LittleEndian.PutUint32(m.Clip.Extradata[800:], uint32(10000*m.One(0, 1, 1, 1)))
	}
	x, y, right, bottom := 0, 0, m.Width-1, m.Height-1
	if !isFirst(m) && m.IntN(2) == 0 {
		x, y = m.IntN(m.Width), m.IntN(m.Height)
		right, bottom = x+m.IntN(m.Width-x), y+m.IntN(m.Height-y)
	}
	hasPalette := m.IntN(2) * 2
	m.Noise(6)
	m.Little(x, y, right, bottom)
	add(m, 0, hasPalette)
	if hasPalette != 0 {
		m.Noise(2 + 768)
	}
	width, height, method := right-x+1, bottom-y+1, 1+m.IntN(3)
	rows := apart(m, func() {
		if method == 2 {
			m.Noise(width * height)
			return
		}
		for range height {
			for left := width; left > 0; {
				count := 1 + m.IntN(min(left, 128))
				left -= count
				switch kind := m.IntN(3); {
				case kind == 0 && !isFirst(m):
					add(m, count-1)
				case kind == 1 && method == 3:
					add(m, 0x7F+count, 0xFF)
					addVMDRuns(m, count)
				default:
					add(m, 0x7F+count, m.IntN(255))
					m.Noise(count - 1)
				}
			}
		}
	})
	if binary.LittleEndian.Uint32(m.Clip.Extradata[800:]) == 0 || m.IntN(2) == 0 {
		add(m, method)
		m.Data = append(m.Data, rows...)
		return
	}
	add(m, method|0x80)
	packVMD(m, rows)
}

// addVMDRuns adds pairs of pixels, or runs of equal pairs.
//
// Parameters:
//   - m: the packet.
//   - count: the number of pixels.
func addVMDRuns(m *codectest.Maker, count int) {
	if count&1 != 0 {
		m.Noise(1)
	}
	for left := count / 2; left > 0; {
		n := 1 + m.IntN(left)
		if left -= n; m.IntN(2) == 0 {
			add(m, 0x80|n)
			m.Noise(2 * n)
		} else {
			add(m, n)
			m.Noise(2)
		}
	}
	if count == 1 {
		add(m, 0)
		m.Noise(2)
	}
}

// packVMD compresses data. Each copy comes from the last 4096 bytes.
//
// Parameters:
//   - m: the packet.
//   - data: the data.
func packVMD(m *codectest.Maker, data []byte) {
	m.Little32(len(data))
	start, most := 0xFEE, 18
	if m.IntN(2) == 0 {
		m.Little32(0x56781234)
		start, most = 0x111, 273
	}
	for at := 0; at < len(data); {
		if len(data)-at > 8 && m.IntN(8) == 0 {
			add(m, 0xFF)
			m.Data = append(m.Data, data[at:at+8]...)
			at += 8
			continue
		}
		f := newFlags(m, 8, false, false)
		for i := 0; i < 8 && at < len(data); i++ {
			from, count := 0, 0
			for first := max(at-4096, 0); first < at; first++ {
				n := 0
				for n < most && at+n < len(data) && data[first+n] == data[at+n] {
					n++
				}
				if n > count {
					from, count = first, n
				}
			}
			if count < 3 {
				f.put(1)
				add(m, int(data[at]))
				at++
				continue
			}
			f.put(0)
			position := (start + from) & 0xFFF
			short := min(count, 18)
			add(m, position, position>>8<<4|(short-3))
			if most > 18 && short == 18 {
				add(m, count-18)
			}
			at += count
		}
	}
}
