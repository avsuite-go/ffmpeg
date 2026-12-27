// Reader for SoundFont files, which contain the sounds of musical instruments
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

// Ported to Go from src/sfloader/fluid_defsfont.c and src/sfloader/fluid_sfont.c in FluidSynth 2.6.4.

// Package soundfont reads SoundFont files. A file contains samples, instruments and presets. A preset is a sound that a MIDI file
// can select. It has zones with instruments, and an instrument has zones with samples. Each zone has a range of keys and
// velocities, and generators and modulators that change the sound.
package soundfont

import (
	"cmp"
	"encoding/binary"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
)

// MaxModulators is the maximum number of modulators in a zone and in a voice.
const MaxModulators = 64

const (
	attenuationFactor = float64(float32(0.4)) // The hardware of E-mu had this error, and the authors of the files expect it.
	noiseFloor        = 2e-7                  // The amplitude that nobody hears.
	middleC           = 60
)

// Font is a SoundFont file.
type Font struct {
	Presets  []*Preset   // The sequence is the one of the banks and the programs.
	Defaults []Modulator // The modulators that replace those of the specification. It is nil if the file has none.
}

// Preset finds a preset. It returns nil if the file does not have it.
//
// Parameters:
//   - bank: the number of the bank.
//   - program: the number of the program.
func (f *Font) Preset(bank, program int) *Preset {
	i, ok := slices.BinarySearchFunc(f.Presets, presetKey(bank, program), func(p *Preset, key int) int {
		return cmp.Compare(presetKey(p.Bank, p.Program), key)
	})
	if !ok {
		return nil
	}
	return f.Presets[i]
}

// presetKey returns the value that gives the sequence of the presets.
//
// Parameters:
//   - bank: the number of the bank.
//   - program: the number of the program.
func presetKey(bank, program int) int { return bank<<16 | program }

// Preset is a sound that a MIDI file can select.
type Preset struct {
	Name          string
	Bank, Program int
	Global        *Zone // The values for all zones that do not have their own values. It can be nil.
	Zones         []*PresetZone
}

// PresetZone is a zone of a preset, which uses an instrument.
type PresetZone struct {
	Zone
	Global *Zone // The values for all zones of the instrument. It can be nil.
	Voices []*VoiceZone
}

// VoiceZone is a zone of an instrument in a zone of a preset. One zone gives one voice.
type VoiceZone struct {
	*Zone
	Range Range // The keys and the velocities that are in the two zones.
}

// Zone contains the values for a range of keys and velocities.
type Zone struct {
	Generators
	Range      Range
	Modulators []Modulator
	Sample     *Sample // It is nil for a zone in a preset, and for a zone with the values for all zones of an instrument.
}

// Range is a range of keys and velocities.
type Range struct{ KeyLow, KeyHigh, VelocityLow, VelocityHigh int }

// Contains tells if a note is in the range.
//
// Parameters:
//   - key: the number of the key.
//   - velocity: the velocity.
func (r Range) Contains(key, velocity int) bool {
	return r.KeyLow <= key && key <= r.KeyHigh && r.VelocityLow <= velocity && velocity <= r.VelocityHigh
}

// intersect returns the part that is in two ranges.
//
// Parameters:
//   - other: the second range.
func (r Range) intersect(other Range) Range {
	return Range{
		max(r.KeyLow, other.KeyLow), min(r.KeyHigh, other.KeyHigh),
		max(r.VelocityLow, other.VelocityLow), min(r.VelocityHigh, other.VelocityHigh),
	}
}

// Sample is a recording of a sound.
type Sample struct {
	Name               string
	Data               []int16 // The highest 16 bits. Different samples can use the same memory.
	Low                []byte  // The lowest 8 bits, or nil.
	Start, End         uint32  // The first and the last sample in Data.
	LoopStart, LoopEnd uint32  // The first sample of the loop and the first sample after it.
	Rate               uint32  // Samples each second.
	Pitch              int     // The key that plays the sample at its own rate.
	Correction         int     // Cents.
	SilentAmplitude    float64 // The gain that makes the loop silent.
}

// At returns a sample with 24 bits.
//
// Parameters:
//   - i: its position in Data.
func (s *Sample) At(i uint32) int32 {
	v := int32(s.Data[i]) << 8
	if s.Low != nil {
		v |= int32(s.Low[i])
	}
	return v
}

// VorbisDecoder decodes a complete Ogg Vorbis file with one channel.
type VorbisDecoder func(file []byte) ([]float32, error)

