// Filter of the SID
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

// Ported to Go from Filter.cpp, Filter.h, Filter6581.cpp, Filter8580.cpp, Integrator6581.cpp, Integrator8580.cpp and
// ExternalFilter.h in libresidfp 1.1.0.

package residfp

import "math"

// The outputs of the filter in the register for the volume.
const (
	outputLow = 1 << (iota + 4)
	outputBand
	outputHigh
	outputNoVoice3 // The third voice goes only to the filter.
)

const (
	inputExternal = 3 // The number of the input for an external signal.
	fourthsVolume = 15
)

// integrators are the two integrators of the filter. They are different in the two versions of the chip.
type integrators interface {
	// setCutoff sets the cutoff frequency with a value from 0 to 2047.
	setCutoff(value int)
	// clock advances the integrators by one cycle. It gets the voltage of the high-pass output and returns the voltages of
	// the band-pass output and the low-pass output.
	clock(high int32) (band, low int32)
	// gain applies the gain between the filter and the mixer.
	gain(sum int32) int32
}

// filter mixes the voices. It has two integrators and an amplifier in a loop, which gives a low-pass output, a band-pass
// output and a high-pass output. All voltages are steps of the tables.
type filter struct {
	integrators
	model           *chipModel
	high, band, low int32
	external        int32 // The voltage at the input for an external signal.
	noise           uint32

	cutoff      int
	inputs      uint8 // The inputs that go through the filter.
	outputs     uint8 // The outputs of the filter that go to the mixer.
	isVoice3Off bool

	mixer, summer     []uint16
	volume, resonance *levelTable
}

// newFilter creates a filter.
//
// Parameters:
//   - m: the tables of the version of the chip.
func newFilter(m *chipModel) *filter {
	f := &filter{model: m, integrators: m.new(m)}
	f.external = int32(m.level(m.voiceBase[0], 0.5))
	return f
}

// clock advances the filter by one cycle and returns the voltage at the output.
//
// Parameters:
//   - voices: the voices.
func (f *filter) clock(voices *[voiceCount]voice) uint16 {
	var filtered, mixed int32
	for i := range voices {
		v := &voices[i]
		wave := v.waveform.value()
		voltage := int32(0)
		if i != 2 || !f.isVoice3Off {
			f.noise = (f.noise + 1) % noiseLength
			m, level := f.model, v.envelope.level
			signal := float64(float32(m.waveform[wave&fullScale] * m.envelope[level]))
			voltage = int32(m.level(float64(signal*m.voiceRange)+m.voiceBase[level], dither[f.noise]))
		}
		if f.inputs>>i&1 != 0 {
			filtered += voltage
		} else {
			mixed += voltage
		}
	}
	if f.inputs>>inputExternal&1 != 0 {
		filtered += f.external
	} else {
		mixed += f.external
	}
	f.high = lookUp(f.summer, int32(f.resonance[uint16(f.band)])+f.low+filtered)
	f.band, f.low = f.integrators.clock(f.high)
	sum := int32(0)
	if f.outputs&outputLow != 0 {
		sum += f.low
	}
	if f.outputs&outputBand != 0 {
		sum += f.band
	}
	if f.outputs&outputHigh != 0 {
		sum += f.high
	}
	return f.volume[uint16(lookUp(f.mixer, mixed+f.gain(sum)))]
}

// lookUp returns a value of a table. A position out of the table gives the nearest value.
//
// Parameters:
//   - table: the table.
//   - position: the position in the table.
func lookUp(table []uint16, position int32) int32 {
	if uint(position) >= uint(len(table)) {
		if position < 0 {
			return int32(table[0])
		}
		return int32(table[len(table)-1])
	}
	return int32(table[position])
}

// setCutoff sets the cutoff frequency.
//
// Parameters:
//   - value: a value from 0 to 2047.
func (f *filter) setCutoff(value int) {
	f.cutoff = value
	f.integrators.setCutoff(value)
}

// setResonance sets the register for the resonance and the inputs.
//
// Parameters:
//   - value: the value of the register.
func (f *filter) setResonance(value uint8) {
	f.resonance, f.inputs = f.model.resonance[value>>4], value&15
	f.selectTables()
}

// setVolume sets the register for the volume and the outputs.
//
// Parameters:
//   - value: the value of the register.
func (f *filter) setVolume(value uint8) {
	f.volume, f.outputs = f.model.volume[value&fourthsVolume], value
	f.selectTables()
}

// selectTables gets the tables for the number of inputs at the amplifier of the filter and at the mixer.
func (f *filter) selectTables() {
	f.isVoice3Off = f.outputs&outputNoVoice3 != 0 && f.inputs>>2&1 == 0
	filtered, mixed := 0, 0
	for i := range inputExternal + 1 {
		if f.inputs>>i&1 != 0 {
			filtered++
		} else if i != 2 || !f.isVoice3Off {
			mixed++
		}
	}
	for _, output := range [...]uint8{outputLow, outputBand, outputHigh} {
		if f.outputs&output != 0 {
			mixed++
		}
	}
	f.summer, f.mixer = f.model.summer[filtered], f.model.mixer[mixed]
}

// reset sets the registers to 0.
func (f *filter) reset() {
	f.setCutoff(0)
	f.volume, f.outputs = f.model.volume[0], 0
	f.setResonance(0)
}

// integrator is an amplifier with a capacitor from its output to its input.
type integrator struct {
	input  int32 // The voltage at the input of the amplifier.
	charge int32 // The voltage of the capacitor.
}

// startLevel is the start value of the voltages of an integrator.
const startLevel = 16384

