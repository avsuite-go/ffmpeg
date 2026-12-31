// compress data with the deflate method
// Copyright (C) 1995-2023 Jean-loup Gailly and Mark Adler
//
// This software is provided 'as-is', without any express or implied warranty. In no event will the authors be held liable for
// any damages arising from the use of this software.
//
// Permission is granted to anyone to use this software for any purpose, including commercial applications, and to alter it and
// redistribute it freely, subject to the following restrictions:
//
//  1. The origin of this software must not be misrepresented; you must not claim that you wrote the original software. If you
//     use this software in a product, an acknowledgment in the product documentation would be appreciated but is not required.
//  2. Altered source versions must be plainly marked as such, and must not be misrepresented as being the original software.
//  3. This notice may not be removed or altered from any source distribution.

// Ported to Go from deflate.c in zlib 1.3. This is an altered version of the original software.

// Package deflate compresses data in the zlib format. The output has the same bytes as the output of the library zlib.
//
// The packages compress/flate and compress/zlib find different matches, thus their output is different. FFmpeg uses the library
// zlib for PNG and TIFF pictures and for some video codecs.
package deflate

import (
	"encoding/binary"
	"hash"
	"hash/adler32"
	"math/bits"
)

// Usual is the compression level that zlib uses if the user does not select one.
const Usual = 6

const (
	shortestMatch = 3
	longestMatch  = 258

	windowSize   = 1 << 15
	windowMask   = windowSize - 1
	bufferSize   = 2 * windowSize
	leastAhead   = longestMatch + shortestMatch + 1 // The search for a match needs this number of bytes, unless the data ends.
	mostDistance = windowSize - leastAhead
	tooFar       = 4096 // A match of three bytes with a larger distance does not make the output smaller.

	hashBits  = 15
	hashSize  = 1 << hashBits
	hashShift = (hashBits + shortestMatch - 1) / shortestMatch
)

// effort tells how much time the search for a match uses.
type effort struct {
	good, lazy, nice, chain int
	compress                func(w *Writer, mode mode)
}

// efforts has the values for each compression level.
var efforts = [10]effort{
	{0, 0, 0, 0, nil}, // The writer only copies the data. Refer to stored.go.
	{4, 4, 8, 4, (*Writer).compressFast},
	{4, 5, 16, 8, (*Writer).compressFast},
	{4, 6, 32, 32, (*Writer).compressFast},
	{4, 4, 16, 16, (*Writer).compressSlow},
	{8, 16, 32, 32, (*Writer).compressSlow},
	{8, 16, 128, 128, (*Writer).compressSlow},
	{8, 32, 128, 256, (*Writer).compressSlow},
	{32, 128, 258, 1024, (*Writer).compressSlow},
	{32, 258, 258, 4096, (*Writer).compressSlow},
}

// mode tells what a writer does after the last byte of the input.
type mode uint8

// These are the modes.
const (
	keep   mode = iota // Keep bytes in the window until there is more input.
	sync               // Write all bytes, but do not end the stream.
	finish             // Write all bytes and end the stream.
)

// Writer compresses one stream after the other. Make it with [NewWriter].
type Writer struct {
	level   int
	effort  *effort
	emit    func([]byte)
	out     []byte // The output that is not a full block yet.
	started bool   // The output has the header.
	sum     hash.Hash32
	input   []byte // The data that is not in the window yet.
	symbols symbols

	window     [bufferSize]byte
	head       [hashSize]uint16   // The last position of each hash value. Zero is no position.
	previous   [windowSize]uint16 // The position before each position with the same hash value.
	hash       uint32
	start      int // The position of the next byte to compress.
	ahead      int // The number of bytes after this position.
	blockStart int
	insert     int // The number of bytes before the position that are not in the hash table.

	// These fields are for the current match and for the match one byte before it.
	length, lastLength     int
	position, lastPosition int
	hasLiteral             bool // The previous byte is not in the output yet.
}

// NewWriter makes a compressor.
//
// Parameters:
//   - level: the compression level, from 0 to 9. The level 0 does not compress.
//   - block: the largest number of bytes in a part of the output. With the level 0, the output depends on it.
//   - emit: gets the parts of the output. A part is valid only until emit returns.
func NewWriter(level, block int, emit func([]byte)) *Writer {
	w := &Writer{level: level, effort: &efforts[level], emit: emit, out: make([]byte, 0, block), sum: adler32.New()}
	w.reset()
	return w
}

