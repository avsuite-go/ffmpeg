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
	"testing"
)

// TestLightTables compares the tables with the exact functions. The unit of the differences is a code with 16 bits.
func TestLightTables(t *testing.T) {
	const steps, unit, most = 100_003, 1. / 65535, 1.25
	light := sharedLight()
	var toLinear, toCode float64
	for i := range steps + 1 {
		v := float32(float64(i) / steps)
		// The difference of the light is important only after the conversion to a code.
		toLinear = max(toLinear, math.Abs(linearToPQ(float64(light.linear(v)))-float64(v)))
		linear := float32(pqToLinear(float64(v)))
		toCode = max(toCode, math.Abs(float64(light.code(linear))-linearToPQ(float64(linear))))
	}
	t.Logf("the largest differences are %.3f and %.3f", toLinear/unit, toCode/unit)
	if toLinear > most*unit || toCode > most*unit {
		t.Error("the tables are not exact")
	}
	for _, v := range []float32{-1, 0, 1, 2, float32(math.Inf(1))} {
		want := float64(min(max(v, 0), 1))
		if got := float64(light.linear(v)); math.Abs(got-want) > 1e-6 {
			t.Errorf("the light for %g is %g", v, got)
		}
		if got := float64(light.code(v)); math.Abs(got-want) > unit {
			t.Errorf("the code for %g is %g", v, got)
		}
	}
}
