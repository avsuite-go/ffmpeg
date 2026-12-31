// dav1d, entropy decoder: tests
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

package dav1d

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

// randomList makes a list of probabilities as the decoder uses it.
//
// Parameters:
//   - random: the source of the numbers.
//   - last: the largest value of the symbol.
func randomList(random *rand.Rand, last int) (list [16]uint16) {
	p := 32768
	for i := range last {
		p -= random.IntN(p/2 + 1)
		list[i] = uint16(min(p, 32767))
	}
	list[last] = uint16(random.IntN(33))
	return list
}

// isSame tells if two readers have the same state.
func (r *symbolReader) isSame(other *symbolReader) bool {
	return r.window == other.window && r.size == other.size && r.count == other.count && r.next == other.next && bytes.Equal(r.data, other.data)
}

// TestSymbolReader compares the functions, which can be in assembly, with the plain functions.
func TestSymbolReader(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for round := range 400 {
		data := make([]byte, 1+random.IntN(400))
		for i := range data {
			data[i] = uint8(random.Uint32())
		}
		got := newSymbolReader(data, round&3 != 0)
		want := got
		var lists [3][16][16]uint16
		for i := range lists {
			for last := range 15 {
				lists[i][last+1] = randomList(random, last+1)
			}
		}
		expected := lists
		for i := range 600 { // This is more than the data.
			var a, b int
			kind, last := random.IntN(3), 1+random.IntN(15)
			switch kind {
			case 0:
				a = got.symbol(lists[0][last][:], last)
				b = want.symbolPlain(expected[0][last][:], last)
			case 1:
				a = number(got.adaptiveBit((*[2]uint16)(lists[1][1][:])))
				b = number(want.adaptiveBitPlain((*[2]uint16)(expected[1][1][:])))
			case 2:
				a = got.largeToken((*[4]uint16)(lists[2][3][:]))
				b = want.largeTokenPlain((*[4]uint16)(expected[2][3][:]))
			}
			if a != b || lists != expected || !got.isSame(&want) {
				t.Fatalf("round %d, symbol %d, function %d, last %d: the result is %d, and not %d", round, i, kind, last, a, b)
			}
		}
	}
}

// BenchmarkSymbolReader measures the time for one symbol.
func BenchmarkSymbolReader(b *testing.B) {
	random := rand.New(rand.NewPCG(1, 2))
	data := make([]byte, 1<<16)
	for i := range data {
		data[i] = uint8(random.Uint32())
	}
	r := newSymbolReader(data, true)
	start := r
	for _, c := range []struct {
		name string
		last int
		read func(list []uint16, last int)
	}{
		{"3", 3, func(list []uint16, last int) { r.symbol(list, last) }},
		{"3 plain", 3, func(list []uint16, last int) { r.symbolPlain(list, last) }},
		{"7", 7, func(list []uint16, last int) { r.symbol(list, last) }},
		{"7 plain", 7, func(list []uint16, last int) { r.symbolPlain(list, last) }},
		{"15", 15, func(list []uint16, last int) { r.symbol(list, last) }},
		{"15 plain", 15, func(list []uint16, last int) { r.symbolPlain(list, last) }},
		{"bit", 1, func(list []uint16, _ int) { r.adaptiveBit((*[2]uint16)(list)) }},
		{"bit plain", 1, func(list []uint16, _ int) { r.adaptiveBitPlain((*[2]uint16)(list)) }},
	} {
		var lists [64][16]uint16
		for i := range lists {
			lists[i] = randomList(random, c.last)
		}
		b.Run(c.name, func(b *testing.B) {
			for i := 0; b.Loop(); i++ {
				if r.next >= len(data)-8 {
					r = start
				}
				c.read(lists[i&63][:], c.last)
			}
		})
	}
}
