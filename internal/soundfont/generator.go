// Generators and modulators of SoundFont files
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

// Ported to Go from src/synth/fluid_gen.c and src/synth/fluid_mod.c in FluidSynth 2.6.4.

package soundfont

// Generator is the number of a property of a sound. The values up to OverrideRootKey are from the specification.
type Generator uint8

// These are the generators. The comments give the units of the values. A timecent is 1/1200 of an octave of a time in seconds.
const (
	StartOffset              Generator = iota // Samples.
	EndOffset                                 // Samples.
	LoopStartOffset                           // Samples.
	LoopEndOffset                             // Samples.
	StartCoarseOffset                         // Units of 32768 samples.
	ModLFOToPitch                             // Cents.
	VibratoLFOToPitch                         // Cents.
	ModEnvelopeToPitch                        // Cents.
	FilterFrequency                           // Absolute cents.
	FilterQ                                   // Centibels.
	ModLFOToFilter                            // Cents.
	ModEnvelopeToFilter                       // Cents.
	EndCoarseOffset                           // Units of 32768 samples.
	ModLFOToVolume                            // Centibels.
	unused1                                   //
	ChorusSend                                // Units of 0.1 %.
	ReverbSend                                // Units of 0.1 %.
	Pan                                       // Units of 0.1 %, from -500 to 500.
	unused2                                   //
	unused3                                   //
	unused4                                   //
	ModLFODelay                               // Timecents.
	ModLFOFrequency                           // Absolute cents.
	VibratoLFODelay                           // Timecents.
	VibratoLFOFrequency                       // Absolute cents.
	ModEnvelopeDelay                          // Timecents.
	ModEnvelopeAttack                         // Timecents.
	ModEnvelopeHold                           // Timecents.
	ModEnvelopeDecay                          // Timecents.
	ModEnvelopeSustain                        // Units of 0.1 %, as a decrease.
	ModEnvelopeRelease                        // Timecents.
	KeyToModEnvelopeHold                      // Timecents for each key.
	KeyToModEnvelopeDecay                     // Timecents for each key.
	VolumeEnvelopeDelay                       // Timecents.
	VolumeEnvelopeAttack                      // Timecents.
	VolumeEnvelopeHold                        // Timecents.
	VolumeEnvelopeDecay                       // Timecents.
	VolumeEnvelopeSustain                     // Centibels, as a decrease.
	VolumeEnvelopeRelease                     // Timecents.
	KeyToVolumeEnvelopeHold                   // Timecents for each key.
	KeyToVolumeEnvelopeDecay                  // Timecents for each key.
	instrumentIndex                           //
	reserved1                                 //
	keyRange                                  //
	velocityRange                             //
	LoopStartCoarseOffset                     // Units of 32768 samples.
	KeyNumber                                 //
	Velocity                                  //
	Attenuation                               // Centibels.
	reserved2                                 //
	LoopEndCoarseOffset                       // Units of 32768 samples.
	CoarseTune                                // Semitones.
	FineTune                                  // Cents.
	sampleIndex                               //
	SampleModes                               // It is one of the loop modes.
	reserved3                                 //
	ScaleTuning                               // Cents for each key.
	ExclusiveClass                            //
	OverrideRootKey                           //

	// These generators are not in files. The synthesizer uses them.

	Pitch   // Cents.
	Balance // Centibels.

	GeneratorCount
)

// These are the values of [SampleModes].
const (
	LoopNever        = iota // Play the sample one time.
	LoopAlways              // Repeat the loop until the sound is silent.
	StartOnRelease          // Start the sample when the key goes up.
	LoopUntilRelease        // Repeat the loop until the key goes up. Then play the remaining part.
)

// defaults contains the values that are not zero for a generator that is not in the file.
var defaults = [GeneratorCount]float64{
	FilterFrequency: 13500, ModLFODelay: -12000, VibratoLFODelay: -12000, ModEnvelopeDelay: -12000, ModEnvelopeAttack: -12000,
	ModEnvelopeHold: -12000, ModEnvelopeDecay: -12000, ModEnvelopeRelease: -12000, VolumeEnvelopeDelay: -12000,
	VolumeEnvelopeAttack: -12000, VolumeEnvelopeHold: -12000, VolumeEnvelopeDecay: -12000, VolumeEnvelopeRelease: -12000,
	KeyNumber: -1, Velocity: -1, ScaleTuning: 100, OverrideRootKey: -1,
}

// Default returns the value of the generator if no part of the file sets it.
func (g Generator) Default() float64 { return defaults[g] }

