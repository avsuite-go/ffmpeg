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

package ptx

import (
	"math"
	"math/bits"
)

// float returns the number for its bits.
//
// Parameters:
//   - v: the bits.
func float(v uint64) float32 { return math.Float32frombits(uint32(v)) }

// calculation returns the result of an instruction. The caller removes the high bits that the type does not have.
//
// Parameters:
//   - v: the bits of the operands.
type calculation func(v *[5]uint64) uint64

// floats makes a calculation with floating-point numbers.
//
// Parameters:
//   - f: the function.
func floats(f func(a, b, c float32) float32) calculation {
	return func(v *[5]uint64) uint64 { return uint64(math.Float32bits(f(float(v[0]), float(v[1]), float(v[2])))) }
}

// single makes a calculation with one floating-point number.
//
// Parameters:
//   - f: the function.
func single(f func(a float64) float64) calculation {
	return floats(func(a, _, _ float32) float32 { return float32(f(float64(a))) })
}

// truth returns 1 for true and 0 for false.
//
// Parameters:
//   - v: the value.
func truth(v bool) uint64 {
	if v {
		return 1
	}
	return 0
}

// compareFloats makes a comparison of floating-point numbers.
//
// Parameters:
//   - f: the comparison.
func compareFloats(f func(a, b float32) bool) calculation {
	return func(v *[5]uint64) uint64 { return truth(f(float(v[0]), float(v[1]))) }
}

// compareIntegers makes a comparison of signed integers with 32 bits.
//
// Parameters:
//   - f: the comparison.
func compareIntegers(f func(a, b int32) bool) calculation {
	return func(v *[5]uint64) uint64 { return truth(f(int32(v[0]), int32(v[1]))) }
}

// These calculations have more than one name.
var (
	move     calculation = func(v *[5]uint64) uint64 { return v[0] }
	add      calculation = func(v *[5]uint64) uint64 { return v[0] + v[1] }
	multiply calculation = func(v *[5]uint64) uint64 { return v[0] * v[1] }
	right    calculation = func(v *[5]uint64) uint64 { return v[0] >> min(v[1], 63) }
)

// operations gives the calculations. A name has the type only if the calculation depends on it.
var operations = map[string]calculation{
	"mov": move, "cvta": move, "cvt.u16.u32.": move, "cvt.u32.u16.": move,
	"cvt.s64.s32.": func(v *[5]uint64) uint64 { return uint64(int64(int32(v[0]))) },

	"add": add, "add.f32": floats(func(a, b, _ float32) float32 { return a + b }),
	"sub.f32": floats(func(a, b, _ float32) float32 { return a - b }),
	"mul.lo":  multiply, "mul..f32": floats(func(a, b, _ float32) float32 { return a * b }),
	"mul.wide.s32": func(v *[5]uint64) uint64 { return uint64(int64(int32(v[0])) * int64(int32(v[1]))) },
	"mad.lo":       func(v *[5]uint64) uint64 { return v[0]*v[1] + v[2] },
	"div.f32":      floats(func(a, b, _ float32) float32 { return a / b }),
	"fma.f32":      floats(func(a, b, c float32) float32 { return fma(a, b, c) }),
	"neg.f32":      floats(func(a, _, _ float32) float32 { return -a }),
	"min.f32":      floats(func(a, b, _ float32) float32 { return min(a, b) }),
	"max.f32":      floats(func(a, b, _ float32) float32 { return max(a, b) }),
	"max.s32":      func(v *[5]uint64) uint64 { return uint64(max(int32(v[0]), int32(v[1]))) },
	"sin.f32":      single(math.Sin),

	"and": func(v *[5]uint64) uint64 { return v[0] & v[1] },
	"or":  func(v *[5]uint64) uint64 { return v[0] | v[1] },
	"not": func(v *[5]uint64) uint64 { return ^v[0] },
	"shl": func(v *[5]uint64) uint64 { return v[0] << min(v[1], 64) },
	"shr": right, "shr.s32": func(v *[5]uint64) uint64 { return uint64(int32(v[0]) >> min(v[1], 31)) },
	// The operands are the new bits, the other bits, the position and the number of the new bits.
	"bfi": func(v *[5]uint64) uint64 {
		mask := (uint64(1)<<v[3] - 1) << v[2]
		return v[1]&^mask | v[0]<<v[2]&mask
	},
	"selp": func(v *[5]uint64) uint64 {
		if v[2] != 0 {
			return v[0]
		}
		return v[1]
	},

	"setp.eq.f32": compareFloats(func(a, b float32) bool { return a == b }),
	"setp.lt.f32": compareFloats(func(a, b float32) bool { return a < b }),
	"setp.gt.f32": compareFloats(func(a, b float32) bool { return a > b }),
	"setp.eq.s32": compareIntegers(func(a, b int32) bool { return a == b }),
	"setp.ne.s32": compareIntegers(func(a, b int32) bool { return a != b }),
	"setp.lt.s32": compareIntegers(func(a, b int32) bool { return a < b }),
	"setp.ge.s32": compareIntegers(func(a, b int32) bool { return a >= b }),

	"cvt.rn.f32.s32.":  func(v *[5]uint64) uint64 { return uint64(math.Float32bits(float32(int32(v[0])))) },
	"cvt.rn.f32.u32.":  func(v *[5]uint64) uint64 { return uint64(math.Float32bits(float32(uint32(v[0])))) },
	"cvt.rn.f32.u16.":  func(v *[5]uint64) uint64 { return uint64(math.Float32bits(float32(uint16(v[0])))) },
	"cvt.rzi.u16.f32.": func(v *[5]uint64) uint64 { return uint64(min(max(float(v[0]), 0), math.MaxUint16)) },
	"cvt.rni.f32.f32.": single(math.RoundToEven),
	"cvt.rmi.f32.f32.": single(math.Floor),
	"cvt.sat.f32.f32.": floats(func(a, _, _ float32) float32 { return min(max(a, 0), 1) }),
}

// fma returns a*b+c with one rounding.
//
// Parameters:
//   - a, b, c: the numbers.
func fma(a, b, c float32) float32 {
	// The product is exact. The sum with an odd last bit prevents a second rounding with a different result.
	product := float64(float64(a) * float64(b))
	sum := product + float64(c)
	part := sum - product
	lost := float64(product-float64(sum-part)) + float64(float64(c)-part)
	if word := math.Float64bits(sum); lost != 0 && bits.TrailingZeros64(word) != 0 {
		if (lost > 0) == (sum > 0) {
			word++
		} else {
			word--
		}
		sum = math.Float64frombits(word)
	}
	return float32(sum)
}