// reset prepares the compressor for a new stream.
func (w *Writer) reset() {
	w.started = false
	w.sum.Reset()
	w.symbols.reset()
	clear(w.head[:])
	w.start, w.ahead, w.blockStart, w.insert, w.hash = 0, 0, 0, 0, 0
	w.length, w.lastLength, w.hasLiteral = shortestMatch-1, shortestMatch-1, false
}

// Write compresses data. The parts in which a program gives the data can have a small effect on the output, as in zlib.
//
// Parameters:
//   - data: the data.
func (w *Writer) Write(data []byte) {
	if len(data) == 0 {
		return
	}
	w.input = data
	w.begin()
	if w.level == 0 {
		w.store(keep)
		return
	}
	w.effort.compress(w, keep)
}

// Sync compresses data and then writes all bytes that wait. Thus a decoder can read all data until now. The next data can use
// matches in the data before it.
//
// Parameters:
//   - data: the data.
func (w *Writer) Sync(data []byte) {
	w.input = data
	w.begin()
	if w.level == 0 {
		w.store(sync)
	} else {
		w.effort.compress(w, sync)
	}
	w.symbols.writeEmptyBlock()
	w.put(w.symbols.take())
	if len(w.out) > 0 {
		w.flush()
	}
}

// Reset starts a new stream without the end of the last one.
func (w *Writer) Reset() {
	w.out = w.out[:0]
	w.reset()
}

// Finish writes the end of the stream. Then the compressor is ready for a new stream.
func (w *Writer) Finish() {
	w.begin()
	if w.level == 0 {
		w.store(finish)
	} else {
		w.effort.compress(w, finish)
	}
	w.put(binary.BigEndian.AppendUint32(nil, w.sum.Sum32()))
	if len(w.out) > 0 {
		w.flush()
	}
	w.reset()
}

// begin writes the header of the stream if the output does not have it.
func (w *Writer) begin() {
	if w.started {
		return
	}
	w.started = true
	header := uint16(0x7800) // The method, and the size of the window.
	switch {
	case w.level < 2:
	case w.level < Usual:
		header |= 1 << 6
	case w.level == Usual:
		header |= 2 << 6
	default:
		header |= 3 << 6
	}
	header += 31 - header%31
	w.put([]byte{byte(header >> 8), byte(header)})
}

// put adds bytes to the output. The result is true if this completed a part of the output.
//
// Parameters:
//   - data: the bytes.
func (w *Writer) put(data []byte) (isComplete bool) {
	for len(data) > 0 {
		n := min(len(data), w.room())
		w.out = append(w.out, data[:n]...)
		data = data[n:]
		if w.room() == 0 {
			w.flush()
			isComplete = true
		}
	}
	return isComplete
}

// room returns the number of bytes that the current part of the output can still get.
func (w *Writer) room() int { return cap(w.out) - len(w.out) }

// flush gives the current part of the output to the program.
func (w *Writer) flush() {
	w.emit(w.out)
	w.out = w.out[:0]
}

// Packer is a [Writer] that keeps its output in memory.
type Packer struct {
	*Writer
	Out []byte // The output. The methods of the writer add to it.
}

// NewPacker makes a compressor that keeps its output.
//
// Parameters:
//   - level: refer to [NewWriter].
//   - room: the size of the memory that the C version has for the output. With the level 0, the output depends on it.
func NewPacker(level, room int) *Packer {
	p := new(Packer)
	p.Writer = NewWriter(level, room, func(part []byte) { p.Out = append(p.Out, part...) })
	return p
}

// Append compresses data in one step, adds the result to the output of a caller, and returns it.
//
// Parameters:
//   - dst: the output of the caller.
//   - data: the data.
func (p *Packer) Append(dst, data []byte) []byte {
	p.Out = dst
	p.input = data
	p.Finish()
	return p.Out
}

// Compress compresses data in one step.
//
// Parameters:
//   - data: the data.
//   - level, room: refer to [NewPacker].
func Compress(data []byte, level, room int) []byte { return NewPacker(level, room).Append(nil, data) }