// Step returns the change of the value for one step of a parameter message. It is 0 if the message does not change the generator.
func (g Generator) Step() float64 {
	switch g {
	case ModLFOFrequency, VibratoLFOFrequency:
		return 4
	case ModLFOToPitch, VibratoLFOToPitch, ModEnvelopeToPitch, FilterFrequency, ModLFOToFilter, ModEnvelopeToFilter, ModLFODelay,
		VibratoLFODelay, ModEnvelopeDelay, ModEnvelopeAttack, ModEnvelopeHold, ModEnvelopeDecay, ModEnvelopeRelease,
		VolumeEnvelopeDelay, VolumeEnvelopeAttack, VolumeEnvelopeHold, VolumeEnvelopeDecay, VolumeEnvelopeRelease:
		return 2
	case unused1, unused2, unused3, unused4, reserved1, reserved2, reserved3, instrumentIndex, sampleIndex, keyRange, velocityRange,
		KeyNumber, SampleModes, ExclusiveClass, OverrideRootKey, Pitch, Balance:
		return 0
	}
	return 1
}

// isValid tells if a zone in a file can have the generator. The generators with an index and with a range do not use it.
//
// Parameters:
//   - inPreset: the zone is a part of a preset. If it is false, the zone is a part of an instrument.
func (g Generator) isValid(inPreset bool) bool {
	switch g {
	case unused1, unused2, unused3, unused4, reserved1, reserved2, reserved3, instrumentIndex:
		return false
	case StartOffset, EndOffset, LoopStartOffset, LoopEndOffset, StartCoarseOffset, EndCoarseOffset, LoopStartCoarseOffset,
		LoopEndCoarseOffset, KeyNumber, Velocity, SampleModes, ExclusiveClass, OverrideRootKey, sampleIndex:
		return !inPreset
	}
	return g <= OverrideRootKey
}

// Generators contains the values of the generators in a zone.
type Generators struct {
	present uint64 // A bit for each generator that the zone sets.
	values  [GeneratorCount]float64
}

// set changes the value of a generator.
//
// Parameters:
//   - g: the generator.
//   - value: its value.
func (s *Generators) set(g Generator, value float64) {
	s.present |= 1 << g
	s.values[g] = value
}

// Get returns the value of a generator, and false if the zone does not set it.
//
// Parameters:
//   - g: the generator.
func (s *Generators) Get(g Generator) (value float64, ok bool) {
	return s.values[g], s.present>>g&1 != 0
}

// Source is a source of a modulator in the format of the file. The lowest 7 bits are the number of a MIDI controller or one of the
// constants for the other sources.
type Source uint16

// These are the sources that are not MIDI controllers.
const (
	SourceNone            Source = 0
	SourceVelocity        Source = 2
	SourceKey             Source = 3
	SourceKeyPressure     Source = 10
	SourceChannelPressure Source = 13
	SourcePitchWheel      Source = 14
	SourcePitchWheelRange Source = 16
)

// These bits and values tell how the synthesizer changes the value of the source.
const (
	FromController Source = 1 << 7 // The source is a MIDI controller.
	Negative       Source = 1 << 8 // The highest value of the source gives the lowest result.
	Bipolar        Source = 1 << 9 // The result is from -1 to 1.

	Linear  Source = 0 << 10
	Concave Source = 1 << 10
	Convex  Source = 2 << 10
	Switch  Source = 3 << 10

	curveMask Source = 63 << 10
)

// Number returns the number of the MIDI controller, or the source without the other bits.
func (s Source) Number() Source { return s & 127 }

// Is tells if a bit of the source is on.
//
// Parameters:
//   - bit: FromController, Negative or Bipolar.
func (s Source) Is(bit Source) bool { return s&bit != 0 }

// Curve returns Linear, Concave, Convex or Switch.
func (s Source) Curve() Source { return s & curveMask }

// isValid tells if a modulator can use the source.
func (s Source) isValid() bool {
	n := s.Number()
	if s.Is(FromController) {
		// The specification does not permit the controllers for banks, data and parameters, and the messages for the mode.
		return n != 0 && n != 32 && n != 6 && n != 38 && (n < 98 || n > 101) && n < 120
	}
	switch n {
	case SourceNone, SourceVelocity, SourceKey, SourceKeyPressure, SourceChannelPressure, SourcePitchWheel, SourcePitchWheelRange:
		return true
	}
	return false
}

// Modulator connects one or two sources to a generator.
type Modulator struct {
	Destination      Generator
	Source1, Source2 Source
	Absolute         bool // The result has no sign.
	Amount           float64
}

// Same tells if two modulators have the same sources and the same destination. Then one of them replaces the other one.
//
// Parameters:
//   - other: the second modulator.
func (m *Modulator) Same(other *Modulator) bool {
	return m.Destination == other.Destination && m.Source1 == other.Source1 && m.Source2 == other.Source2
}

// isValid tells if the sources of the modulator are permitted.
func (m *Modulator) isValid() bool {
	if m.Source1&(FromController|127) == SourceNone {
		return true
	}
	return m.Source1.isValid() && m.Source2.isValid()
}
