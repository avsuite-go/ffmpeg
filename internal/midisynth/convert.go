// Conversions between the units of SoundFont files
//
// Copyright (C) 2003 Peter Hanappe and others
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

// Ported to Go from src/utils/fluid_conv.c and src/gentables in FluidSynth 2.6.4.

package midisynth

import (
	"math"
	"sync"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	centsInOctave   = 1200
	attenuationSize = 1441 // The number of attenuations in centibels that are not silent.
	curveSize       = 128
	panSize         = 1002
	peakAttenuation = 960    // Centibels.
	noTime          = -32768 // Timecents. This value and the values below it are 0 seconds.
	lowestFilter    = 1500   // Absolute cents.
	highestFilter   = 13500
)

// These tables contain the results of functions that the synthesizer uses frequently.
var (
	hertz    [centsInOctave]float64   // The frequencies of the lowest octave, for each cent.
	gains    [attenuationSize]float64 // The gain for each centibel of attenuation.
	concave  [curveSize]float64
	convex   [curveSize]float64
	panGains [panSize]float64
	cubic    [256][4]float64 // The coefficients of the interpolation for each position between two samples.

	lowestCutoff float64 // The minimum of the cutoff frequency with the modulation, in absolute cents.
)

// prepareTables calculates the tables at the first call.
var prepareTables = sync.OnceFunc(func() {
	for i := range hertz {
		hertz[i] = 6.875 * libm.Pow(2, float64(i)/centsInOctave)
	}
	lowestCutoff = hertzToCents(5)
	for i := range gains {
		gains[i] = libm.Pow(10, float64(i)/-200)
	}
	const last, scale = curveSize - 1, -200. * 2 / peakAttenuation
	concave[last], convex[last] = 1, 1
	for i := 1; i < last; i++ {
		concave[i] = scale * libm.Log(float64(last-i)/last) / math.Ln10
		convex[i] = 1 - scale*libm.Log(float64(i)/last)/math.Ln10
	}
	for i := range panGains {
		panGains[i] = libm.Sin(float64(i) * (math.Pi / 2 / (panSize - 1)))
	}
	for i := range cubic {
		x := float64(float64(i) / float64(len(cubic)))
		cubic[i] = [4]float64{
			x * (-0.5 + float64(x*(1-float64(0.5*x)))),
			1 + float64(x*x*(float64(1.5*x)-2.5)),
			x * (0.5 + float64(x*(2-float64(1.5*x)))),
			0.5 * x * x * (x - 1),
		}
	}
})

// centsToHertz returns a frequency.
//
// Parameters:
//   - cents: the pitch in absolute cents. The function limits it to a range of 64 octaves.
func centsToHertz(cents float64) float64 {
	const most = 32*centsInOctave - 300 - 1
	position := int(min(max(cents, -most), most)) + 300
	octave := position / centsInOctave
	rest := position % centsInOctave
	if rest < 0 {
		rest += centsInOctave
		octave--
	}
	if octave >= 0 {
		return float64(uint32(1)<<octave) * hertz[rest]
	}
	// The original uses only 5 bits of the octave. Thus octave -32 is the same as octave 0.
	return hertz[rest] / float64(uint32(1)<<(-octave&31))
}

// hertzToCents returns a pitch in absolute cents.
//
// Parameters:
//   - frequency: the frequency.
func hertzToCents(frequency float64) float64 {
	return 6900 + float64((centsInOctave/math.Ln2)*libm.Log(frequency/440))
}

// gain returns the gain for an attenuation.
//
// Parameters:
//   - attenuation: the attenuation in centibels. It can be negative.
func gain(attenuation float64) float64 {
	switch {
	case attenuation < 0:
		return libm.FastPow(10, attenuation/-200)
	case attenuation >= attenuationSize:
		return 0
	}
	return gains[int(attenuation)]
}

// seconds changes a time from timecents to seconds.
//
// Parameters:
//   - time: the time in timecents. The function limits it to -12000 at the lower end.
//   - most: the maximum.
func seconds(time, most float64) float64 {
	if time <= noTime {
		return 0
	}
	return libm.Pow(2, min(max(time, -12000), most)/centsInOctave)
}

// panGain returns the gain of the right side.
//
// Parameters:
//   - pan: the position from -500 for left to 500 for right.
func panGain(pan float64) float64 {
	switch {
	case pan <= -500:
		return 0
	case pan >= 500:
		return 1
	}
	return panGains[int(pan)+500]
}

// balanceGain returns the gain of the right side.
//
// Parameters:
//   - balance: the attenuation in centibels. If it is more than 0, it changes only the left side.
func balanceGain(balance float64) float64 {
	if balance >= 0 {
		return 1
	}
	return gain(-balance)
}

// interpolate returns a value of a curve.
//
// Parameters:
//   - curve: the curve.
//   - x: the position in the curve.
func interpolate(curve *[curveSize]float64, x float64) float64 {
	i := int(x)
	switch {
	case x < 0:
		return 0
	case i >= curveSize-1:
		return curve[curveSize-1]
	}
	return curve[i] + float64((curve[i+1]-curve[i])*(float64(x)-float64(i)))
}
