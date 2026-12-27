// Test of Chinese AVS video with random pictures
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

package cavs

import (
	"bytes"
	"slices"
	"testing"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/ffmpeg/internal/codectest"
)

// TestRandom compares random pictures with those of the C version.
func TestRandom(t *testing.T) { codectest.CompareRandom(t, "cavs", "cavs", 60, 8, makePacket) }

// FuzzDecoders sends damaged packets to the decoder.
func FuzzDecoders(f *testing.F) {
	codectest.FuzzRandom(f, map[avcodec.ID]func(m *codectest.Maker){"cavs": makePacket})
}

// clipState has the numbers that the packets of a clip share. The clip has them in the extradata, which the codec does not use.
type clipState struct {
	isNew, lowDelay byte
	last, previous  byte // The times of the references.
}

// pictureWriter writes a random picture.
type pictureWriter struct {
	*codectest.Maker
	bitio.Writer
	header
	hasQuantizer bool
	skipped      int
	position     int // The number of bits.
}

// Bits writes a number.
//
// Parameters: refer to [bitio.Writer.Bits].
func (w *pictureWriter) Bits(n int, v uint32) {
	w.position += n
	w.Writer.Bits(n, v)
}

// code writes an unsigned Exp-Golomb code.
//
// Parameters:
//   - v: the number.
//   - order: the number of extra bits.
func (w *pictureWriter) code(v, order int) {
	number, size := uint32(v>>order+1), 0
	for number>>size > 1 {
		size++
	}
	w.Bits(size, 0)
	w.Bits(size+1, number)
	w.Bits(order, uint32(v)&(1<<order-1))
}

// signed writes a signed Exp-Golomb code.
//
// Parameters:
//   - v: the number.
func (w *pictureWriter) signed(v int) { w.code(max(2*v-1, -2*v), 0) }

// flag writes a random bit.
func (w *pictureWriter) flag() bool {
	v := w.IntN(2)
	w.Bits(1, uint32(v))
	return v != 0
}

// startCode writes a start code.
//
// Parameters:
//   - code: the last byte.
func (w *pictureWriter) startCode(code int) { w.Bits(32, 0x100|uint32(code)) }

// makePacket makes a random picture. The first one has a sequence header.
//
// Parameters:
//   - m: the source of the random numbers.
func makePacket(m *codectest.Maker) {
	m.Arguments = []string{"-cpuflags", "0"} // The assembly functions have different results for very large coefficients.
	w := &pictureWriter{Maker: m, Writer: bitio.NewWriter(make([]byte, 0, 1<<20))}
	if len(m.Clip.Packets) == 0 {
		m.Width, m.Height = 16+m.IntN(100), 16+m.IntN(80)
		isNew, lowDelay := byte(m.IntN(2)), byte(m.IntN(3)/2)
		m.Clip.Extradata = []byte{isNew | lowDelay, lowDelay, 0, 0}
		w.startCode(codeSequence & 0xFF)
		w.Bits(8, mainProfile)
		w.Bits(9, 0)
		w.Bits(14, uint32(m.Width))
		w.Bits(14, uint32(m.Height))
		w.Bits(9, 0)
		w.Bits(4, 3)
		w.Bits(31, 0)
		w.Bits(1, uint32(lowDelay))
		w.Bits(6, 0)
	}
	e := m.Clip.Extradata
	state := clipState{e[0], e[1], e[2], e[3]}
	w.kind = avutil.PictureP
	if len(m.Clip.Packets) == 0 || m.IntN(12) == 0 {
		w.kind = avutil.PictureI
	} else if len(m.Clip.Packets) > 1 && state.lowDelay == 0 && m.IntN(2) == 0 {
		w.kind = avutil.PictureB
	}
	time := state.last + 2*byte(1+m.IntN(3))
	if w.kind == avutil.PictureB {
		time = state.previous + (state.last-state.previous)/2
	} else {
		state.previous, state.last = state.last, time
	}
	m.Clip.Extradata = []byte{state.isNew, state.lowDelay, state.last, state.previous}
	w.picture(&state, time)
	m.Data = w.Bytes()
}

