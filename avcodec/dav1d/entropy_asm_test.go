// dav1d, entropy decoder: tests of the assembly code for coefficients
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && (amd64 || arm64)

package dav1d

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

// tokenResult has the results of the functions for the coefficients of a transform.
type tokenResult struct {
	reader       symbolReader
	coefficients [32 * 32]int32
	levels       tokenList
	small        [tokenContexts][4]uint16
	large        [21][4]uint16
	next, mean   int
	sum          uint32
}

// readRandomTokens reads the tokens and the signs of some transforms.
//
// Parameters:
//   - random: the source of the sizes and of the data. The same source gives the same result.
func readRandomTokens(random *rand.Rand) []tokenResult {
	data := make([]byte, 1+random.IntN(1000))
	for i := range data {
		data[i] = uint8(random.Uint32())
	}
	reader := newSymbolReader(data, random.IntN(4) != 0)
	results := make([]tokenResult, 4)
	for i := range results {
		r := &results[i]
		r.reader = reader
		for k := range r.small {
			list := randomList(random, 3)
			copy(r.small[k][:], list[:])
		}
		for k := range r.large {
			list := randomList(random, 3)
			copy(r.large[k][:], list[:])
		}
		size := random.IntN(transformSizes)
		d := &transformDimensions[size]
		steps := squareSteps[size]
		tokens := squareTokens{
			reader: &r.reader, coefficients: r.coefficients[:], levels: r.levels[:], steps: steps[:2+random.IntN(len(steps)-1)],
			small: &r.small, large: &r.large, stride: min(4*int(d.height), 32),
		}
		r.next, r.mean = tokens.read(1 + random.IntN(3))
		signs := signedTokens{
			reader: &r.reader, coefficients: r.coefficients[:], next: r.next, quantizer: random.Uint32N(1 << 15), shift: random.Uint32N(3),
			most: 1<<(15+2*random.Uint32N(3)) - 1,
		}
		signs.read()
		r.sum = signs.sum
		reader = r.reader
	}
	return results
}

// TestTokenAssembly compares the assembly code for coefficients with the plain code.
func TestTokenAssembly(t *testing.T) {
	if !hasSymbolAssembly {
		t.Skip("the processor does not support the assembly code")
	}
	defer func() { hasSymbolAssembly = true }()
	for seed := range uint64(2000) {
		hasSymbolAssembly = true
		got := readRandomTokens(rand.New(rand.NewPCG(seed, 1)))
		hasSymbolAssembly = false
		if want := readRandomTokens(rand.New(rand.NewPCG(seed, 1))); !reflect.DeepEqual(got, want) {
			t.Fatalf("seed %d: the results are different", seed)
		}
	}
}
