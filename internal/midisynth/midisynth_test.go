// Tests of the MIDI synthesizer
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

package midisynth

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/soundfont"
	"github.com/avsuite-go/ffmpeg/internal/soundfonttest"
)

// newTestSynth returns a synthesizer with a synthetic SoundFont file.
//
// Parameters:
//   - t: the test.
//   - seed: the seed for the file.
//   - config: the settings.
func newTestSynth(t testing.TB, seed uint64, config Config) *Synth {
	font, err := soundfont.Load(soundfonttest.Font(seed), nil)
	if err != nil {
		t.Fatal(err)
	}
	return New(font, config)
}

// play returns the samples for messages.
//
// Parameters:
//   - s: the synthesizer.
//   - events: the messages.
func play(s *Synth, events []soundfonttest.Event) (samples []float32) {
	for _, e := range events {
		s.Send(e.Message)
		at := len(samples)
		samples = append(samples, make([]float32, 2*e.Samples)...)
		s.Render(samples[at:])
	}
	return samples
}

// checksum returns the CRC-32 of the bytes of samples.
//
// Parameters:
//   - samples: the samples.
func checksum(samples []float32) uint32 {
	data, _ := binary.Append(nil, binary.LittleEndian, samples)
	return crc32.ChecksumIEEE(data)
}

// TestSynth compares the samples with those of FluidSynth 2.6.4, which gave the checksums. FluidSynth used the functions of the GNU C
// Library for its tables, and the compiler did not change the sequence of the calculations.
func TestSynth(t *testing.T) {
	for _, tt := range []struct {
		seed, count, channels int
		config                Config
		want                  uint32
	}{
		{0, 200, 1, Config{44100, 256, 0.5, true, true}, 0xafb5d842},
		{1, 800, 3, Config{48000, 256, 1, false, true}, 0xfd61e3db},
		{2, 800, 16, Config{22050, 256, 10, true, false}, 0x24bafe},
		{3, 200, 1, Config{96000, 256, 0.1, false, false}, 0xec35c7ff},
		{4, 500, 3, Config{44100, 256, 0.5, true, true}, 0x350c0be0},
		{5, 800, 16, Config{48000, 256, 1, false, true}, 0x75012442},
		{6, 500, 1, Config{22050, 256, 10, true, false}, 0x48ace2fd},
		{7, 800, 3, Config{96000, 256, 0.1, false, false}, 0xc64fd645},
		{8, 800, 16, Config{44100, 256, 0.5, true, true}, 0x3cf0c61c},
		{9, 200, 1, Config{48000, 256, 1, false, true}, 0x58fb2d61},
		{10, 800, 3, Config{22050, 256, 10, true, false}, 0x18a1a2c4},
		{11, 200, 16, Config{96000, 256, 0.1, false, false}, 0xfdf3791},
	} {
		t.Run(fmt.Sprint(tt.seed), func(t *testing.T) {
			s := newTestSynth(t, uint64(tt.seed), tt.config)
			samples := play(s, soundfonttest.Messages(uint64(tt.seed), tt.count, tt.channels))
			if got := checksum(samples); got != tt.want {
				t.Errorf("the checksum of %d samples is %#x, want %#x", len(samples)/2, got, tt.want)
			}
		})
	}
}

// TestFewVoices checks that the synthesizer uses all voices again after a chord that needs more voices.
func TestFewVoices(t *testing.T) {
	s := newTestSynth(t, 1, Config{Rate: 44100, Polyphony: 2, Gain: 1})
	for range 50 {
		for key := 40; key < 90; key += 5 {
			s.NoteOn(0, key, 100)
		}
		s.Render(make([]float32, 128))
	}
	s.Control(0, controlSoundsOff, 0)
	s.Render(make([]float32, 1024))
	for i, v := range s.voices {
		if v.isPlaying() || v.player.isLocked || v.spare.isLocked {
			t.Errorf("voice %d is not free", i)
		}
	}
}

// TestRenderSizes checks that the length of the buffers does not change the samples.
func TestRenderSizes(t *testing.T) {
	config := Config{Rate: 48000, Polyphony: 64, Gain: 0.5, Reverb: true, Chorus: true}
	events := soundfonttest.Messages(7, 20, 2)
	play := func(size int) (samples []float32) {
		s := newTestSynth(t, 7, config)
		for _, e := range events {
			s.Send(e.Message)
		}
		for len(samples) < 40000 {
			buffer := make([]float32, 2*size)
			s.Render(buffer)
			samples = append(samples, buffer...)
		}
		return samples[:40000]
	}
	if a, b := checksum(play(64*mostBlocks)), checksum(play(77)); a != b {
		t.Errorf("the checksums are %#x and %#x", a, b)
	}
}

// TestMixVersions compares the versions of the mixer.
func TestMixVersions(t *testing.T) {
	var samples block
	for i := range samples {
		samples[i] = math.Sin(float64(i*i)) * 1e6
	}
	var want block
	mixBlockPlain(&want, &samples, 0.3, 0.001)
	for name, f := range mixBlock.All() {
		var got block
		if f(&got, &samples, 0.3, 0.001); got != want {
			t.Errorf("%s is different", name)
		}
	}
}

// FuzzSynth checks that incorrect files and messages do not stop the program.
func FuzzSynth(f *testing.F) {
	f.Add(uint8(3), []byte{0x90, 60, 100, 0xB0, 99, 127, 0xB0, 6, 1}, 100, byte(8))
	f.Fuzz(func(t *testing.T, seed uint8, messages []byte, at int, value byte) {
		file := soundfonttest.Font(uint64(seed % 8))
		file[uint(at)%uint(len(file))] = value
		font, err := soundfont.Load(file, nil)
		if err != nil {
			return
		}
		s := New(font, Config{Rate: 44100, Polyphony: 16, Gain: 1, Reverb: true, Chorus: true})
		samples := make([]float32, 200)
		for ; len(messages) >= 3; messages = messages[3:] {
			s.Send(messages[:3])
			s.Render(samples)
		}
		s.Send(messages)
	})
}

// BenchmarkSynth measures a second of music with many voices.
func BenchmarkSynth(b *testing.B) {
	for _, hasEffects := range []bool{false, true} {
		b.Run(fmt.Sprintf("effects=%t", hasEffects), func(b *testing.B) {
			config := Config{Rate: 44100, Polyphony: 256, Gain: 0.5, Reverb: hasEffects, Chorus: hasEffects}
			s := newTestSynth(b, 2, config)
			second := make([]float32, 2*config.Rate)
			for b.Loop() {
				for key := range 60 {
					s.NoteOn(key%8, 30+key, 100)
				}
				s.Render(second)
			}
		})
	}
}