// picture writes a picture.
//
// Parameters:
//   - state: the state of the clip.
//   - time: the time of the picture.
func (w *pictureWriter) picture(state *clipState, time byte) {
	isInter := w.kind != avutil.PictureI
	if isInter {
		w.startCode(codeInter & 0xFF)
		w.Bits(16, 0)
		w.Bits(2, uint32(slices.Index([]avutil.PictureType{avutil.PictureI, avutil.PictureP, avutil.PictureB}, w.kind)))
	} else {
		w.startCode(codeIntra & 0xFF)
		w.Bits(16, 0)
		w.Bits(1, 0)
		w.Bits(int(state.isNew), 1)
	}
	w.Bits(8, uint32(time))
	if state.lowDelay != 0 {
		w.code(w.IntN(4), 0)
	}
	w.isProgressive, w.isFrame = true, true
	if state.isNew == 0 {
		w.Bits(3, 4) // The first encoder made only progressive pictures.
	} else {
		if w.isProgressive = w.flag(); !w.isProgressive {
			w.isFrame = w.flag()
		}
		if !w.isFrame && isInter {
			w.flag()
		}
		w.Bits(2, uint32(w.IntN(4)))
	}
	w.isQuantizerFixed = w.flag()
	w.hasQuantizer = w.isQuantizerFixed
	w.Bits(6, uint32(w.IntN(64)))
	if !isInter {
		if !w.isFrame {
			w.flag()
		}
		w.Bits(4, 0)
	} else {
		if w.kind != avutil.PictureB || !w.isFrame {
			w.isLastReference = w.flag()
		}
		w.Bits(4, 0)
		w.hasSkipCounts = w.flag()
	}
	if w.IntN(4) == 0 {
		w.Bits(1, 1) // There is no loop filter.
	} else if w.Bits(1, 0); w.flag() {
		w.signed(w.IntN(40) - 20)
		w.signed(w.IntN(40) - 20)
	}
	w.skipped = -1
	columns, rows := (w.Width+15)/16, (w.Height+15)/16
	start := -100
	for y := range rows {
		// If the row above has almost no data, the decoder would find the slice at the start of that row.
		hasData := w.position-start > 16
		if start = w.position; hasData && w.IntN(3) == 0 {
			w.slice(y, y >= columns/2)
		}
		for range columns {
			w.macroblock()
		}
	}
	w.Bits(32, 0x80000000)
}

// slice writes the header of a slice.
//
// Parameters:
//   - y: the row of macroblocks.
//   - isSecond: the row can be in the second field.
func (w *pictureWriter) slice(y int, isSecond bool) {
	if w.position&7 != 0 {
		w.Bits(-w.position&7, 0)
	} else if w.IntN(2) == 0 {
		w.Bits(8, 0x80)
	}
	w.startCode(y)
	if !w.isQuantizerFixed {
		w.hasQuantizer = w.flag()
		w.Bits(6, uint32(w.IntN(64)))
	}
	if w.kind != avutil.PictureI || !w.isFrame && isSecond {
		w.Bits(1, 0)
	}
	w.skipped = -1
}

// macroblock writes a macroblock.
func (w *pictureWriter) macroblock() {
	if w.kind == avutil.PictureI {
		w.intra(true)
		return
	}
	first, last := kindSkipped, kindQuarters
	if w.kind == avutil.PictureB {
		first, last = kindBothSkipped, kindBothQuarters
	}
	if w.hasSkipCounts {
		if w.skipped < 0 {
			w.skipped = max(w.IntN(8)-4, 0)
			w.code(w.skipped, 0)
		}
		if w.skipped--; w.skipped >= 0 {
			return
		}
		first++
	}
	if w.IntN(5) == 0 {
		pattern := w.IntN(64)
		w.code(int(last-first)+1+pattern, 0)
		w.intraWithPattern(false, pattern)
		return
	}
	k := first + kind(w.IntN(int(last-first)+1))
	w.code(int(k-first), 0)
	w.motion(k)
	if k == kindSkipped || k == kindBothSkipped {
		return
	}
	code := w.IntN(64)
	w.code(code, 0)
	w.residual(interPatterns[code], interSets, 0)
}

// motion writes the vectors of a macroblock.
//
// Parameters:
//   - k: the type of the macroblock.
func (w *pictureWriter) motion(k kind) {
	count := 0
	switch {
	case k == kindRows || k == kindColumns || k >= kindBothParts && k < kindBothQuarters:
		count = 2
	case k == kindQuarters:
		count = 4
	case k == kindWhole || k >= kindForward && k <= kindSymmetric:
		count = 1
	case k == kindBothQuarters:
		for range 4 {
			d := direction(w.IntN(4))
			w.Bits(2, uint32(d))
			if d != direct {
				count++
			}
		}
	}
	if k <= kindQuarters && !w.isLastReference {
		w.Bits(count, uint32(w.IntN(1<<count)))
	}
	size := w.One(5, 30, 400)
	for range 2 * count {
		w.signed(w.IntN(size) - size/2)
	}
}