// Load reads a SoundFont file.
//
// Parameters:
//   - data: the file. The samples do not use its memory.
//   - decode: the decoder for the compressed samples of version 3. If it is nil, the function returns an error for this version.
func Load(data []byte, decode VorbisDecoder) (*Font, error) {
	file, err := parse(data)
	if err != nil {
		return nil, err
	}
	b := builder{structure: file, instruments: make([]*instrument, len(file.instruments))}
	if b.samples, err = file.loadSamples(decode); err != nil {
		return nil, err
	}
	font := &Font{Defaults: file.defaults}
	for i := range file.presets {
		preset, err := b.preset(&file.presets[i])
		if err != nil {
			return nil, err
		}
		font.Presets = append(font.Presets, preset)
	}
	// If two presets have the same numbers, FluidSynth uses the last one.
	slices.Reverse(font.Presets)
	slices.SortStableFunc(font.Presets, func(a, b *Preset) int {
		return cmp.Compare(presetKey(a.Bank, a.Program), presetKey(b.Bank, b.Program))
	})
	return font, nil
}

// instrument is an instrument with its zones in the sequence that the synthesizer uses.
type instrument struct {
	global *Zone
	zones  []*Zone
}

// builder makes the presets from the structure of the file.
type builder struct {
	*structure
	samples     []*Sample     // The samples that the synthesizer cannot use are nil.
	instruments []*instrument // The instruments that no preset used until now are nil.
}

// preset makes a preset.
//
// Parameters:
//   - source: the preset in the file.
func (b *builder) preset(source *group) (*Preset, error) {
	p := &Preset{Name: source.name, Bank: source.bank, Program: source.program}
	for i := range source.zones {
		zone, index := newZone(&source.zones[i], p.Global)
		if index < 0 {
			p.Global = zone // Only the first zone can be without an instrument.
			continue
		}
		in, err := b.instrument(index)
		if err != nil {
			return nil, err
		}
		z := &PresetZone{Zone: *zone, Global: in.global}
		for _, part := range in.zones {
			z.Voices = append(z.Voices, &VoiceZone{part, zone.Range.intersect(part.Range)})
		}
		p.Zones = append(p.Zones, z)
	}
	slices.Reverse(p.Zones) // FluidSynth has the same sequence. It has an effect on the sum of the voices.
	return p, nil
}

// instrument returns an instrument. It makes the instrument at the first call.
//
// Parameters:
//   - index: the number of the instrument.
func (b *builder) instrument(index int) (*instrument, error) {
	if index >= len(b.instruments) {
		return nil, ErrFile
	}
	if in := b.instruments[index]; in != nil {
		return in, nil
	}
	in := &instrument{}
	for i := range b.structure.instruments[index].zones {
		zone, sample := newZone(&b.structure.instruments[index].zones[i], in.global)
		if sample >= len(b.samples) {
			return nil, ErrFile
		}
		if sample >= 0 {
			zone.Sample = b.samples[sample]
		}
		switch {
		case zone.Sample != nil:
			in.zones = append(in.zones, zone)
		case i == 0:
			in.global = zone
		}
	}
	slices.Reverse(in.zones)
	b.instruments[index] = in
	return in, nil
}

// newZone makes a zone from a zone in the file.
//
// Parameters:
//   - source: the zone in the file.
//   - global: the zone with the values for all zones. It can be nil.
//
// The second result is the number of the instrument or the sample, or -1 if the zone does not have one.
func newZone(source *zone, global *Zone) (result *Zone, index int) {
	z, index := &Zone{Range: Range{0, 128, 0, 128}}, -1
	if global != nil {
		z.Range = global.Range
	}
	for _, g := range source.generators {
		low, high, value := int(g.value&255), int(g.value>>8), int16(g.value)
		switch g.generator {
		case keyRange:
			z.Range.KeyLow, z.Range.KeyHigh = low, high
		case velocityRange:
			z.Range.VelocityLow, z.Range.VelocityHigh = low, high
		case instrumentIndex, sampleIndex:
			index = int(g.value)
		case Attenuation:
			z.set(g.generator, float64(value)*attenuationFactor)
		case KeyNumber, Velocity, OverrideRootKey:
			if value < -1 || value > 127 {
				value = -1
			}
			z.set(g.generator, float64(value))
		default:
			z.set(g.generator, float64(value))
		}
	}
	for i := range source.modulators {
		m := &source.modulators[i]
		// The last one of two modulators with the same sources and destination replaces the first one.
		if m.isValid() && !slices.ContainsFunc(source.modulators[i+1:], func(next Modulator) bool { return m.Same(&next) }) {
			z.Modulators = append(z.Modulators, *m)
		}
	}
	z.Modulators = z.Modulators[:min(len(z.Modulators), MaxModulators)]
	return z, index
}

