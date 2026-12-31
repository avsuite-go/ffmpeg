// Tests for the range coder
// Copyright (c) 2004 Michael Niedermayer <michaelni@gmx.at>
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

package rangecoder

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestNumbers writes numbers and reads them again.
func TestNumbers(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	numbers := []int32{0, 1, -1, math.MaxInt32, -math.MaxInt32, math.MinInt32 + 1}
	for range 10000 {
		numbers = append(numbers, int32(random.Uint32())>>random.IntN(32))
	}
	var e Encoder
	e.Reset(nil)
	states := NewStates()
	for i, v := range numbers {
		if v == math.MinInt32 {
			numbers[i], v = 0, 0
		}
		e.Number(&states, v, true)
	}
	d := NewDecoder(e.Finish(true))
	states = NewStates()
	for i, want := range numbers {
		if got := d.Number(&states, true); got != want {
			t.Fatalf("number %d is %d, want %d", i, got, want)
		}
	}
}

// TestDecisions compares the two functions that write a number.
func TestDecisions(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	var fast, simple Encoder
	fast.Reset(nil)
	simple.Reset(nil)
	fastStates, simpleStates := NewStates(), NewStates()
	for range 10000 {
		v, signed := int32(random.Uint32())>>random.IntN(32), random.IntN(2) == 0
		fast.Number(&fastStates, v, signed)
		for i, isOne := range Decisions(v, signed) {
			simple.Bit(&simpleStates[i], isOne)
		}
		if fastStates != simpleStates {
			t.Fatalf("the states are different after %d", v)
		}
	}
	if a, b := fast.Finish(false), simple.Finish(false); string(a) != string(b) {
		t.Fatal("the bytes are different")
	}
}
