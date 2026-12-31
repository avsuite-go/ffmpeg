// dav1d, entropy decoder: assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && (amd64 || arm64)

package dav1d

import "github.com/avsuite-go/kernels/base/cpu"

// hasSymbolAssembly tells if the processor can run the assembly code. On amd64, all processors with AVX2 also have BMI2 and LZCNT.
var hasSymbolAssembly = cpu.HasAssembly()

// symbolTable has the constants of the assembly code for one value of the parameter last.
type symbolTable struct {
	least [16]uint16 // The smallest limit of each part of the interval.
	ones  [16]uint16 // It is 1 for the number of the symbols, and 0 for the probabilities.
	most  [16]uint16 // The largest value of each element after the change.
}

var symbolTables = func() (tables [16]symbolTable) {
	for last := range tables {
		t := &tables[last]
		for i := range t.least {
			t.most[i] = 0xFFFF
			if i < last {
				t.least[i] = uint16(leastProbability * (last - i))
			}
		}
		t.ones[last], t.most[last] = 1, 32
	}
	return tables
}()

// symbolLengths is the number of elements that the assembly code reads for each value of the parameter last, minus one.
var symbolLengths = [16]uint8{3, 3, 3, 3, 7, 7, 7, 7, 15, 15, 15, 15, 15, 15, 15, 15}

// symbolAsm is [symbolReader.symbolPlain] in assembly.
//
//go:noescape
func symbolAsm(r *symbolReader, list *uint16, last int) int

// adaptiveBitAsm is [symbolReader.adaptiveBitPlain] in assembly.
//
//go:noescape
func adaptiveBitAsm(r *symbolReader, list *[2]uint16) bool

// largeTokenAsm is [symbolReader.largeTokenPlain] in assembly.
//
//go:noescape
func largeTokenAsm(r *symbolReader, list *[4]uint16) int

// refillReader calls [symbolReader.refill] for the assembly code at the end of the data.
//
// Parameters:
//   - r: the reader.
func refillReader(r *symbolReader) { r.refill() }

// symbol is [symbolReader.symbolPlain] in assembly, if the processor supports it.
//
// Parameters: refer to symbolPlain.
func (r *symbolReader) symbol(list []uint16, last int) int {
	if !hasSymbolAssembly {
		return r.symbolPlain(list, last)
	}
	_ = list[symbolLengths[last&15]]
	return symbolAsm(r, &list[0], last)
}

// adaptiveBit is [symbolReader.adaptiveBitPlain] in assembly, if the processor supports it.
//
// Parameters: refer to adaptiveBitPlain.
func (r *symbolReader) adaptiveBit(list *[2]uint16) bool {
	if !hasSymbolAssembly {
		return r.adaptiveBitPlain(list)
	}
	return adaptiveBitAsm(r, list)
}

// largeToken is [symbolReader.largeTokenPlain] in assembly, if the processor supports it.
//
// Parameters: refer to largeTokenPlain.
func (r *symbolReader) largeToken(list *[4]uint16) int {
	if !hasSymbolAssembly {
		return r.largeTokenPlain(list)
	}
	return largeTokenAsm(r, list)
}

// tokenReserve is the number of bytes in the stream that the assembly code needs for one token.
const tokenReserve = 64

// readSquareAsm reads tokens while there are more than [tokenReserve] bytes in the stream.
//
//go:noescape
func readSquareAsm(s *squareTokens)

// readFast reads tokens in assembly, if the processor supports it. It stops near the end of the data, or at index 0.
func (s *squareTokens) readFast() {
	if hasSymbolAssembly && s.reader.next+tokenReserve <= len(s.reader.data) {
		readSquareAsm(s)
	}
}

// readSignsAsm calculates coefficients while there are more than [tokenReserve] bytes in the stream. It stops at a long token.
//
//go:noescape
func readSignsAsm(s *signedTokens)

// readFast calculates coefficients in assembly, if the processor supports it. It stops near the end of the data, at a long token, or
// after the last token.
func (s *signedTokens) readFast() {
	if hasSymbolAssembly && s.reader.next+tokenReserve <= len(s.reader.data) {
		readSignsAsm(s)
	}
}