// loadSamples makes the samples from the structure of the file. The samples that the synthesizer cannot use are nil.
//
// Parameters:
//   - decode: the decoder for the compressed samples.
func (s *structure) loadSamples(decode VorbisDecoder) ([]*Sample, error) {
	hasCompression := s.major == 3
	if hasCompression && decode == nil || !hasCompression && len(s.samples) == 0 {
		return nil, ErrFile
	}
	var all []int16
	if len(s.samples)%2 == 0 {
		all = make([]int16, len(s.samples)/2)
		for i := range all {
			all[i] = int16(binary.LittleEndian.Uint16(s.samples[2*i:]))
		}
	}
	samples := make([]*Sample, len(s.headers))
	// The decoder needs most of the time for a file with compressed samples. Thus all processors decode.
	var group sync.WaitGroup
	var next atomic.Int64
	for range min(runtime.GOMAXPROCS(0), len(samples)) {
		group.Go(func() {
			for i := next.Add(1) - 1; i < int64(len(samples)); i = next.Add(1) - 1 {
				samples[i] = s.loadSample(&s.headers[i], all, decode)
			}
		})
	}
	group.Wait()
	return samples, nil
}

// loadSample makes a sample. It returns nil if the synthesizer cannot use it.
//
// Parameters:
//   - h: the header of the sample.
//   - all: the samples in the file. If the samples are compressed, these values have no meaning.
//   - decode: the decoder for the compressed samples.
func (s *structure) loadSample(h *sampleHeader, all []int16, decode VorbisDecoder) *Sample {
	sample := &Sample{
		Name: h.name, Data: all, Low: s.low, Start: h.start, End: max(h.end, 1) - 1, LoopStart: h.loopStart, LoopEnd: h.loopEnd,
		Rate: h.rate, Pitch: int(h.key), Correction: int(h.correction),
	}
	if sample.Pitch > 127 {
		sample.Pitch = middleC
	}
	size, isCompressed := len(all), h.kind&sampleCompressed != 0
	if isCompressed {
		size = len(s.samples)
	}
	const supported = sampleMono | sampleRight | sampleLeft | sampleLinked | sampleCompressed
	if h.kind&^supported != 0 || isCompressed && s.major != 3 || int64(sample.End) >= int64(size) || sample.Start >= sample.End {
		return nil
	}
	if isCompressed {
		// The end is the last byte in the file format. FluidSynth decreases it as if it were the end of the samples.
		decoded, err := decode(s.samples[sample.Start : sample.End+1])
		if err != nil || len(decoded) == 0 {
			return nil
		}
		sample.Data, sample.Low, sample.Start, sample.End = toIntegers(decoded), nil, 0, uint32(len(decoded)-1)
	}
	sample.correctLoop()
	sample.findSilentAmplitude()
	return sample
}

// toIntegers changes samples to integers.
//
// Parameters:
//   - samples: the samples from -1 to 1.
func toIntegers(samples []float32) []int16 {
	result := make([]int16, len(samples))
	for i, v := range samples {
		if v == v {
			result[i] = int16(math.RoundToEven(float64(min(max(v, -1), 32767./32768)) * 32768))
		}
	}
	return result
}

// correctLoop corrects a loop that is not in the samples.
func (s *Sample) correctLoop() {
	size := uint32(len(s.Data))
	if s.LoopStart > s.LoopEnd {
		s.LoopStart, s.LoopEnd = s.LoopEnd, s.LoopStart
	}
	if s.LoopStart < s.Start || s.LoopStart > size {
		s.LoopStart = s.Start
	}
	if s.LoopEnd < s.Start || s.LoopEnd > size {
		s.LoopEnd = min(s.End+1, size)
	}
}

// findSilentAmplitude finds the gain that makes the loop silent. The synthesizer can stop a voice below this gain.
func (s *Sample) findSilentAmplitude() {
	peak := int32(0)
	for i := s.LoopStart; i < s.LoopEnd; i++ {
		v := s.At(i)
		peak = max(peak, v, -v)
	}
	s.SilentAmplitude = noiseFloor / (float64(max(peak, 1)) / (1 << 23))
}
