// Waveform generators of the SID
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

// Ported to Go from WaveformGenerator.cpp, WaveformGenerator.h and WaveformCalculator.cpp in libresidfp 1.1.0.

package residfp

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/libm"
)

const (
	waveSize  = 1 << 12 // The number of values of a waveform.
	fullScale = waveSize - 1
	phaseMask = 1<<24 - 1
	phaseTop  = 1 << 23 // The highest bit of the phase.
	shiftMask = 1<<23 - 1
)

// The bits of the register for the waveform.
const (
	waveTriangle = 1 << iota
	waveSaw
	wavePulse
	waveNoise
)

// noiseBits has the bits of the shift register that give the noise, from the highest bit of the output to the lowest.
var noiseBits = [8]uint{2, 4, 8, 11, 13, 17, 20, 22}

// keptBits has the bits of the shift register that do not go to the output.
var keptBits = func() uint32 {
	mask := ^uint32(0)
	for _, bit := range noiseBits {
		mask &^= 1 << bit
	}
	return mask
}()

// fading has the numbers of cycles in which a value without a source goes away.
type fading struct{ outputStart, outputStep, registerStart, registerStep int32 }

var (
	fading6581 = fading{54000, 1400, 50000, 15000}
	fading8580 = fading{800000, 50000, 986000, 314300}
)

// waveTable has the output of a waveform or of a combination of waveforms.
type waveTable [waveSize]uint16

// waveTables has the tables for the lowest two bits of the waveform register: no waveform, triangle, saw, and the two together.
var waveTables = func() (tables [4]waveTable) {
	for i := range uint16(waveSize) {
		triangle := i
		if i&0x800 != 0 {
			triangle = ^i & fullScale
		}
		tables[0][i], tables[waveTriangle][i], tables[waveSaw][i], tables[3][i] = fullScale, triangle<<1, i, i&(i<<1)
	}
	return tables
}()

// combination has the parameters of a combination of waveforms. The outputs of the waveforms have a connection, thus a bit
// with the value 0 pulls the bits near it to 0. The parameters come from an approximation to samples of real chips.
type combination struct {
	weight                              func(distance float32, i int) float32
	threshold, topBit, pulse, low, high float32
}

// exponential, linear and quadratic give the effect of a bit on a different bit.
//
// Parameters:
//   - distance: the parameter of the curve.
//   - i: the number of bits between the two bits.
func exponential(distance float32, i int) float32 {
	return float32(libm.Pow(float64(distance), float64(-i)))
}
func linear(distance float32, i int) float32    { return 1 / (1 + float32(float32(i)*distance)) }
func quadratic(distance float32, i int) float32 { return 1 / (1 + float32(float32(i*i)*distance)) }

// combinations has the parameters for: triangle and saw, triangle and pulse, saw and pulse, the three together, and pulse
// and noise.
var combinations = map[Model][5]combination{
	MOS6581: {
		{exponential, 0.877322257, 1.11349654, 0, 2.14537621, 9.08618164},
		{linear, 0.941692829, 1, 1.80072665, 0.033124879, 0.232303441},
		{linear, 1.66494179, 1.03760982, 5.62705326, 0.291590303, 0.283631504},
		{linear, 1.09762526, 0.975265801, 1.52196741, 0.151528224, 0.841949463},
		{exponential, 0.96, 1, 2.5, 1.1, 1.2},
	},
	CSG8580: {
		{exponential, 0.853578329, 1.09615636, 0, 1.8819375, 6.80794907},
		{exponential, 0.929835618, 1, 1.12836814, 1.10453653, 1.48065746},
		{quadratic, 0.911938608, 0.996440411, 1.2278074, 0.000117214302, 0.18948476},
		{exponential, 0.938004673, 1.04827631, 1.21178246, 0.915959001, 1.42698038},
		{exponential, 0.95, 1, 1.15, 1, 1.45},
	},
}

// table calculates the output for each value of the waveforms.
func (c *combination) table() *waveTable {
	const bits = 12
	var weights [2*bits + 1]float32
	weights[bits] = 1
	for i := 1; i <= bits; i++ {
		weights[bits-i], weights[bits+i] = c.weight(c.low, i), c.weight(c.high, i)
	}
	table := new(waveTable)
	for value := range table {
		var level [bits]float32
		for i := range level {
			level[i] = float32(value >> i & 1)
		}
		level[bits-1] *= c.topBit
		for bit := range level {
			if level[bit] <= 0 {
				continue
			}
			var pull, sum float32
			for other := range level {
				if other != bit {
					weight := weights[bit-other+bits]
					pull += float32((1 - level[other]) * weight)
					sum += weight
				}
			}
			if 1-float32((pull-c.pulse)/sum) > c.threshold {
				table[value] |= 1 << bit
			}
		}
	}
	return table
}

