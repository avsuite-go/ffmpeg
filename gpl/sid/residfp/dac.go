// Digital to analogue converters of the SID
//
// Copyright 2011-2026 Leandro Nini <drfiemost@users.sourceforge.net>
// Copyright 2007-2010 Antti Lankila
// Copyright 2004, 2010 Dag Lem <resid@nimrod.no>
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from Dac.cpp in libresidfp 1.1.0.

package residfp

import "math"

// The part of the current that a bit gives when it is off.
const (
	leakage6581 = 0.0075
	leakage8580 = 0.0035
)

// converter is a digital to analogue converter made of an R-2R ladder. The two resistors of the ladder do not have the exact
// ratio in the MOS6581, thus the steps of the converter do not have the same size.
type converter struct {
	bits    []float64 // The output of each bit.
	leakage float64
}

// newConverter calculates the ladder of a converter.
//
// Parameters:
//   - bits: the number of bits.
//   - model: the version of the chip.
func newConverter(bits int, model Model) *converter {
	c := &converter{bits: make([]float64, bits), leakage: leakage8580}
	ratio, hasTermination := 2.0, true
	if model == MOS6581 {
		c.leakage, ratio, hasTermination = leakage6581, 2.2, false
	}
	parallel := func(r float64) float64 { return float64(ratio*r) / (ratio + r) }
	sum := 0.0
	for set := range c.bits {
		voltage, resistance := 1.0, math.Inf(1)
		if hasTermination {
			resistance = ratio
		}
		// This is the resistance of the ladder below the bit.
		for range set {
			if math.IsInf(resistance, 1) {
				resistance = 1 + ratio
			} else {
				resistance = 1 + parallel(resistance)
			}
		}
		if math.IsInf(resistance, 1) {
			resistance = ratio
		} else {
			resistance = parallel(resistance)
			voltage = voltage * resistance / ratio
		}
		// The voltage goes through the steps of the ladder above the bit.
		for range bits - set - 1 {
			resistance++
			current := voltage / resistance
			resistance = parallel(resistance)
			voltage = resistance * current
		}
		c.bits[set] = voltage
		sum += voltage
	}
	for i := range c.bits {
		c.bits[i] /= sum
	}
	return c
}

// output returns the analogue value for a digital value. The full scale is 1.
//
// Parameters:
//   - input: the digital value.
func (c *converter) output(input int) float64 {
	value := 0.0
	for i, bit := range c.bits {
		if input>>i&1 != 0 {
			value += bit
		} else {
			value += float64(bit * c.leakage)
		}
	}
	return value
}

// saturate applies the curve of the output transistor of the waveform converter in the MOS6581.
//
// Parameters:
//   - x: the output of the converter.
func saturate(x float64) float64 {
	const gain, saturation = 1.1, 1.1
	return float64(gain*x) + float64((1.-gain)*saturation*x*x*x)
}
