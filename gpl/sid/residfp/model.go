// Tables of the filter in the SID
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

// Ported to Go from FilterModelConfig.cpp, FilterModelConfig6581.cpp and FilterModelConfig8580.cpp in libresidfp 1.1.0.

package residfp

import (
	"github.com/avsuite-go/ffmpeg/internal/libm"
	"math"
	"sync"
)

// Model is a version of the SID.
type Model uint8

const (
	MOS6581 Model = iota // The first version. Its filter is different in each chip.
	CSG8580              // The second version, with a lower supply voltage.
)

const (
	levels        = 1 << 16 // The number of steps for a voltage.
	thermal       = 1.380649e-23 * (27 + 273.15) / 1.602176634e-19
	summerInputs  = 5 // The number of tables for the inputs of the filter: 2 to 6 inputs.
	mixerInputs   = 8 // The number of tables for the inputs of the output amplifier: 0 to 7 inputs.
	cutoffBits    = 11
	envelopeBits  = 8
	waveformBits  = 12
	waveformsZero = 0x7ff // The value of a waveform that gives the voltage 0.
)

// levelTable has a voltage for each voltage.
type levelTable [levels]uint16

// chipModel has the parameters and the tables of a version of the chip.
type chipModel struct {
	is6581   bool
	fading   fading
	pulldown [5]*waveTable
	envelope [1 << envelopeBits]float32 // The output of the converter for the envelope.
	waveform [waveSize]float32          // The output of the converter for the waveform.

	voiceRange float64                    // The voltage of a voice.
	voiceBase  [1 << envelopeBits]float64 // The voltage of a voice with the waveform 0, for each level of the envelope.

	supply          float64 // The supply voltage without the threshold voltage of a transistor.
	threshold       float64
	lowest, highest float64 // The range of the voltages in the tables.
	scale           float64 // The number of steps for one volt.
	conductance     float64 // The factor for the current through a transistor with the size 1.

	summer    [summerInputs][]uint16
	mixer     [mixerInputs][]uint16
	volume    [16]*levelTable
	resonance [16]*levelTable
	reverse   levelTable // The input voltage of an amplifier with a capacitor, for the voltage of the capacitor.

	// These are the tables for the transistors that set the frequency in the MOS6581.
	gate    levelTable // The voltage at the gate.
	current levelTable // The current.
	cutoff  [1 << cutoffBits]uint16

	new func(m *chipModel) integrators
}

// circuit has the measured parameters of the filter.
type circuit struct {
	amplifier                                                  []point // The output voltage of an amplifier for its input voltage.
	voiceRange, capacitor, supply, threshold, transconductance float64
	mixerRatio, volumeRatio                                    float64
	resonance                                                  func(value int) float64 // The ratio of the resistors.
}

