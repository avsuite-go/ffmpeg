// AC-4 decoder
// Copyright (c) 2019 Paul B Mahol
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 3 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from libavcodec/ac4dec.c in librempeg, and changed to agree with the standard ETSI TS 103 190.

package ac4

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// noiseSlots makes slots with noise. The mean energy of each subband is one.
//
// Parameters:
//   - random: the random numbers.
//   - slots: the function writes the noise here.
//   - count: the number of subbands with noise.
func noiseSlots(random *rand.Rand, slots []slot, count int) {
	for t := range slots {
		for k := range count {
			slots[t].re[k] = float32(random.NormFloat64() * math.Sqrt2 / 2)
			slots[t].im[k] = float32(random.NormFloat64() * math.Sqrt2 / 2)
		}
	}
}

// energyOf returns the mean energy of a slot in a range of subbands.
//
// Parameters:
//   - slots: the slots.
//   - first, end: the range.
func energyOf(slots []slot, first, end int) (energy float64) {
	for t := range slots {
		s := &slots[t]
		for k := first; k < end; k++ {
			energy += float64(s.re[k])*float64(s.re[k]) + float64(s.im[k])*float64(s.im[k])
		}
	}
	return energy / float64(len(slots))
}

// newTestExtension makes the parameters for high frequencies with two envelopes.
//
// Parameters:
//   - tb: the test.
//   - level: the level of all bands.
//   - noise: the level of the noise.
func newTestExtension(tb testing.TB, level, noise float32) *extension {
	c := extensionConfig{isFine: true, interpolates: true, limits: true, flattens: true, noiseBands: 2}
	b, err := newExtensionBands(&c, 0, true)
	if err != nil {
		tb.Fatal(err)
	}
	e := &extension{
		extensionBands: b, config: c, borders: []int{0, 8, 16}, noiseBorders: []int{0, 8, 16}, pointer: noPointer,
		resolutions: [mostEnvelopes]uint8{1, 0},
	}
	for i := range e.levels {
		for band := range e.levels[i] {
			e.levels[i][band] = level
		}
	}
	for i := range e.noise {
		for band := range e.noise[i] {
			e.noise[i][band] = noise
		}
	}
	return e
}

// TestHighBand makes sure that the high frequencies have the energy that the parameters give.
func TestHighBand(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	const count, size, level = 32, 2, 1000
	input := make([]slot, pastSlots+count+aheadSlots)
	for _, test := range []struct {
		noise   float32
		hasTone bool
	}{{0, false}, {1, false}, {0.25, true}} {
		e := newTestExtension(t, level, test.noise)
		for band := range e.hasTone {
			e.hasTone[band] = test.hasTone
		}
		noiseSlots(random, input, e.start)
		var h highBand
		var output [mostSlots + aheadSlots]slot
		h.extend(output[:], input, e, size)
		for i := range 2 {
			slots := output[i*count/2 : (i+1)*count/2]
			got, want := energyOf(slots, e.start, e.end), float64(level*(e.end-e.start))
			if math.Abs(got/want-1) > 0.15 {
				t.Errorf("envelope %d of %+v has the energy %g, want %g", i, test, got, want)
			}
			if v := energyOf(slots, e.end, bandCount); v != 0 {
				t.Errorf("there is sound with the energy %g above the last band", v)
			}
		}
		for s := range count {
			for k := range e.start {
				if output[s].re[k] != input[pastSlots+s].re[k] {
					t.Fatal("the low frequencies are not the same")
				}
			}
		}
	}
}