// Bound returns the largest size of the output that zlib gives for the size of the data. A program uses it for the size of the
// memory.
//
// Parameters:
//   - size: the number of bytes.
func Bound(size int) int { return size + size>>12 + size>>14 + size>>25 + 13 }

// read moves input to a buffer and adds it to the checksum. It returns the number of bytes.
//
// Parameters:
//   - dst: the buffer.
func (w *Writer) read(dst []byte) int {
	n := copy(dst, w.input)
	w.sum.Write(w.input[:n])
	w.input = w.input[n:]
	return n
}

// fill reads input into the window. If the window is almost full, the function first removes its lower half.
func (w *Writer) fill() {
	for {
		if w.start >= windowSize+mostDistance {
			copy(w.window[:windowSize], w.window[windowSize:])
			w.position -= windowSize
			w.start -= windowSize
			w.blockStart -= windowSize
			w.insert = min(w.insert, w.start)
			slide(w.head[:])
			slide(w.previous[:])
		}
		if len(w.input) == 0 {
			return
		}
		w.ahead += w.read(w.window[w.start+w.ahead:])
		w.insertWaiting()
		if w.ahead >= leastAhead || len(w.input) == 0 {
			return
		}
	}
}

// slide changes the positions in a table after the window moves.
//
// Parameters:
//   - table: the table.
func slide(table []uint16) {
	for i, v := range table {
		table[i] = uint16(max(int32(v)-windowSize, 0))
	}
}

// insertWaiting adds the bytes to the hash table for which there was not sufficient input before.
func (w *Writer) insertWaiting() {
	if w.ahead+w.insert < shortestMatch {
		return
	}
	at := w.start - w.insert
	w.startHash(at)
	for w.insert > 0 {
		w.insertAt(at)
		at++
		w.insert--
		if w.ahead+w.insert < shortestMatch {
			break
		}
	}
}

// startHash calculates the hash value of the first two bytes at a position.
//
// Parameters:
//   - at: the position.
func (w *Writer) startHash(at int) {
	w.hash = (uint32(w.window[at&(bufferSize-1)])<<hashShift ^ uint32(w.window[(at+1)&(bufferSize-1)])) & (hashSize - 1)
}

// insertAt adds three bytes to the hash table, and returns the last position with the same hash value.
//
// Parameters:
//   - at: the position. The hash value must have the first two bytes.
func (w *Writer) insertAt(at int) int {
	w.hash = (w.hash<<hashShift ^ uint32(w.window[(at+shortestMatch-1)&(bufferSize-1)])) & (hashSize - 1)
	head := w.head[w.hash]
	w.previous[at&windowMask] = head
	w.head[w.hash] = uint16(at)
	return int(head)
}

// load returns eight bytes of the window.
//
// Parameters:
//   - at: the position.
func (w *Writer) load(at int) uint64 { return binary.LittleEndian.Uint64(w.window[at:]) }

// findMatch looks for the longest match at the current position, and puts its position in the writer. It returns the length. The
// result is not larger than the length of the last match if there is no better match.
//
// Parameters:
//   - at: the first position to examine.
func (w *Writer) findMatch(at int) int {
	chain, best, nice := w.effort.chain, w.lastLength, min(w.effort.nice, w.ahead)
	limit := max(w.start-mostDistance, 0)
	if w.lastLength >= w.effort.good {
		chain >>= 2
	}
	start := w.start
	window := &w.window
	// The last bytes of a better match, and its first bytes.
	end := binary.LittleEndian.Uint16(window[start+best-1:])
	first := w.load(start)
	for {
		if binary.LittleEndian.Uint16(window[at+best-1:]) == end {
			if length := w.matchLength(first, at); length > best {
				w.position, best = at, length
				if length >= nice {
					break
				}
				end = binary.LittleEndian.Uint16(window[start+best-1:])
			}
		}
		at = int(w.previous[at&windowMask])
		if chain--; at <= limit || chain == 0 {
			break
		}
	}
	return min(best, w.ahead)
}