var (
	circuit6581 = circuit{
		amplifier: []point{
			{0.81, 10.31}, {2.40, 10.31}, {2.60, 10.30}, {2.70, 10.29}, {2.80, 10.26}, {2.90, 10.17}, {3.00, 10.04}, {3.10, 9.83},
			{3.20, 9.58}, {3.30, 9.32}, {3.50, 8.69}, {3.70, 8.00}, {4.00, 6.89}, {4.40, 5.21}, {4.54, 4.54}, {4.60, 4.19},
			{4.80, 3.00}, {4.90, 2.30}, {4.95, 2.03}, {5.00, 1.88}, {5.05, 1.77}, {5.10, 1.69}, {5.20, 1.58}, {5.40, 1.44},
			{5.60, 1.33}, {5.80, 1.26}, {6.00, 1.21}, {6.40, 1.12}, {7.00, 1.02}, {7.50, 0.97}, {8.50, 0.89}, {10.00, 0.81},
			{10.31, 0.81},
		},
		voiceRange: 1.5, capacitor: 470e-12, supply: 12 * skew6581, threshold: 1.31, transconductance: 20e-6,
		mixerRatio: 8. / 6, volumeRatio: 12,
		resonance: func(value int) float64 { return float64(15-value) / 8 },
	}
	circuit8580 = circuit{
		amplifier: []point{
			{1.30, 8.91}, {4.76, 8.91}, {4.77, 8.90}, {4.78, 8.88}, {4.785, 8.86}, {4.79, 8.80}, {4.795, 8.60}, {4.80, 8.25},
			{4.805, 7.50}, {4.81, 6.10}, {4.815, 4.05}, {4.82, 2.27}, {4.825, 1.65}, {4.83, 1.55}, {4.84, 1.47}, {4.85, 1.43},
			{4.87, 1.37}, {4.90, 1.34}, {5.00, 1.30}, {5.10, 1.30}, {8.91, 1.30},
		},
		voiceRange: 0.24, capacitor: 22e-9, supply: 9 * skew8580, threshold: 0.80, transconductance: 100e-6,
		mixerRatio: 8. / 5, volumeRatio: 16,
		resonance: func(value int) float64 {
			// The lowest two bits put a resistor in parallel with the feedback. The other bits select the input resistor.
			feedback := [4]float64{1.4, 1.4 * 15.3 / (1.4 + 15.3), 1.4 * 7.3 / (1.4 + 7.3), 1.4 * 4.7 / (1.4 + 4.7)}
			return feedback[value&3] / [4]float64{1, 1.4, 2, 2.8}[value>>2]
		},
	}
)

const (
	skew6581 = 1.015 // The supply voltages are a small quantity higher than the nominal voltages.
	skew8580 = 1.01

	reference8580 = 4.75 * skew8580 // The voltage of a voice without a signal.
)

// models calculates the tables of each version one time, because this takes some tenths of a second.
var models = map[Model]func() *chipModel{
	MOS6581: sync.OnceValue(new6581),
	CSG8580: sync.OnceValue(new8580),
}

// tasks starts functions at the same time and waits for their ends.
type tasks struct{ sync.WaitGroup }

// newModel calculates the tables that the two versions have.
//
// Parameters:
//   - model: the version.
//   - c: the parameters of the filter.
//   - work: gets the functions that calculate the large tables.
func newModel(model Model, c *circuit, work *tasks) *chipModel {
	m := &chipModel{
		is6581: model == MOS6581, fading: fading8580, voiceRange: c.voiceRange,
		supply: c.supply - c.threshold, threshold: c.threshold, lowest: c.amplifier[0].x,
	}
	if m.is6581 {
		m.fading = fading6581
	}
	m.highest = max(m.supply, c.amplifier[0].y)
	m.scale = 1 / (m.highest - m.lowest) * (levels - 1)
	m.conductance = (m.highest - m.lowest) * (c.transconductance / 2 * 1e-6 / c.capacitor)

	for i, parameters := range combinations[model] {
		m.pulldown[i] = parameters.table()
	}
	converter := newConverter(envelopeBits, model)
	for i := range m.envelope {
		m.envelope[i] = float32(converter.output(i))
	}
	converter = newConverter(waveformBits, model)
	wave := func(i int) float64 {
		if m.is6581 {
			return saturate(converter.output(i))
		}
		return converter.output(i)
	}
	zero := wave(waveformsZero)
	for i := range m.waveform {
		m.waveform[i] = float32(wave(i) - zero)
	}

	// The voltage of a capacitor is the difference between the output and the input of its amplifier.
	scaled := make([]point, len(c.amplifier))
	for i, p := range c.amplifier {
		scaled[i] = point{float64(m.scale*(p.x-p.y)/2) + levels/2, m.scale * (p.x - m.lowest)}
	}
	reverse := newSpline(scaled)
	for i := range m.reverse {
		value, _ := reverse.evaluate(float64(i))
		m.reverse[i] = uint16(max(value, 0) + 0.5)
	}

	curve := newSpline(c.amplifier)
	// amplify starts the calculation of a table for an amplifier. The input voltage is the mean of the input signals.
	amplify := func(table []uint16, offset, inputs int, ratio float64) {
		work.Go(func() {
			a := amplifier{curve: curve, supply: m.supply, lowest: m.lowest, limit: m.highest, x: m.lowest}
			step := 1 / m.scale
			for i := range table {
				input := m.lowest + float64(float64(i)*step*(1/float64(inputs)))
				table[i] = m.level(a.solve(ratio, input), dither[(offset+i+1)%noiseLength])
			}
		})
	}
	for i := range m.summer {
		inputs := i + 2
		m.summer[i] = make([]uint16, inputs*levels)
		amplify(m.summer[i], 0, inputs, float64(inputs))
	}
	// The original program has the tables for the mixer in sequence. When all signals go to the filter and no output of the filter
	// is on, it reads after the end of the table for 0 inputs, because of the offset in the gain of the MOS6581. Thus each table
	// here also continues in the next table.
	all := make([]uint16, 1+mixerInputs*(mixerInputs-1)/2*levels)
	m.mixer[0] = all
	amplify(all[:1], 0, 1, 0)
	for inputs, start := 1, 1; inputs < mixerInputs; inputs++ {
		m.mixer[inputs] = all[start:]
		amplify(all[start:][:inputs*levels], start, inputs, float64(inputs)*c.mixerRatio)
		start += inputs * levels
	}
	for i := range m.volume {
		m.volume[i], m.resonance[i] = new(levelTable), new(levelTable)
		amplify(m.volume[i][:], 0, 1, float64(i)/c.volumeRatio)
		amplify(m.resonance[i][:], 0, 1, c.resonance(i))
	}
	return m
}