// add adds a current to the charge and returns the output voltage.
//
// Parameters:
//   - current: the current.
//   - reverse: the input voltage of the amplifier for each voltage of the capacitor.
func (i *integrator) add(current int32, reverse *levelTable) int32 {
	i.charge += current
	i.input = int32(reverse[uint16(i.charge>>15-math.MinInt16)])
	return i.input - i.charge>>14
}

// integrators6581 are the integrators of the MOS6581. A transistor sets the current from the voltage of the converter for the
// cutoff frequency. A second transistor in parallel, which is long and narrow, gives the lowest frequency.
type integrators6581 struct {
	first, second     integrator
	model             *chipModel
	supply            int32 // The supply voltage without the threshold voltage.
	base              int32 // The threshold voltage and the lowest voltage of the tables.
	parallel          int32 // The factor for the current through the long transistor.
	squaredDifference uint32
}

// newIntegrators6581 creates the integrators of the MOS6581.
//
// Parameters:
//   - m: the tables.
func newIntegrators6581(m *chipModel) integrators {
	start := integrator{startLevel, startLevel}
	return &integrators6581{
		first: start, second: start, model: m, supply: int32(m.level(m.supply, 0.5)),
		base:     int32(m.level(m.threshold, 0.5)) + int32(float64(m.scale*m.lowest)+0.5),
		parallel: int32(m.currentFactor(13, 1.0/115)),
	}
}

func (n *integrators6581) setCutoff(value int) {
	difference := uint32(n.supply - int32(n.model.cutoff[value]))
	n.squaredDifference = difference * difference >> 1
}

func (n *integrators6581) clock(high int32) (band, low int32) {
	band = n.solve(&n.first, high)
	return band, n.solve(&n.second, band)
}

// solve advances an integrator by one cycle and returns its output voltage.
//
// Parameters:
//   - i: the integrator.
//   - input: the voltage at the input.
func (n *integrators6581) solve(i *integrator, input int32) int32 {
	source, drain := uint32(n.supply-i.input), uint32(n.supply-input)
	source *= source
	drain *= drain
	current := n.parallel * (int32(source-drain) >> 15)
	gate := int32(n.model.gate[(n.squaredDifference+drain>>1)>>16]) - n.base - math.MinInt16
	forward, reverse := uint32(n.model.current[uint16(gate-i.input)]), uint32(n.model.current[uint16(gate-input)])
	current += int32(forward<<15 - reverse<<15)
	return i.add(current, &n.model.reverse)
}

func (n *integrators6581) gain(sum int32) int32 {
	const (
		unit   = 1 << 12
		factor = 3809 // This is 0.93.
	)
	return (sum*factor + math.MaxInt16*(unit-factor)) >> 12
}

// integrators8580 are the integrators of the CSG8580. A set of transistors, with one for each bit of the cutoff frequency, sets
// the current.
type integrators8580 struct {
	first, second integrator
	model         *chipModel
	gate          int32 // The voltage at the gates without the threshold voltage.
	factor        int32 // The factor for the current through the transistors.
}

// newIntegrators8580 creates the integrators of the CSG8580.
//
// Parameters:
//   - m: the tables.
func newIntegrators8580(m *chipModel) integrators {
	const gateRatio = 1.8 - 0.5*3/5 // The voltage at the gates, in units of the reference voltage.
	start := integrator{startLevel, startLevel}
	return &integrators8580{
		first: start, second: start, model: m, gate: int32(m.level(float64(reference8580*gateRatio)-m.threshold, 0.5)),
	}
}

func (n *integrators8580) setCutoff(value int) {
	const smallest = 0.00615 // The size of the transistor for the lowest bit.
	size, sum := smallest, 0.0
	if value == 0 {
		sum = smallest / 2
	}
	for ; value != 0; value >>= 1 {
		if value&1 != 0 {
			sum += size
		}
		size *= 2
	}
	n.factor = int32(n.model.currentFactor(17, sum))
}

func (n *integrators8580) clock(high int32) (band, low int32) {
	band = n.solve(&n.first, high)
	return band, n.solve(&n.second, band)
}

// solve advances an integrator by one cycle and returns its output voltage.
//
// Parameters:
//   - i: the integrator.
//   - input: the voltage at the input.
func (n *integrators8580) solve(i *integrator, input int32) int32 {
	source, drain := uint32(n.gate-i.input), uint32(max(n.gate-input, 0))
	return i.add(n.factor*(int32(source*source-drain*drain)>>15)>>4, &n.model.reverse)
}

func (n *integrators8580) gain(sum int32) int32 { return sum }

// externalFilter is the circuit between the SID and the audio output of the computer. It has a low-pass filter for 16 kHz and
// a high-pass filter for 1.6 Hz.
type externalFilter struct {
	low, high             int32
	lowFactor, highFactor int32
}

// newExternalFilter creates the filter.
//
// Parameters:
//   - rate: the number of cycles in a second.
func newExternalFilter(rate float64) externalFilter {
	const resistor, smallCapacitor, largeCapacitor = 10e3, 1000e-12, 10e-6
	period := 1 / rate
	return externalFilter{
		lowFactor:  int32(float64(period/(period+resistor*smallCapacitor)*(1<<7)) + 0.5),
		highFactor: int32(float64(period/(period+resistor*largeCapacitor)*(1<<17)) + 0.5),
	}
}

// clock advances the filter by one cycle and returns the output.
//
// Parameters:
//   - input: the output of the SID.
func (e *externalFilter) clock(input int32) int32 {
	low, high := e.lowFactor*(input<<11-e.low)>>7, e.highFactor*(e.low-e.high)>>17
	e.low += low
	e.high += high
	return (e.low - e.high) >> 11
}
