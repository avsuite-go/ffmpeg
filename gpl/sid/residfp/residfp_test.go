// Tests for the sound chip SID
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

package residfp

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"math/rand/v2"
	"testing"
)

const (
	testClock = 985248.625
	testRate  = 985248 // The number of cycles in a test.
)

// access is one use of a register.
type access struct {
	cycles   int // The number of cycles before the use.
	register int
	value    uint8
	isRead   bool
}

// randomAccesses returns uses of all registers for one second of sound. Values that change the waveforms occur more often.
//
// Parameters:
//   - seed: the start value for the random numbers.
func randomAccesses(seed uint64) (list []access) {
	random := rand.New(rand.NewPCG(seed, 0))
	for time := 0; time < testRate; {
		a := access{cycles: random.IntN(100), register: random.IntN(29), value: uint8(random.Uint32())}
		switch random.IntN(8) {
		case 0:
			a.cycles = random.IntN(20000)
		case 1:
			a.register, a.isRead = registerPaddleX+random.IntN(4), true
		case 2:
			a.register = voiceRegisters*random.IntN(voiceCount) + 4
			a.value = uint8(1<<(4+random.IntN(4)) | random.IntN(4))
		}
		time += a.cycles
		list = append(list, a)
	}
	return list
}

// play returns the samples and the values of the registers.
//
// Parameters:
//   - model: the version of the chip.
//   - rate: the sample rate.
//   - list: the uses of the registers.
func play(model Model, rate float64, list []access) (samples []int16) {
	c := New(model, testClock, rate)
	for _, a := range list {
		samples = c.Clock(a.cycles, samples)
		if a.isRead {
			samples = append(samples, int16(c.Read(a.register)))
		} else {
			c.Write(a.register, a.value)
		}
	}
	return samples
}

// TestChip compares the samples and the values of the registers with those of libresidfp. The original adds random noise to
// its tables and to the samples. For this test, it used the noise from the start of its table for each chip.
func TestChip(t *testing.T) {
	for i, c := range []struct {
		model Model
		rate  float64
		want  uint32
	}{
		{MOS6581, 48000, 0x56c66fb0}, {CSG8580, 48000, 0x4aaa5684},
		{MOS6581, 44100, 0x4f508c52}, {CSG8580, 96000, 0xf3ef6a63},
		{MOS6581, 8000, 0x4dad6155}, {CSG8580, 22050, 0x6d53f9a7},
	} {
		var data []byte
		for _, sample := range play(c.model, c.rate, randomAccesses(uint64(i))) {
			data = binary.LittleEndian.AppendUint16(data, uint16(sample))
		}
		if got := crc32.ChecksumIEEE(data); got != c.want {
			t.Errorf("model %d with %g Hz: got the checksum %08x, want %08x", c.model, c.rate, got, c.want)
		}
	}
}

// randomFilter returns samples and the values of a filter.
//
// Parameters:
//   - length: the number of values.
func randomFilter(length int) (samples, filter []int32) {
	random := rand.New(rand.NewPCG(1, uint64(length)))
	samples, filter = make([]int32, length+3), make([]int32, length)
	for i := range samples {
		samples[i] = int32(random.IntN(1<<17) - 1<<16)
	}
	for i := range filter {
		filter[i] = int32(int16(random.Uint32()))
	}
	return samples, filter
}

// TestConvolve compares the versions of convolve.
func TestConvolve(t *testing.T) {
	for length := 0; length <= 40*lanes; length += lanes {
		samples, filter := randomFilter(length)
		want := convolvePlain(samples, filter)
		for name, f := range convolve.All() {
			if got := f(samples, filter); got != want {
				t.Errorf("%s with %d values: got %d, want %d", name, length, got, want)
			}
		}
	}
}

// BenchmarkConvolve measures convolve with the lengths for the sample rate 48000 Hz.
func BenchmarkConvolve(b *testing.B) {
	for _, length := range []int{88, 104} {
		samples, filter := randomFilter(length)
		for name, f := range convolve.All() {
			b.Run(fmt.Sprintf("%s/%d", name, length), func(b *testing.B) {
				for b.Loop() {
					f(samples, filter)
				}
			})
		}
	}
}

// BenchmarkChip measures the time for one second of sound.
func BenchmarkChip(b *testing.B) {
	for name, model := range map[string]Model{"MOS6581": MOS6581, "CSG8580": CSG8580} {
		b.Run(name, func(b *testing.B) {
			list := randomAccesses(1)
			for b.Loop() {
				play(model, 48000, list)
			}
		})
	}
}
