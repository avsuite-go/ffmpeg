// Tests for the Commodore 64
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

package c64

import (
	"slices"
	"strings"
	"testing"
)

// jump is the code of JMP. A program that ends with a jump to the same address waits.
const jump = 0x4c

// recorder is a sound chip that keeps the bytes that a program writes. It makes one sample in each cycle.
type recorder struct{ written []uint8 }

func (r *recorder) Read(int) uint8 { return 0 }
func (r *recorder) Write(register int, value uint8) {
	if register == 0 {
		r.written = append(r.written, value)
	}
}
func (r *recorder) Clock(cycles int, samples []int16) []int16 {
	return append(samples, make([]int16, cycles)...)
}

// run runs a program at the address 0x1000 and returns the bytes that it writes to the first register of the sound chip.
//
// Parameters:
//   - t: the test.
//   - cycles: the number of cycles.
//   - program: the program.
func run(t *testing.T, cycles int, program ...uint8) ([]uint8, error) {
	t.Helper()
	const start = 0x1000
	m, chip := New(PAL, ROM{}), &recorder{}
	if err := m.AddChip(chip, 0); err != nil {
		t.Fatal(err)
	}
	copy(m.RAM()[start:], program)
	m.PowerOn(100)
	m.Start(start)
	samples, err := m.Run(cycles)
	if err == nil && len(samples[0]) != cycles {
		t.Errorf("got %d samples, want %d", len(samples[0]), cycles)
	}
	return chip.written, err
}

// TestInstructions runs short programs with results that are known from documentation of the processor.
func TestInstructions(t *testing.T) {
	const writeA = 0x8d // STA $d400 is this code and the address.
	for name, c := range map[string]struct{ program, want []uint8 }{
		"decimal addition":    {[]uint8{0xf8, 0x18, 0xa9, 0x58, 0x69, 0x46, writeA, 0, 0xd4, jump, 9, 0x10}, []uint8{0x04}},
		"decimal subtraction": {[]uint8{0xf8, 0x38, 0xa9, 0x12, 0xe9, 0x21, writeA, 0, 0xd4, jump, 9, 0x10}, []uint8{0x91}},
		"a loop": {
			[]uint8{0xa2, 0x03, 0x8e, 0, 0xd4, 0xca, 0xd0, 0xfa, jump, 8, 0x10}, []uint8{3, 2, 1},
		},
		"a function and the stack": {
			[]uint8{0x20, 9, 0x10, writeA, 0, 0xd4, jump, 6, 0x10, 0xa9, 0x55, 0x48, 0xa9, 0, 0x68, 0x60}, []uint8{0x55},
		},
		"an instruction that writes two times": {[]uint8{0xa9, 7, 0xee, 0, 0xd4, jump, 5, 0x10}, []uint8{0, 1}},
		"an instruction without documentation": {
			[]uint8{0xa9, 0x40, 0x85, 0x20, 0x07, 0x20, 0xa5, 0x20, writeA, 0, 0xd4, jump, 11, 0x10}, []uint8{0x80},
		},
	} {
		if got, err := run(t, 500, c.program...); err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %x and the error %v, want %x", name, got, err, c.want)
		}
	}
}

// TestHalt runs an instruction that stops the processor.
func TestHalt(t *testing.T) {
	if _, err := run(t, 100, 0xea, 0x02); err == nil || !strings.Contains(err.Error(), "$02 at the address $1001") {
		t.Errorf("got the error %v", err)
	}
}

// TestTimer counts the interrupts of a timer with a period of 1000 cycles.
func TestTimer(t *testing.T) {
	program := []uint8{
		0xa9, 0x20, 0x8d, 0x14, 0x03, 0xa9, 0x10, 0x8d, 0x15, 0x03, // The address of the interrupt function.
		0xa9, 0xe7, 0x8d, 0x04, 0xdc, 0xa9, 0x03, 0x8d, 0x05, 0xdc, // The period.
		0xa9, 0x81, 0x8d, 0x0d, 0xdc, 0x8d, 0x0e, 0xdc, 0x58, jump, 29, 0x10,
		0x8d, 0, 0xd4, 0x4c, 0x31, 0xea,
	}
	got, err := run(t, 20500, program...)
	if err != nil || len(got) != 20 {
		t.Errorf("got %d interrupts and the error %v, want 20", len(got), err)
	}
}

// TestAddresses adds sound chips at correct and incorrect addresses.
func TestAddresses(t *testing.T) {
	for address, isCorrect := range map[uint16]bool{
		0xd420: true, 0xd7e0: true, 0xde00: true, 0xdfe0: true, 0xd800: false, 0xd000: false, 0xc420: false,
	} {
		m := New(NTSC, ROM{})
		if err := m.AddChip(&recorder{}, 0); err != nil {
			t.Fatal(err)
		}
		if err := m.AddChip(&recorder{}, address); (err == nil) != isCorrect {
			t.Errorf("address %x: got the error %v", address, err)
		}
	}
}

// BenchmarkRun measures the time for one second of a program that has no wait time and has interrupts from the video chip.
func BenchmarkRun(b *testing.B) {
	m := New(PAL, ROM{})
	if err := m.AddChip(&recorder{}, 0); err != nil {
		b.Fatal(err)
	}
	copy(m.RAM()[0x1000:], []uint8{0xe8, 0xbd, 0x00, 0x20, 0x7d, 0x00, 0x21, 0x9d, 0x00, 0x22, jump, 0x00, 0x10})
	m.Start(0x1000)
	for b.Loop() {
		if _, err := m.Run(int(PAL.ClockRate())); err != nil {
			b.Fatal(err)
		}
	}
}