// intra writes a macroblock without motion.
//
// Parameters:
//   - hasPattern: the pattern of the blocks with coefficients is after the modes.
func (w *pictureWriter) intra(hasPattern bool) { w.intraWithPattern(hasPattern, w.IntN(64)) }

// intraWithPattern writes a macroblock without motion.
//
// Parameters:
//   - hasPattern: refer to intra.
//   - code: the number of the pattern.
func (w *pictureWriter) intraWithPattern(hasPattern bool, code int) {
	for range 4 {
		if !w.flag() {
			w.Bits(2, uint32(w.IntN(4)))
		}
	}
	w.code(w.IntN(len(chromaModes)), 0)
	if hasPattern {
		w.code(code, 0)
	}
	w.residual(intraPatterns[code], intraSets, 1)
}

// residual writes the coefficients of a macroblock.
//
// Parameters:
//   - pattern: the blocks with coefficients.
//   - luma: the codes for the luma.
//   - order: the number of extra bits in the levels after the escape codes of the luma.
func (w *pictureWriter) residual(pattern uint8, luma []codeSet, order int) {
	if pattern != 0 && !w.hasQuantizer {
		w.signed(w.IntN(9) - 4)
	}
	for i := range 6 {
		switch {
		case pattern&(1<<i) == 0:
		case i < 4:
			w.block(luma, order)
		default:
			w.block(chromaSets, 0)
		}
	}
}

// block writes the coefficients of a block.
//
// Parameters:
//   - sets: the codes.
//   - order: refer to residual.
func (w *pictureWriter) block(sets []codeSet, order int) {
	left := 64
	for range w.IntN(w.One(2, 6, 40)) {
		set := &sets[0]
		if w.IntN(4) > 0 {
			code := min(w.IntN(escapeCode), w.IntN(escapeCode))
			c := set.codes[code]
			if left < int(c.run) || c.level == 0 {
				continue
			}
			w.code(code, set.order)
			left -= int(c.run)
			sets = sets[c.next:]
			continue
		}
		run := 1 + min(w.IntN(30), w.IntN(30))
		if left < run {
			continue
		}
		w.code(escapeCode+2*(run-1)+w.IntN(2), set.order)
		number := w.IntN(w.One(3, 12))
		w.code(number, order)
		level := int32(number) + 1
		if run <= set.longest {
			level += int32(set.added[run]) - 1
		}
		for level > sets[0].limit {
			sets = sets[1:]
		}
		left -= run
	}
	for code, c := range sets[0].codes {
		if c.level == 0 {
			w.code(code, sets[0].order)
			return
		}
	}
}

// TestParser makes sure that the parser finds the packets of random streams, and that the size of the parts is not important.
func TestParser(t *testing.T) {
	for seed := range uint64(10) {
		clip := codectest.RandomClip("cavs", seed, 6, makePacket)
		data := bytes.Join(clip.Packets, nil)
		for _, size := range []int{1, 7, 1000, len(data)} {
			stream := avcodec.Parameters{ID: "cavs", Type: avcodec.Video}
			p := avcodec.NewParser("cavs")
			var got []byte
			count := 0
			for at := 0; at <= len(data)+size; at += size {
				// The last part is empty, which shows the end of the stream.
				for part := data[min(at, len(data)):min(at+size, len(data))]; ; {
					frame, used := p.Parse(&stream, part, 0, 0, 0)
					if len(frame) > 0 {
						got = append(got, frame...)
						count++
						if isKey := p.Key == avcodec.KeyYes; isKey != (p.Picture == avutil.PictureI) || count == 1 && !isKey {
							t.Errorf("stream %d, frame %d: got the type %v", seed, count, p.Picture)
						}
					}
					if part = part[used:]; len(part) == 0 {
						break
					}
				}
			}
			if !bytes.Equal(got, data) || count != len(clip.Packets) {
				t.Errorf("stream %d, parts of %d bytes: got %d frames, want %d", seed, size, count, len(clip.Packets))
			}
			if p.Width != clip.Width || p.Height != clip.Height || stream.FrameRate.Num != 25 {
				t.Errorf("stream %d: got the size %dx%d and the frame rate %v", seed, p.Width, p.Height, stream.FrameRate)
			}
		}
	}
}
