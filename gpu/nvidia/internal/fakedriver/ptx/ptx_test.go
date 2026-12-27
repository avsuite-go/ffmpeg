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

package ptx

import (
	"encoding/binary"
	"math"
	"testing"
)

// memory is a [Machine] for the test. A pixel of its texture has the position as its value.
type memory []byte

func (m memory) Memory(address uint64, size int) ([]byte, error) { return m[address:][:size], nil }

func (m memory) Sample(_ uint64, x, y float32, _ bool) ([4]uint32, error) {
	return [4]uint32{math.Float32bits(x), math.Float32bits(y)}, nil
}

// TestRun runs a program with a condition, a loop and a texture for each thread.
func TestRun(t *testing.T) {
	programs, err := Compile(`.version 4.2
.visible .entry sum(
	.param .align 8 .b8 sum_param_0[8]
)
{
	.reg .b32 	%r<9>;
	mov.u32 %r1, %tid.x;
	mov.u32 %r2, %ctaid.x;
	mov.u32 %r3, %ntid.x;
	mad.lo.s32 	%r4, %r2, %r3, %r1;
	mov.b32 	%r5, 0;
	mov.b32 	%r6, 0;
	setp.lt.s32 	%p1, %r4, 1; // The first thread has no loop.
	@%p1 bra 	$end;
$loop:
	add.s32 	%r5, %r5, 1;
	add.s32 	%r6, %r6, %r5;
	setp.ne.s32 	%p2, %r5, %r4;
	@%p2 bra 	$loop;
$end:
	cvt.rn.f32.s32 	%f1, %r6;
	add.f32 	%f2, %f1, 0f3F000000;
	tex.2d.v4.f32.f32 {%r7, %r8, %r9, %r10}, [%rd9, {%f2, %f1}];
	mov.b32 	%f3, %r7;
	cvt.rzi.u16.f32 	%rs1, %f3;
	ld.param.u64 	%rd1, [sum_param_0];
	mul.wide.s32 	%rd2, %r4, 2;
	add.s64 	%rd3, %rd1, %rd2;
	st.global.u16 	[%rd3+2], %rs1;
	ret;
}
`)
	if err != nil {
		t.Fatal(err)
	}
	m := make(memory, 32)
	if err := programs["sum"].Run(m, [2]int{2, 1}, [2]int{4, 1}, []byte{4, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	for i := range 8 {
		if got := binary.LittleEndian.Uint16(m[6+2*i:]); int(got) != i*(i+1)/2 {
			t.Errorf("the result of the thread %d is %d", i, got)
		}
	}
	if _, err := Compile(".visible .entry a(\n)\n{\n\trcp.f32 %f1, %f2;\n}"); err == nil {
		t.Error("an unknown instruction gives no error")
	}
}

// TestFMA examines sums for which two roundings give an incorrect result.
func TestFMA(t *testing.T) {
	for _, test := range [][4]float32{
		{1, 1, 1.5, 2.5},
		{0x1p-30, 0x1p-30, 1 + 0x1p-23, 1 + 0x1p-23},
		// The exact sum is a little more or a little less than the middle of two numbers.
		{0x1p-40, 0x1p-40, 1 + 0x1p-23, 1 + 0x1p-23},
		{1 + 0x1p-12, 1 + 0x1p-12, 0x1p-60, 1 + 0x1p-11 + 0x1p-23},
		{1 + 0x1p-12, 1 + 0x1p-12, -0x1p-60, 1 + 0x1p-11},
		{-1 - 0x1p-12, 1 + 0x1p-12, -0x1p-60, -1 - 0x1p-11 - 0x1p-23},
	} {
		if got := fma(test[0], test[1], test[2]); got != test[3] {
			t.Errorf("%v: the result is %x", test, got)
		}
	}
}