// waveform is a waveform generator. A counter with 24 bits gives the phase of the triangle, the saw and the pulse. A shift
// register with 23 bits gives the noise.
type waveform struct {
	previous, next *waveform // The voices that this voice gets the ring modulation from and gives the synchronization to.
	model          *chipModel
	table          *waveTable // The waveform.
	pulldown       *waveTable // The effect of a combination of waveforms, or nil.

	phase, frequency uint32
	pulseWidth       uint32
	ringMask         uint32 // The bit of the phase that the ring modulation changes.
	output           uint32
	readable         uint32 // The value of the register OSC3.
	delayed          uint32 // The last value of the triangle and the saw, for the register OSC3 of the CSG8580.

	shiftRegister, shiftLatch uint32
	noise                     uint32 // The output of the shift register.
	noNoise, noPulse          uint32 // All bits are 1 when the waveform is off.
	noiseMask                 uint32 // This is noNoise or noise.
	pulse                     uint32
	shiftDelay                int32 // The number of cycles before the shift register gets its next bit.
	registerTime, outputTime  int32 // The number of cycles before a value without a source changes.

	control         uint8 // The waveforms that are on.
	isTest          bool
	isSynchronized  bool
	isRising        bool // The highest bit of the phase changed from 0 to 1.
	hasInjectedOnes bool // The shift register gets a bit with the value 1 because of the test bit or a reset.
}

// setModel sets the version of the chip.
//
// Parameters:
//   - model: the tables of the version.
func (w *waveform) setModel(model *chipModel) {
	w.model, w.table = model, &waveTables[0]
	w.phase, w.delayed = 0x555555, 0x555
}

// clock advances the generator by one cycle.
func (w *waveform) clock() {
	if w.isTest {
		if w.registerTime != 0 {
			if w.registerTime--; w.registerTime == 0 {
				w.fadeRegister()
			}
		}
		w.hasInjectedOnes, w.pulse = true, fullScale
		return
	}
	old := w.phase
	w.phase = (old + w.frequency) & phaseMask
	rising := ^old & w.phase
	w.isRising = rising&phaseTop != 0
	switch {
	case rising&(1<<19) != 0:
		w.shiftDelay = 2 // The shift register gets the edge two cycles later.
	case w.shiftDelay != 0:
		if w.shiftDelay--; w.shiftDelay != 0 {
			w.hasInjectedOnes, w.shiftLatch = false, w.shiftRegister
		} else {
			w.shift(w.control, w.control)
		}
	}
}

// value calculates the output with 12 bits for the converter. It must be called one time for each cycle.
func (w *waveform) value() uint32 {
	if w.control != 0 {
		index := (w.phase ^ ^w.previous.phase&w.ringMask) >> 12 & fullScale
		wave, mask := uint32(w.table[index]), (w.noPulse|w.pulse)&w.noiseMask
		w.output = w.combine(wave & mask)
		w.readable = w.output
		if w.control&(waveTriangle|waveSaw) != 0 && !w.model.is6581 {
			// The register OSC3 gets these waveforms half a cycle later.
			w.readable = w.combine(w.delayed & mask)
			w.delayed = wave
		}
		if w.model.is6581 && w.control&waveSaw != 0 && w.output&0x800 == 0 {
			// The highest bit of the saw has a connection to the phase.
			w.isRising = false
			w.phase &^= phaseTop
		}
		if w.control > waveNoise {
			w.writeRegister()
		}
	} else if w.outputTime != 0 {
		if w.outputTime--; w.outputTime == 0 {
			w.fadeOutput()
		}
	}
	w.pulse = 0
	if w.phase>>12 >= w.pulseWidth {
		w.pulse = fullScale
	}
	return w.output
}

// combine applies the effect of a combination of waveforms.
//
// Parameters:
//   - value: the bits that are 1 in all waveforms.
func (w *waveform) combine(value uint32) uint32 {
	if w.pulldown == nil {
		return value
	}
	return uint32(w.pulldown[value&fullScale])
}

// synchronize sets the phase of the next voice to 0 if that voice has the synchronization on. A voice that gets a
// synchronization in the same cycle has no effect.
func (w *waveform) synchronize() {
	if w.isRising && w.next.isSynchronized && !(w.isSynchronized && w.previous.isRising) {
		w.next.phase = 0
	}
}

// spread puts the 8 bits of the output into their positions in the shift register.
//
// Parameters:
//   - output: the output with 12 bits.
func spread(output uint32) (register uint32) {
	for i, bit := range noiseBits {
		register |= output >> (11 - i) & 1 << bit
	}
	return register
}