// matchLength returns the number of bytes that are the same at a position and at the current position.
//
// Parameters:
//   - first: the first eight bytes at the current position.
//   - at: the position.
func (w *Writer) matchLength(first uint64, at int) int {
	if different := first ^ w.load(at); different != 0 {
		return bits.TrailingZeros64(different) / 8
	}
	a, b := w.window[w.start:][:longestMatch], w.window[at:][:longestMatch]
	i := 8
	for ; i+8 <= longestMatch; i += 8 {
		if different := binary.LittleEndian.Uint64(a[i:]) ^ binary.LittleEndian.Uint64(b[i:]); different != 0 {
			return i + bits.TrailingZeros64(different)/8
		}
	}
	for i < longestMatch && a[i] == b[i] {
		i++
	}
	return i
}

// flushBlock writes the bytes since the start of the block to the output.
//
// Parameters:
//   - last: this is the last block of the stream.
func (w *Writer) flushBlock(last bool) {
	var plain []byte
	if w.blockStart >= 0 {
		plain = w.window[w.blockStart:w.start]
	}
	w.symbols.writeBlock(plain, w.blockStart >= 0, last)
	w.blockStart = w.start
	w.put(w.symbols.take())
}

// refill makes sure that the window has sufficient bytes for a search. The result is false if there is no more work.
//
// Parameters:
//   - mode: tells what to do after the last byte.
func (w *Writer) refill(mode mode) bool {
	if w.ahead >= leastAhead {
		return true
	}
	w.fill()
	return w.ahead >= leastAhead || mode != keep && w.ahead > 0
}

// end writes the block that is not complete.
//
// Parameters:
//   - mode: sync or finish.
func (w *Writer) end(mode mode) {
	w.insert = min(w.start, shortestMatch-1)
	if mode == finish || len(w.symbols.list) > 0 {
		w.flushBlock(mode == finish)
	}
}

// compressFast uses the first match at each position. This is for the levels 1 to 3.
//
// Parameters:
//   - mode: tells what to do after the last byte.
func (w *Writer) compressFast(mode mode) {
	for w.refill(mode) {
		head := 0
		if w.ahead >= shortestMatch {
			head = w.insertAt(w.start)
		}
		length := 0
		if head != 0 && w.start-head <= mostDistance {
			length = w.findMatch(head)
		}
		isFull := false
		if length >= shortestMatch {
			isFull = w.symbols.addMatch(w.start-w.position, length)
			w.ahead -= length
			if length <= w.effort.lazy && w.ahead >= shortestMatch {
				for range length - 1 {
					w.start++
					w.insertAt(w.start)
				}
				w.start++
			} else {
				w.start += length
				w.startHash(w.start)
			}
		} else {
			isFull = w.symbols.addLiteral(w.window[w.start])
			w.ahead--
			w.start++
		}
		if isFull {
			w.flushBlock(false)
		}
	}
	if mode != keep {
		w.end(mode)
	}
}

// compressSlow uses a match only if there is no better match at the next position. This is for the levels 4 to 9.
//
// Parameters:
//   - mode: tells what to do after the last byte.
func (w *Writer) compressSlow(mode mode) {
	for w.refill(mode) {
		head := 0
		if w.ahead >= shortestMatch {
			head = w.insertAt(w.start)
		}
		w.lastLength, w.lastPosition = w.length, w.position
		w.length = shortestMatch - 1
		if head != 0 && w.lastLength < w.effort.lazy && w.start-head <= mostDistance {
			w.length = w.findMatch(head)
			if w.length == shortestMatch && w.start-w.position > tooFar {
				w.length = shortestMatch - 1
			}
		}
		switch {
		case w.lastLength >= shortestMatch && w.length <= w.lastLength:
			last := w.start + w.ahead - shortestMatch // The last position with sufficient bytes for the hash table.
			isFull := w.symbols.addMatch(w.start-1-w.lastPosition, w.lastLength)
			w.ahead -= w.lastLength - 1
			for range w.lastLength - 2 {
				if w.start++; w.start <= last {
					w.insertAt(w.start)
				}
			}
			w.hasLiteral, w.length = false, shortestMatch-1
			w.start++
			if isFull {
				w.flushBlock(false)
			}
		case w.hasLiteral:
			if w.symbols.addLiteral(w.window[w.start-1]) {
				w.flushBlock(false)
			}
			w.start++
			w.ahead--
		default:
			w.hasLiteral = true
			w.start++
			w.ahead--
		}
	}
	if mode != keep {
		if w.hasLiteral {
			w.symbols.addLiteral(w.window[w.start-1])
			w.hasLiteral = false
		}
		w.end(mode)
	}
}
