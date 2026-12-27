// Copyright 2026 chyinan and the contributors of OpenJOC
//
// This file is part of ffmpeg-go.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package joc

import (
	"math/rand/v2"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

// write writes the code of a value.
//
// Parameters:
//   - w: the target.
//   - value: the value.
func (t tree) write(w *bitio.Writer, value int) {
	var find func(node int16, code uint32, n int) bool
	find = func(node int16, code uint32, n int) bool {
		if node < 0 {
			if int(-node-1) == value {
				w.Bits(n, code)
				return true
			}
			return false
		}
		return find(t[node][0], code<<1, n+1) || find(t[node][1], code<<1|1, n+1)
	}
	if !find(0, 0, 0) {
		panic("the tree does not have the value")
	}
}

// Payload makes the data of a frame with random factors from -1 to 1.
//
// Parameters:
//   - random: the source of the numbers.
//   - downmix: refer to [Frame].
//   - objects: the number of objects.
//   - sequence: refer to [Frame].
//   - part: the probability that an object has new factors.
func Payload(random *rand.Rand, downmix, objects, sequence int, part float64) []byte {
	var w bitio.Writer
	w.Bits(3, uint32(downmix))
	w.Bits(6, uint32(objects-1))
	w.Bits(3, 0)
	w.Bits(3, 2+random.Uint32N(3)) // The gain is less than 2.
	w.Bits(5, random.Uint32N(32))
	w.Bits(10, uint32(sequence))
	codings, counts := make([]coding, objects), make([]int, objects)
	for i := range objects {
		isNew := random.Float64() < part
		if w.Flag(isNew); !isNew {
			continue
		}
		c, code := &codings[i], random.IntN(len(bandWidths))
		c.widths, c.isSparse, c.fine, counts[i] = bandWidths[code], random.IntN(2) == 0, random.IntN(2), 1+random.IntN(2)
		w.Bits(3, uint32(code))
		w.Flag(c.isSparse)
		w.Bits(1, uint32(c.fine))
		isSteep := random.IntN(2) == 0
		w.Flag(isSteep)
		w.Bits(1, uint32(counts[i]-1))
		if isSteep {
			first := random.Uint32N(slotCount)
			for j := range counts[i] {
				w.Bits(5, first+uint32(j)*random.Uint32N(slotCount-first))
			}
		}
	}
	for i := range objects {
		for range counts[i] {
			codings[i].write(&w, random, len(carriers[downmix]))
		}
	}
	return w.Bytes()
}

// write writes random factors for one point.
//
// Parameters:
//   - w: the target.
//   - random: the source of the numbers.
//   - count: the number of carriers.
func (c *coding) write(w *bitio.Writer, random *rand.Rand, count int) {
	steps := 96 << c.fine
	next := func() int { return steps/2 + random.IntN(11<<c.fine) - 5<<c.fine }
	if !c.isSparse {
		for range count {
			last := steps / 2
			for range c.widths {
				v := next()
				fullTrees[c.fine].write(w, (v-last+steps)%steps)
				last = v
			}
		}
		return
	}
	initial := 50 << c.fine
	selected := make([]int, len(c.widths))
	for i := range selected {
		if selected[i] = random.IntN(count); i > 0 && random.IntN(2) == 0 {
			selected[i] = selected[i-1]
		}
	}
	w.Bits(3, uint32(selected[0]))
	for i := 1; i < len(selected); i++ {
		channelTrees[(count-5)/2].write(w, (selected[i]-selected[i-1]+count)%count)
	}
	last := initial
	for i := range selected {
		if i > 0 && selected[i] != selected[i-1] {
			last = initial
		}
		v := next()
		sparseTrees[c.fine].write(w, (v-last+steps)%steps)
		last = v
	}
}