// TestUsualSound makes sure that the high frequencies in the usual sound stay if the parameters tell this.
func TestUsualSound(t *testing.T) {
	const count, size = 32, 2
	input := make([]slot, pastSlots+count+aheadSlots)
	noiseSlots(rand.New(rand.NewPCG(1, 2)), input, bandCount)
	e := newTestExtension(t, 0, 0)
	e.hasLines[1] = true
	e.hasSound[3] = true
	var h highBand
	var output [mostSlots + aheadSlots]slot
	h.extend(output[:], input, e, size)
	high := e.envelopes[1]
	for s := range count {
		for k := e.start; k < e.end; k++ {
			want := float32(0)
			if s/size == 3 || k >= high[1] && k < high[2] {
				want = input[pastSlots+s].re[k]
			}
			if output[s].re[k] != want {
				t.Fatalf("slot %d, subband %d: got %g, want %g", s, k, output[s].re[k], want)
			}
		}
	}
}

// TestPrediction makes sure that the prediction finds a tone. The filter must remove it almost fully.
func TestPrediction(t *testing.T) {
	const band = 5
	input := make([]slot, frameSlots)
	random := rand.New(rand.NewPCG(1, 2))
	for i := range input {
		sin, cos := math.Sincos(0.7 * float64(i))
		input[i].re[band], input[i].im[band] = float32(cos+0.01*random.NormFloat64()), float32(sin+0.01*random.NormFloat64())
	}
	var p predictor
	p.calculate(input, band+1)
	energy := 0.0
	at := func(i int) complex128 { return complex(float64(input[i].re[band]), float64(input[i].im[band])) }
	for i := pastSlots; i < len(input); i++ {
		v := at(i) + complexAt(&p.first, band)*at(i-2) + complexAt(&p.second, band)*at(i-4)
		energy += size(v)
	}
	if energy /= float64(len(input)); energy > 0.001 {
		t.Errorf("the energy is %g after the filter", energy)
	}
}

// TestDiffuser makes sure that the filters do not change the energy and that their outputs are different.
func TestDiffuser(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	const count, frames = 32, 40
	filters := [3]diffuserState{}
	var energy [3]float64
	product, before := 0.0, 0.0
	for range frames {
		var input [count]slot
		noiseSlots(random, input[:], bandCount)
		// The energy is equal in all slots. Thus the filter does not find the sudden start of a sound.
		for i := range input {
			for k := range bandCount {
				length := float32(math.Hypot(float64(input[i].re[k]), float64(input[i].im[k])))
				input[i].re[k] /= length
				input[i].im[k] /= length
			}
		}
		before += energyOf(input[:], 0, bandCount)
		var output [3][count]slot
		for i := range filters {
			copy(filters[i].input[filterHistory:], input[:])
			filters[i].run(output[i][:], i)
			energy[i] += energyOf(output[i][:], 0, bandCount)
		}
		for i := range input {
			for k := range bandCount {
				product += float64(output[0][i].re[k]*output[1][i].re[k]) + float64(output[0][i].im[k]*output[1][i].im[k])
			}
		}
	}
	for i, v := range energy {
		if math.Abs(v/before-1) > 0.05 {
			t.Errorf("filter %d has the gain %g", i, v/before)
		}
	}
	if product /= count * before; math.Abs(product) > 0.5 {
		t.Errorf("the correlation of two filters is %g", product)
	}
}

// TestMixer makes sure that the gains change slowly from one frame to the next one, or at the given slot.
func TestMixer(t *testing.T) {
	const count = 32
	var input, output [count]slot
	for i := range input {
		for k := range bandCount {
			input[i].re[k] = 1
		}
	}
	var gain values
	for band := range gain[0] {
		gain[0][band] = 1
	}
	run := func(x *mixer, v *timing) *[count]slot {
		output = [count]slot{}
		m := &mixing{outputs: []coefficient{{target: 2, end: bandCount, timing: v, gain: gain}}}
		x.run(m, func(int) []slot { return input[:] }, func(int) []slot { return output[:] }, count)
		return &output
	}
	var slow, sudden mixer
	for i, s := range run(&slow, &timing{sets: 1}) {
		if want := float32(i+1) / count; math.Abs(float64(s.re[3]-want)) > 1e-6 {
			t.Errorf("slot %d has the gain %g, want %g", i, s.re[3], want)
		}
	}
	if v := run(&slow, &timing{sets: 1})[0].re[3]; v != 1 {
		t.Errorf("the gain is %g in the second frame", v)
	}
	for i, s := range run(&sudden, &timing{isSudden: true, sets: 1, slots: [2]int{5}}) {
		if want := map[bool]float32{true: 1}[i >= 5]; s.re[3] != want {
			t.Errorf("slot %d has the gain %g, want %g", i, s.re[3], want)
		}
	}
}

