// Tests of the functions for coefficients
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

package cabac

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"testing"
)

// testLevelTables is the selection of the contexts for most blocks of H.264.
var testLevelTables = LevelTables{
	One:        [8]uint8{1, 2, 3, 4, 0, 0, 0, 0},
	Large:      [8]uint8{5, 5, 5, 5, 6, 7, 8, 9},
	AfterOne:   [8]uint8{1, 2, 3, 3, 4, 5, 6, 7},
	AfterLarge: [8]uint8{4, 4, 4, 4, 5, 6, 7, 7},
}

// coder is a decoder with some contexts.
type coder struct {
	Decoder
	states [64]uint8
}

// newCoder makes a decoder with random data.
//
// Parameters:
//   - random: the source of the numbers.
//   - size: the number of bytes.
func newCoder(random *rand.Rand, size int) *coder {
	data := make([]byte, size)
	for i := range data {
		data[i] = uint8(random.Uint32())
	}
	data[0] &= 0x7F // The decoder refuses larger values.
	c := new(coder)
	if !c.Open(data) {
		panic("the data for the test are not correct")
	}
	for i := range c.states {
		c.states[i] = uint8(random.IntN(125))
	}
	return c
}

// isSame tells if two decoders have the same position in the same data. One of them can have more bits in its memory.
//
// Parameters:
//   - a, b: the decoders. The function changes them.
func isSame(a, b *coder) bool {
	for a.spare < b.spare {
		a.refill()
	}
	for b.spare < a.spare {
		b.refill()
	}
	return a.value == b.value && a.spare == b.spare && a.width == b.width && a.next == b.next && a.states == b.states
}

// randomNumbers returns numbers of contexts.
//
// Parameters:
//   - random: the source of the numbers.
//   - count: the number of elements.
//   - limit: the first number that is not possible.
func randomNumbers(random *rand.Rand, count, limit int) []uint8 {
	list := make([]uint8, count)
	for i := range list {
		list[i] = uint8(random.IntN(limit))
	}
	return list
}

// TestCoefficients compares the functions, which can be in assembly, with the plain functions, also after the end of the data.
func TestCoefficients(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	for _, c := range []struct {
		name string
		// run calls the function, or the plain function. It returns the results as bytes.
		run func(c *coder, random *rand.Rand, isPlain bool) []uint8
	}{
		{"symbol", func(c *coder, random *rand.Rand, isPlain bool) []uint8 {
			state := &c.states[random.IntN(64)]
			if isPlain {
				return []uint8{uint8(symbolPlain(&c.Decoder, state))}
			}
			return []uint8{uint8(c.Symbol(state))}
		}},
		{"positions", func(c *coder, random *rand.Rand, isPlain bool) []uint8 {
			var to [64]uint8
			size := 1 + random.IntN(63)
			offsets, ends, read := randomNumbers(random, size, 15), randomNumbers(random, size, 9), c.Positions
			if isPlain {
				read = c.positionsPlain
			}
			return append(to[:], uint8(read(c.states[:], c.states[20:], offsets, ends, &to)))
		}},
		{"levels", func(c *coder, random *rand.Rand, isPlain bool) (result []uint8) {
			levels, read := make([]int32, 1+random.IntN(64)), c.Levels
			if isPlain {
				read = c.levelsPlain
			}
			read(c.states[40:], &testLevelTables, levels)
			for _, v := range levels {
				result = append(result, uint8(v), uint8(v>>8), uint8(v>>16), uint8(v>>24))
			}
			return result
		}},
		{"flags", func(c *coder, random *rand.Rand, isPlain bool) []uint8 {
			var list [16]uint8
			start, count, read := random.IntN(16), 0, c.Flags
			if start < 15 {
				count = 1
			}
			if isPlain {
				read = c.flagsPlain
			}
			contexts := [16]uint8(randomNumbers(random, 16, 9))
			count = read((*[9]uint8)(c.states[8:]), &contexts, start, count, &list)
			return append(slices.Clone(list[:count]), uint8(count)) // The other elements have no meaning.
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for round := range uint64(200) {
				got := newCoder(random, 30+random.IntN(3000))
				want := new(coder)
				*want = *got
				first, second := rand.New(rand.NewPCG(round, 3)), rand.New(rand.NewPCG(round, 3))
				for i := range 200 {
					if a, b := c.run(got, first, false), c.run(want, second, true); !bytes.Equal(a, b) || !isSame(got, want) {
						t.Fatalf("round %d, call %d: the result is %d, and not %d", round, i, a, b)
					}
				}
			}
		})
	}
}

// BenchmarkCoefficients measures the time to read the coefficients of a block.
func BenchmarkCoefficients(b *testing.B) {
	random := rand.New(rand.NewPCG(1, 2))
	c := newCoder(random, 1<<16)
	start := *c
	offsets, ends := randomNumbers(random, 63, 15), randomNumbers(random, 63, 9)
	contexts := [16]uint8(randomNumbers(random, 16, 9))
	var positions [64]uint8
	var levels [16]int32
	var list [16]uint8
	for name, read := range map[string]func(){
		"positions": func() { c.Positions(c.states[:], c.states[20:], offsets, ends, &positions) },
		"levels":    func() { c.Levels(c.states[40:], &testLevelTables, levels[:]) },
		"flags":     func() { c.Flags((*[9]uint8)(c.states[8:]), &contexts, 15, 0, &list) },

		"positions, plain": func() { c.positionsPlain(c.states[:], c.states[20:], offsets, ends, &positions) },
		"levels, plain":    func() { c.levelsPlain(c.states[40:], &testLevelTables, levels[:]) },
		"flags, plain":     func() { c.flagsPlain((*[9]uint8)(c.states[8:]), &contexts, 15, 0, &list) },
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if c.next >= len(c.data) {
					*c = start
				}
				read()
			}
		})
	}
}
