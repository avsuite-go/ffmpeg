// Tables for the PQ transfer function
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

package dovi

import (
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

// These are the constants of the PQ function in SMPTE ST 2084.
const (
	pqM1 = 2610. / 4096 / 4
	pqM2 = 2523. / 4096 * 128
	pqC1 = 3424. / 4096
	pqC2 = 2413. / 4096 * 32
	pqC3 = 2392. / 4096 * 32
)

// These constants give the sizes of the [lightTables].
const (
	linearSteps  = 1 << 14
	fractionBits = 23  // The number of bits in the fraction of a float32.
	octaveBits   = 6   // Each range between two powers of two has 2 to the power of octaveBits steps.
	leastPower   = -56 // The table starts at 2 to the power of this number. The result for less light is nearly zero.
	codeShift    = fractionBits - octaveBits
	codeStart    = (127 + leastPower) << fractionBits // The bits of the first number in the table.
)

// lightTables contains the PQ function and its inverse. The functions with exact powers need approximately 15 times more time.
type lightTables struct {
	linears [linearSteps + 2]float32
	// codes has the steps of a floating-point number, thus it is exact for dark colors.
	codes [-leastPower<<octaveBits + 2]float32
}

// sharedLight returns the tables. The first call makes them.
var sharedLight = sync.OnceValue(func() *lightTables {
	t := new(lightTables)
	for i := range t.linears {
		t.linears[i] = float32(pqToLinear(min(float64(i)/linearSteps, 1)))
	}
	for i := range t.codes {
		t.codes[i] = float32(linearToPQ(min(float64(math.Float32frombits(uint32(codeStart+i<<codeShift))), 1)))
	}
	return t
})

// pqToLinear returns the light for a code. The value 1 is a luminance of 10000 candelas for each square meter.
//
// Parameters:
//   - v: the code, from 0 to 1.
func pqToLinear(v float64) float64 {
	v = libm.Pow(v, 1/pqM2)
	return libm.Pow(max(v-pqC1, 0)/(pqC2-float64(pqC3*v)), 1/pqM1)
}

// linearToPQ returns the code for a quantity of light. It is the inverse of [pqToLinear].
//
// Parameters:
//   - v: the light, from 0 to 1.
func linearToPQ(v float64) float64 {
	v = libm.Pow(v, pqM1)
	return libm.Pow((pqC1+float64(pqC2*v))/(1+float64(pqC3*v)), pqM2)
}

// linear returns the light for a code. It limits the code to the range from 0 to 1.
//
// Parameters:
//   - v: the code.
func (t *lightTables) linear(v float32) float32 {
	v = float32(min(max(v, 0), 1) * linearSteps)
	i := int(v)
	low := t.linears[i]
	return low + float32((t.linears[i+1]-low)*(v-float32(i)))
}

// code returns the code for a quantity of light. It limits the light to the range from 0 to 1.
//
// Parameters:
//   - v: the light.
func (t *lightTables) code(v float32) float32 {
	position := math.Float32bits(min(max(v, 1./(1<<-leastPower)), 1)) - codeStart
	i := position >> codeShift
	low, rest := t.codes[i], float32(position&(1<<codeShift-1))
	return low + float32((t.codes[i+1]-low)*float32(rest*(1./(1<<codeShift))))
}