// TestExpand makes sure that the gains follow the level of the sound.
func TestExpand(t *testing.T) {
	const size = 2
	for _, test := range []struct{ isOn, isMean, isShared bool }{
		{true, false, false}, {false, true, false}, {true, false, true}, {false, true, true}, {false, false, false},
	} {
		var channels [slotCount]*channel
		f := &frame{expander: expander{slots: []int{0, 1}, isMean: test.isMean, isShared: test.isShared}}
		for i := range 2 {
			channels[i] = &channel{}
			f.expander.isOn[i] = test.isOn
			f.extensions[i] = newTestExtension(t, 0, 0)
			for s := range 32 {
				for k := range bandCount {
					channels[i].input[pastSlots+s].re[k] = float32(100 * (1 + s/16))
				}
			}
		}
		expand(&channels, f, size)
		// The level is two times larger in the second half.
		low, high := channels[0].input[pastSlots].re[0], channels[0].input[pastSlots+31].re[0]
		want := 2.0
		if test.isOn {
			want = math.Pow(2, 1/0.65)
		}
		if got := float64(high / low); math.Abs(got-want) > 1e-4 {
			t.Errorf("%+v: the ratio is %g, want %g", test, got, want)
		}
		if isChanged := low != 100; isChanged != (test.isOn || test.isMean) {
			t.Errorf("%+v: the level is %g", test, low)
		}
		if v := channels[0].input[pastSlots].re[bandCount-1]; v != 100 {
			t.Errorf("the gain changed the high frequencies to %g", v)
		}
	}
}

// TestLayouts makes sure that each mode has the correct number of channels.
func TestLayouts(t *testing.T) {
	want := [modeCount]int{1, 2, 3, 5, 6, 7, 8, 7, 8, 7, 8, 11, 12, 13, 14, 24}
	for mode, count := range want {
		if got := avutil.LayoutFromMask(layoutOf(&group{mode: mode, backs: true, centre: true, tops: 3})).Channels; got != count {
			t.Errorf("mode %d has %d channels, want %d", mode, got, count)
		}
	}
}

// BenchmarkSynthesis measures the time for one second of sound with high frequencies and coupling.
func BenchmarkSynthesis(b *testing.B) {
	g := &group{mode: modeStereo}
	s, err := newSynthesis(g)
	if err != nil {
		b.Fatal(err)
	}
	p := &parser{info: newFrameInfo(mostLines)}
	random := rand.New(rand.NewPCG(1, 2))
	t := &p.tracks[slotA]
	t.framing = framing{isLong: true, lengths: [2]int{mostLines, mostLines}, windows: 1, groups: 1, windowsIn: [mostWindows]int{1}}
	for i := range t.lines[:mostLines/2] {
		t.lines[i] = float32(random.NormFloat64() * 1000)
	}
	f := &frame{expander: expander{slots: []int{slotA}, isOn: [5]bool{true}}}
	f.used[slotA] = true
	f.extensions[slotA] = newTestExtension(b, 1000, 0.1)
	f.mixing.addSplit(split{slotA, slotB, 0, [2]avutil.Channel{frontLeft, frontRight}, [2]float32{1, 1}},
		&pairValues{timing: &timing{sets: 1}}, &couplingConfig{})
	planes := [][]float32{make([]float32, mostLines), make([]float32, mostLines)}
	for b.Loop() {
		for range 48000 / mostLines {
			s.run(planes, p, f, &rates[len(rates)-1])
		}
	}
}