// level converts a voltage to a step of the tables.
//
// Parameters:
//   - voltage: the voltage.
//   - noise: a value from 0 to 1 that the function adds before it removes the fraction.
func (m *chipModel) level(voltage, noise float64) uint16 {
	return uint16(int32(float64(m.scale*(voltage-m.lowest)) + noise))
}

// currentFactor returns the factor for the current through a transistor.
//
// Parameters:
//   - bits: the number of bits for the fraction.
//   - size: the ratio of the width and the length of the transistor.
func (m *chipModel) currentFactor(bits int, size float64) uint16 {
	return uint16(float64(float64(int(1)<<bits)*m.conductance*size) + 0.5)
}

// new6581 calculates the tables of the MOS6581.
func new6581() *chipModel {
	const (
		transistorSize = 9.0
		cutoffZero     = 7.15 // The voltage of the converter for the cutoff frequency at the value 0.
		cutoffRange    = 2.63
	)
	var work tasks
	m := newModel(MOS6581, &circuit6581, &work)
	m.new = newIntegrators6581
	converter := newConverter(envelopeBits, MOS6581)
	for i := range m.voiceBase {
		m.voiceBase[i] = 5*skew6581 + float64(0.2143*converter.output(i))
	}
	converter = newConverter(cutoffBits, MOS6581)
	for i := range m.cutoff {
		m.cutoff[i] = m.level(cutoffZero+float64(converter.output(i)*cutoffRange), 0.5)
	}
	supply := m.scale * (m.supply - m.lowest)
	work.Go(func() {
		for i := range m.gate {
			m.gate[i] = uint16(supply - math.Sqrt(float64(i<<16)) + 0.5)
		}
	})
	work.Go(func() {
		// This is the model of Enz, Krummenacher and Vittoz for the current through a transistor near its threshold.
		factor := 1 / (m.highest - m.lowest) * math.MaxInt16 * 1e-6 / circuit6581.capacitor * (2 * thermal * thermal * transistorSize)
		for i := range m.current {
			term := math.Log1p(libm.QuickExp(float64(i+math.MinInt16) * (1 / (m.scale * 2 * thermal))))
			m.current[i] = uint16(float64(factor*term*term*circuit6581.transconductance) + 0.5)
		}
	})
	work.Wait()
	return m
}

// new8580 calculates the tables of the CSG8580.
func new8580() *chipModel {
	var work tasks
	m := newModel(CSG8580, &circuit8580, &work)
	m.new = newIntegrators8580
	for i := range m.voiceBase {
		m.voiceBase[i] = reference8580
	}
	work.Wait()
	return m
}