// canWriteBack reports whether the output of a combination of waveforms changes the shift register when the register moves.
//
// Parameters:
//   - before, after: the waveforms before and after the change.
//   - is6581: the chip is a MOS6581.
func canWriteBack(before, after uint8, is6581 bool) bool {
	const pulseAndNoise = wavePulse | waveNoise
	switch {
	case before <= waveNoise || after < waveNoise, after == waveNoise && before != 0xf,
		before == pulseAndNoise || after == pulseAndNoise:
		return false
	case is6581 && (before&3 == waveTriangle && after&3 == waveSaw || before&3 == waveSaw && after&3 == waveTriangle):
		return false
	}
	return true
}

// shift moves the shift register by one bit.
//
// Parameters:
//   - before, after: the waveforms before and after the cycle.
func (w *waveform) shift(before, after uint8) {
	if canWriteBack(before, after, w.model.is6581) {
		w.shiftLatch = w.shiftRegister&keptBits | spread(w.output)
	}
	top := w.shiftLatch << 22
	if w.hasInjectedOnes {
		top |= 1 << 22
	}
	w.shiftRegister = w.shiftLatch>>1 | (top^w.shiftLatch<<17)&(1<<22)
	w.updateNoise()
}

// writeRegister sets bits of the shift register to 0. A combination of the noise with a different waveform does this.
func (w *waveform) writeRegister() {
	if w.shiftDelay != 1 && !w.isTest {
		w.shiftRegister &= keptBits | spread(w.output)
		w.noise &= w.output
	} else {
		w.noise = w.output
	}
	w.noiseMask = w.noNoise | w.noise
}

// updateNoise gets the noise from the shift register.
func (w *waveform) updateNoise() {
	w.noise = 0
	for i, bit := range noiseBits {
		w.noise |= w.shiftRegister >> bit & 1 << (11 - i)
	}
	w.noiseMask = w.noNoise | w.noise
}

// setControl sets the control register of the voice.
//
// Parameters:
//   - value: the value of the register.
func (w *waveform) setControl(value uint8) {
	before, wasTest := w.control, w.isTest
	w.control, w.isTest, w.isSynchronized = value>>4, value&8 != 0, value&2 != 0
	w.ringMask = 0
	if value&4 != 0 && w.control&waveSaw == 0 {
		w.ringMask = phaseTop
	}
	if w.control != before {
		w.selectTables()
		if w.control == 0 {
			w.outputTime = w.model.fading.outputStart
		}
	}
	if w.isTest && !wasTest {
		w.phase, w.shiftDelay, w.shiftLatch = 0, 0, w.shiftRegister
		w.registerTime = w.model.fading.registerStart
	} else if !w.isTest && wasTest {
		w.shift(before, w.control)
	}
}

// selectTables gets the tables and the masks for the present waveforms.
func (w *waveform) selectTables() {
	w.table, w.pulldown = &waveTables[w.control&3], nil
	switch w.control & 7 {
	case waveTriangle | waveSaw:
		w.pulldown = w.model.pulldown[0]
	case wavePulse:
		if w.control&waveNoise != 0 {
			w.pulldown = w.model.pulldown[4]
		}
	case wavePulse | waveTriangle, wavePulse | waveSaw, wavePulse | waveTriangle | waveSaw:
		w.pulldown = w.model.pulldown[w.control&3]
	}
	w.noNoise, w.noPulse = fullScale, fullScale
	if w.control&waveNoise != 0 {
		w.noNoise = 0
	}
	if w.control&wavePulse != 0 {
		w.noPulse = 0
	}
	w.noiseMask = w.noNoise | w.noise
}

// fadeOutput lets the output go to 0 when no waveform is on.
func (w *waveform) fadeOutput() {
	w.output &= w.output >> 1
	w.readable = w.output
	if w.output != 0 {
		w.outputTime = w.model.fading.outputStep
	}
}

// fadeRegister lets the bits of the shift register go to 1 while the test bit is on.
func (w *waveform) fadeRegister() {
	w.shiftRegister |= w.shiftRegister>>1 | 1<<22
	if w.shiftRegister != shiftMask {
		w.registerTime = w.model.fading.registerStep
	}
	w.shiftLatch = w.shiftRegister
	w.updateNoise()
}

// reset sets the registers to 0. It does not change the phase.
func (w *waveform) reset() {
	w.frequency, w.pulseWidth, w.control, w.ringMask = 0, 0, 0, 0
	w.isTest, w.isSynchronized, w.isRising = false, false, false
	w.output, w.readable, w.pulse = 0, 0, fullScale
	w.selectTables()
	w.shiftRegister, w.shiftLatch, w.hasInjectedOnes = shiftMask, shiftMask, true
	w.shift(0, 0)
	w.shiftDelay, w.registerTime, w.outputTime = 0, 0, 0
}

// cyclesToTop returns the number of cycles before the highest bit of the phase changes from 0 to 1.
func (w *waveform) cyclesToTop() int {
	if w.isTest || w.frequency == 0 {
		return math.MaxInt
	}
	return int((phaseTop-1-w.phase)&phaseMask/w.frequency) + 1
}
