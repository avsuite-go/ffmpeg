// Tests for the reader of SoundFont files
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

package soundfont_test

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/avsuite-go/ffmpeg/internal/soundfont"
	"github.com/avsuite-go/ffmpeg/internal/soundfonttest"
)

// TestLoad reads random files and finds their presets.
func TestLoad(t *testing.T) {
	for seed := range uint64(12) {
		font, err := soundfont.Load(soundfonttest.Font(seed), nil)
		if err != nil {
			t.Fatalf("file %d: %v", seed, err)
		}
		for program := range soundfonttest.Presets {
			if p := font.Preset(0, program); p == nil || p.Name != "preset" || p.Program != program || p.Bank != 0 || len(p.Zones) == 0 {
				t.Errorf("file %d: preset %d is %+v", seed, program, p)
			}
		}
		if font.Preset(0, soundfonttest.Presets) != nil || font.Preset(128, 0) == nil {
			t.Errorf("file %d: the presets are not correct", seed)
		}
		for _, p := range font.Presets {
			for _, z := range p.Zones {
				for _, v := range z.Voices {
					if has24 := v.Zone.Sample.Low != nil; has24 != (seed%3 == 0) {
						t.Fatalf("file %d: samples with 24 bits: %t", seed, has24)
					}
				}
			}
		}
	}
}

// TestSingle checks the values of a sample that is compressed, and of one that is not.
func TestSingle(t *testing.T) {
	want := []int16{5, -32768, 32767, 1, 0, -7, 9, 300}
	var plain []byte
	for _, v := range want {
		plain = binary.LittleEndian.AppendUint16(plain, uint16(v))
	}
	decode := func(file []byte) ([]float32, error) {
		if string(file) != "compressed" {
			return nil, errors.New("the file is not correct")
		}
		result := make([]float32, len(want))
		for i, v := range want {
			result[i] = float32(v) / (1 << 15)
		}
		return result, nil
	}
	for name, file := range map[string][]byte{
		"version 2": soundfonttest.Single(plain, len(want), false),
		"version 3": soundfonttest.Single([]byte("compressed"), len(want), true),
	} {
		font, err := soundfont.Load(file, decode)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := font.Preset(0, 0).Zones[0].Voices[0].Zone.Sample
		if s.Start != 0 || s.End != 7 || s.LoopStart != 0 || s.LoopEnd != 8 || s.Rate != 44100 || s.Pitch != 60 {
			t.Errorf("%s: the sample is %+v", name, s)
		}
		for i, v := range want {
			if got := s.At(uint32(i)); got != int32(v)<<8 {
				t.Errorf("%s: sample %d is %d, want %d", name, i, got, int32(v)<<8)
			}
		}
	}
	// A sample that the decoder refuses makes no sound, but the other samples can.
	font, err := soundfont.Load(soundfonttest.Single([]byte("bad"), len(want), true), decode)
	if err != nil || len(font.Preset(0, 0).Zones[0].Voices) != 0 {
		t.Errorf("a compressed sample with an error: %v", err)
	}
	if _, err := soundfont.Load(soundfonttest.Single([]byte("compressed"), len(want), true), nil); err == nil {
		t.Error("the reader accepts compressed samples without a decoder")
	}
}

// FuzzLoad checks that incorrect files do not stop the program.
func FuzzLoad(f *testing.F) {
	for seed := range uint64(3) {
		f.Add(soundfonttest.Font(seed))
	}
	f.Add(soundfonttest.Single([]byte("abcd"), 100, true))
	f.Fuzz(func(_ *testing.T, data []byte) {
		soundfont.Load(data, func(file []byte) ([]float32, error) { return make([]float32, len(file)), nil })
	})
}

// BenchmarkLoad measures the reader.
func BenchmarkLoad(b *testing.B) {
	file := soundfonttest.Font(0)
	b.SetBytes(int64(len(file)))
	for b.Loop() {
		if _, err := soundfont.Load(file, nil); err != nil {
			b.Fatal(err)
		}
	}
}
