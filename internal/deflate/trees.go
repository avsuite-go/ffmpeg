// output deflated data using Huffman coding
// Copyright (C) 1995-2021 Jean-loup Gailly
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

// Ported to Go from trees.c in zlib 1.3. This is an altered version of the original software.

package deflate

const (
	literals      = 256
	endOfBlock    = 256
	lengthCodes   = 29
	literalCodes  = literals + 1 + lengthCodes
	distanceCodes = 30
	sizeCodes     = 19 // The codes for the lengths of the other codes.
	heapSize      = 2*literalCodes + 1
	mostBits      = 15
	mostSizeBits  = 7

	mostSymbols = 1<<14 - 1 // The number of symbols in a block.
)

// These codes give a length for several symbols.
const (
	repeatLast  = 16 // 3 to 6 times the last length. The number has 2 bits.
	repeatZero  = 17 // 3 to 10 times zero. The number has 3 bits.
	repeatZeros = 18 // 11 to 138 times zero. The number has 7 bits.
)

// sizeOrder is the order of the lengths for the size codes.
var sizeOrder = [sizeCodes]uint8{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

// lengthExtra, distanceExtra and sizeExtra have the number of bits after each code.
var (
	lengthExtra   = [lengthCodes]uint8{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	distanceExtra = [distanceCodes]uint8{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	sizeExtra     = [sizeCodes]uint8{repeatLast: 2, repeatZero: 3, repeatZeros: 7}
)

// These tables connect the lengths and the distances of the matches to their codes. The lengths start at three bytes, and the
// distances at one byte.
var (
	lengthBase   [lengthCodes]uint8
	lengthCode   [256]uint8
	distanceBase [distanceCodes]uint16
	distanceCode [512]uint8 // The distances below 256, and then the distances divided by 128.

	fixedLiterals  [literalCodes + 2]node
	fixedDistances [distanceCodes]node
)

func init() {
	length := 0
	for code := range lengthCodes - 1 {
		lengthBase[code] = uint8(length)
		for range 1 << lengthExtra[code] {
			lengthCode[length] = uint8(code)
			length++
		}
	}
	lengthCode[255], lengthBase[lengthCodes-1] = lengthCodes-1, 255 // The longest match has its own code.
	distance := 0
	for code := range distanceCodes {
		distanceBase[code] = uint16(distance)
		for range 1 << distanceExtra[code] {
			if distance < 256 {
				distanceCode[distance] = uint8(code)
			} else {
				distanceCode[256+distance>>7] = uint8(code)
			}
			distance++
		}
	}
	for i := range fixedLiterals {
		switch {
		case i < 144:
			fixedLiterals[i].length = 8
		case i < 256:
			fixedLiterals[i].length = 9
		case i < 280:
			fixedLiterals[i].length = 7
		default:
			fixedLiterals[i].length = 8
		}
	}
	setCodes(fixedLiterals[:])
	for i := range fixedDistances {
		fixedDistances[i].length = 5
	}
	setCodes(fixedDistances[:])
}

// findDistance returns the code for a distance.
//
// Parameters:
//   - distance: the distance minus one.
func findDistance(distance uint32) uint8 {
	if distance < 256 {
		return distanceCode[distance]
	}
	return distanceCode[(256+distance>>7)&511]
}

// node is a symbol, or a group of symbols, in a Huffman tree.
type node struct {
	count  uint16
	parent uint16
	length uint16 // The number of bits.
	code   uint16 // The bits, with the first one as the lowest one.
}

// setCodes calculates the codes from their lengths.
//
// Parameters:
//   - tree: the symbols.
func setCodes(tree []node) {
	var counts, next [mostBits + 1]uint16
	for i := range tree {
		counts[tree[i].length]++
	}
	counts[0] = 0
	code := uint16(0)
	for length := 1; length <= mostBits; length++ {
		code = (code + counts[length-1]) << 1
		next[length] = code
	}
	for i := range tree {
		n := &tree[i]
		if n.length == 0 {
			continue
		}
		v := next[n.length]
		next[n.length]++
		n.code = 0
		for range n.length {
			n.code, v = n.code<<1|v&1, v>>1
		}
	}
}

// alphabet is a set of symbols with their Huffman tree.
type alphabet struct {
	nodes   []node // The symbols, and then the groups of symbols.
	symbols int
	fixed   []node // The codes that the format specifies, or nil.
	extra   []uint8
	base    int // The first symbol with extra bits.
	limit   int // The largest number of bits in a code.
	largest int // The last symbol that occurs in the block.
}

// symbols has the symbols of a block, and writes them.
type symbols struct {
	list      []uint32 // The distance multiplied by 256, and the literal or the length minus three.
	literals  alphabet
	distances alphabet
	sizes     alphabet

	best, fixed int // The sizes of the block in bits with its own codes and with the fixed codes.

	heap       [heapSize]int
	heapLength int
	heapStart  int // The heap has the sorted symbols from this position to its end.
	depth      [heapSize]uint8

	data  []byte // The output that the writer did not take yet.
	bits  uint64 // The bits that are not a full byte yet.
	count uint
}

// reset prepares the object for a new stream.
func (s *symbols) reset() {
	if s.list == nil {
		s.list = make([]uint32, 0, mostSymbols)
		s.literals = alphabet{
			nodes: make([]node, heapSize), symbols: literalCodes, fixed: fixedLiterals[:], extra: lengthExtra[:], base: literals + 1, limit: mostBits,
		}
		s.distances = alphabet{
			nodes: make([]node, 2*distanceCodes+1), symbols: distanceCodes, fixed: fixedDistances[:], extra: distanceExtra[:], limit: mostBits,
		}
		s.sizes = alphabet{nodes: make([]node, 2*sizeCodes+1), symbols: sizeCodes, extra: sizeExtra[:], limit: mostSizeBits}
	}
	s.data, s.bits, s.count = s.data[:0], 0, 0
	s.startBlock()
}

// startBlock removes the symbols of the last block.
func (s *symbols) startBlock() {
	for _, a := range []*alphabet{&s.literals, &s.distances, &s.sizes} {
		for i := range a.nodes[:a.symbols] {
			a.nodes[i].count = 0
		}
	}
	s.literals.nodes[endOfBlock].count = 1
	s.best, s.fixed, s.list = 0, 0, s.list[:0]
}

// addLiteral adds a byte to the block. The result is true if the block is full.
//
// Parameters:
//   - v: the byte.
func (s *symbols) addLiteral(v byte) bool {
	s.list = append(s.list, uint32(v))
	s.literals.nodes[v].count++
	return len(s.list) == mostSymbols
}

// addMatch adds a match to the block. The result is true if the block is full.
//
// Parameters:
//   - distance: the distance to the earlier bytes.
//   - length: the number of bytes.
func (s *symbols) addMatch(distance, length int) bool {
	length -= shortestMatch
	s.list = append(s.list, uint32(distance)<<8|uint32(length))
	s.literals.nodes[literals+1+int(lengthCode[length&255])].count++
	s.distances.nodes[findDistance(uint32(distance-1))].count++
	return len(s.list) == mostSymbols
}

// take returns the full bytes of the output. They are valid until the next call of a method.
func (s *symbols) take() []byte {
	for s.count >= 8 {
		s.data = append(s.data, byte(s.bits))
		s.bits >>= 8
		s.count -= 8
	}
	out := s.data
	s.data = s.data[:0]
	return out
}

// write adds bits to the output.
//
// Parameters:
//   - v: the bits, with the first one as the lowest one.
//   - n: the number of bits.
func (s *symbols) write(v uint32, n uint) {
	s.bits |= uint64(v) << s.count
	if s.count += n; s.count >= 32 {
		s.data = append(s.data, byte(s.bits), byte(s.bits>>8), byte(s.bits>>16), byte(s.bits>>24))
		s.bits >>= 32
		s.count -= 32
	}
}

// align writes zeros until the start of a byte.
func (s *symbols) align() { s.write(0, -s.count&7) }

// less tells if a node must come before a different node.
//
// Parameters:
//   - tree: the nodes.
//   - n, m: the nodes to compare.
func (s *symbols) less(tree []node, n, m int) bool {
	a, b := tree[n].count, tree[m].count
	return a < b || a == b && s.depth[n] <= s.depth[m]
}

// sink moves a node down in the heap until the heap has the correct order.
//
// Parameters:
//   - tree: the nodes.
//   - k: the position in the heap.
func (s *symbols) sink(tree []node, k int) {
	v := s.heap[k]
	for j := 2 * k; j <= s.heapLength; j *= 2 {
		if j < s.heapLength && s.less(tree, s.heap[j+1], s.heap[j]) {
			j++
		}
		if s.less(tree, v, s.heap[j]) {
			break
		}
		s.heap[k] = s.heap[j]
		k = j
	}
	s.heap[k] = v
}

// build makes the best codes for an alphabet, and adds the size of its symbols to the sizes of the block.
//
// Parameters:
//   - a: the alphabet.
func (s *symbols) build(a *alphabet) {
	tree := a.nodes
	s.heapLength, s.heapStart, a.largest = 0, heapSize, -1
	for n := range a.symbols {
		if tree[n].count == 0 {
			tree[n].length = 0
			continue
		}
		s.heapLength++
		s.heap[s.heapLength], a.largest, s.depth[n] = n, n, 0
	}
	// The format needs two codes or more.
	for s.heapLength < 2 {
		n := 0
		if a.largest < 2 {
			a.largest++
			n = a.largest
		}
		s.heapLength++
		s.heap[s.heapLength], tree[n].count, s.depth[n] = n, 1, 0
		s.best--
		if a.fixed != nil {
			s.fixed -= int(a.fixed[n].length)
		}
	}
	for n := s.heapLength / 2; n >= 1; n-- {
		s.sink(tree, n)
	}
	// Join the two nodes that occur least frequently until there is only one.
	for next := a.symbols; s.heapLength >= 2; next++ {
		n := s.heap[1]
		s.heap[1] = s.heap[s.heapLength]
		s.heapLength--
		s.sink(tree, 1)
		m := s.heap[1]
		s.heapStart -= 2
		s.heap[s.heapStart+1], s.heap[s.heapStart] = n, m
		tree[next].count = tree[n].count + tree[m].count
		s.depth[next] = max(s.depth[n], s.depth[m]) + 1
		tree[n].parent, tree[m].parent = uint16(next), uint16(next)
		s.heap[1] = next
		s.sink(tree, 1)
	}
	s.heapStart--
	s.heap[s.heapStart] = s.heap[1]
	s.setLengths(a)
	setCodes(tree[:a.largest+1])
}

// setLengths calculates the lengths of the codes from the tree.
//
// Parameters:
//   - a: the alphabet.
func (s *symbols) setLengths(a *alphabet) {
	tree := a.nodes
	var counts [mostBits + 1]int
	tooLong := 0
	tree[s.heap[s.heapStart]].length = 0
	for _, n := range s.heap[s.heapStart+1:] {
		length := int(tree[tree[n].parent].length) + 1
		if length > a.limit {
			length = a.limit
			tooLong++
		}
		tree[n].length = uint16(length)
		if n > a.largest {
			continue // This is not a symbol.
		}
		counts[length]++
		extra := 0
		if n >= a.base {
			extra = int(a.extra[n-a.base])
		}
		s.best += int(tree[n].count) * (length + extra)
		if a.fixed != nil {
			s.fixed += int(tree[n].count) * (int(a.fixed[n].length) + extra)
		}
	}
	if tooLong == 0 {
		return
	}
	for ; tooLong > 0; tooLong -= 2 {
		length := a.limit - 1
		for counts[length] == 0 {
			length--
		}
		counts[length]--
		counts[length+1] += 2
		counts[a.limit]--
	}
	at := heapSize
	for length := a.limit; length != 0; length-- {
		for left := counts[length]; left > 0; {
			at--
			n := s.heap[at]
			if n > a.largest {
				continue
			}
			s.best += (length - int(tree[n].length)) * int(tree[n].count)
			tree[n].length = uint16(length)
			left--
		}
	}
}

// eachSize divides the lengths of the codes into groups with the same length.
//
// Parameters:
//   - a: the alphabet with the codes.
//   - do: gets the code for a group, and the number for the bits after it.
func eachSize(a *alphabet, do func(code, extra int)) {
	last := -1
	lengths := a.nodes[:a.largest+1]
	for i := 0; i < len(lengths); {
		length := int(lengths[i].length)
		most, least := 7, 4
		switch length {
		case 0:
			most, least = 138, 3
		case last:
			most, least = 6, 3
		}
		count := 1
		for count < most && i+count < len(lengths) && int(lengths[i+count].length) == length {
			count++
		}
		i += count
		switch {
		case count < least:
			for range count {
				do(length, 0)
			}
		case length != 0:
			if length != last {
				do(length, 0)
				count--
			}
			do(repeatLast, count-3)
		case count <= 10:
			do(repeatZero, count-3)
		default:
			do(repeatZeros, count-11)
		}
		last = length
	}
}

// writeBlock selects the best method for a block, and writes the block.
//
// Parameters:
//   - plain: the data of the block without compression.
//   - hasPlain: this data is available.
//   - last: this is the last block of the stream.
func (s *symbols) writeBlock(plain []byte, hasPlain, last bool) {
	s.build(&s.literals)
	s.build(&s.distances)
	for _, a := range []*alphabet{&s.literals, &s.distances} {
		eachSize(a, func(code, _ int) { s.sizes.nodes[code].count++ })
	}
	s.build(&s.sizes)
	sizeCount := sizeCodes
	for sizeCount > 4 && s.sizes.nodes[sizeOrder[sizeCount-1]].length == 0 {
		sizeCount--
	}
	s.best += 3*sizeCount + 5 + 5 + 4

	best, fixed := (s.best+3+7)/8, (s.fixed+3+7)/8
	best = min(best, fixed)
	end := uint32(0)
	if last {
		end = 1
	}
	const isFixed, isDynamic = 1 << 1, 2 << 1
	switch {
	case hasPlain && len(plain)+4 <= best:
		s.write(end, 3)
		s.align()
		header := appendStoredHeader(nil, len(plain), last)
		s.data = append(append(s.take(), header[1:]...), plain...)
	case best == fixed:
		s.write(isFixed|end, 3)
		s.writeSymbols(fixedLiterals[:], fixedDistances[:])
	default:
		s.write(isDynamic|end, 3)
		s.write(uint32(s.literals.largest-256), 5)
		s.write(uint32(s.distances.largest), 5)
		s.write(uint32(sizeCount-4), 4)
		for _, code := range sizeOrder[:sizeCount] {
			s.write(uint32(s.sizes.nodes[code].length), 3)
		}
		for _, a := range []*alphabet{&s.literals, &s.distances} {
			eachSize(a, func(code, extra int) {
				n := &s.sizes.nodes[code]
				s.write(uint32(n.code), uint(n.length))
				s.write(uint32(extra), uint(sizeExtra[code]))
			})
		}
		s.writeSymbols(s.literals.nodes, s.distances.nodes)
	}
	s.startBlock()
	if last {
		s.align()
	}
}

// writeEmptyBlock writes a block without data. The output is then at the start of a byte.
func (s *symbols) writeEmptyBlock() {
	s.write(0, 3)
	s.align()
	s.data = append(s.take(), appendStoredHeader(nil, 0, false)[1:]...)
}

// writeSymbols writes all symbols of the block.
//
// Parameters:
//   - lengths: the codes for the literals and the lengths.
//   - distances: the codes for the distances.
func (s *symbols) writeSymbols(lengths, distances []node) {
	lengths, distances = lengths[:literalCodes], distances[:distanceCodes]
	for _, symbol := range s.list {
		distance, value := symbol>>8, symbol&255
		if distance == 0 {
			n := &lengths[value]
			s.write(uint32(n.code), uint(n.length))
			continue
		}
		code := lengthCode[value]
		n := &lengths[literals+1+int(code)]
		s.write(uint32(n.code)|(value-uint32(lengthBase[code]))<<n.length, uint(n.length)+uint(lengthExtra[code]))
		distance--
		code = findDistance(distance)
		n = &distances[code]
		s.write(uint32(n.code)|(distance-uint32(distanceBase[code]))<<n.length, uint(n.length)+uint(distanceExtra[code]))
	}
	n := &lengths[endOfBlock]
	s.write(uint32(n.code), uint(n.length))
}
