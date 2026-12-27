// VP9: assembly code for the interpolation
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

// Ported from libavcodec/aarch64/vp9mc_neon.S in FFmpeg 9.1.

//go:build ffasm && goexperiment.simd

#include "textflag.h"

// SQRSHRUN moves the values in register n to the right by 7 bits, with a round operation, and limits them to bytes for register d.
// The two macros write the first and the second half of the register. The assembler of Go does not have these instructions.
#define SQRSHRUN(n, d) WORD $(0x2f098c00 | (n)<<5 | (d))
#define SQRSHRUN2(n, d) WORD $(0x6f098c00 | (n)<<5 | (d))

// The next macros use these registers: R8 is the sample for the next tap, R9 is the distance between two taps. V16 to V23 have
// the taps.

// TAP_16 multiplies 16 samples with a tap and adds the products to low and high.
#define TAP_16(tap, low, high) \
	VLD1.P (R8)(R9), [V0.B16]    \
	VUXTL V0.B8, V1.H8           \
	VUXTL2 V0.B16, V2.H8         \
	VMLA V1.H8, tap.H8, low.H8   \
	VMLA V2.H8, tap.H8, high.H8

// TAP_8 is TAP_16 for 8 samples.
#define TAP_8(tap, low) \
	VLD1.P (R8)(R9), [V0.B8]     \
	VUXTL V0.B8, V1.H8           \
	VMLA V1.H8, tap.H8, low.H8

// FILTER_16 calculates 16 samples. The result is in V4.
//
// The sum of all products can be larger than 16 bits. The two sums here cannot, because each has only one of the two large taps in
// the middle.
#define FILTER_16 \
	MOVD R1, R8                 \
	VMOVI $0, V4.B16            \
	VMOVI $0, V5.B16            \
	VMOVI $0, V6.B16            \
	VMOVI $0, V7.B16            \
	TAP_16(V16, V4, V5)         \
	TAP_16(V17, V4, V5)         \
	TAP_16(V18, V6, V7)         \
	TAP_16(V19, V6, V7)         \
	TAP_16(V20, V4, V5)         \
	TAP_16(V21, V4, V5)         \
	TAP_16(V22, V6, V7)         \
	TAP_16(V23, V6, V7)         \
	VSQADD V6.H8, V4.H8, V4.H8  \
	VSQADD V7.H8, V5.H8, V5.H8  \
	SQRSHRUN(4, 4)              \
	SQRSHRUN2(5, 4)

// FILTER_8 is FILTER_16 for 8 samples.
#define FILTER_8 \
	MOVD R1, R8                 \
	VMOVI $0, V4.B16            \
	VMOVI $0, V6.B16            \
	TAP_8(V16, V4)              \
	TAP_8(V17, V4)              \
	TAP_8(V18, V6)              \
	TAP_8(V19, V6)              \
	TAP_8(V20, V4)              \
	TAP_8(V21, V4)              \
	TAP_8(V22, V6)              \
	TAP_8(V23, V6)              \
	VSQADD V6.H8, V4.H8, V4.H8  \
	SQRSHRUN(4, 4)

// TAPS puts a pair of taps from the filter at R6 in two registers.
#define TAPS(offset, a, b) \
	MOVB offset(R6), R10    \
	VDUP R10, a.H8          \
	MOVB offset+1(R6), R10  \
	VDUP R10, b.H8

// NEXT goes to the next row.
#define NEXT(loop) \
	ADD  R3, R1  \
	ADD  R2, R0  \
	SUBS $1, R5  \
	BNE  loop    \
	RET

// func filterColumnsAsm(dst, src *uint8, dstStride, srcStride, width, height int, f *tapPairs, mix bool)
TEXT ·filterColumnsAsm(SB), NOSPLIT, $0-57
	MOVD srcStride+24(FP), R9
	B    filterAsm<>(SB)

// func filterRowsAsm(dst, src *uint8, dstStride, srcStride, width, height int, f *tapPairs, mix bool)
TEXT ·filterRowsAsm(SB), NOSPLIT, $0-57
	MOVD $1, R9
	B    filterAsm<>(SB)

// filterAsm has the parameters of filterRowsAsm. R9 is the distance between the samples for two taps.
TEXT filterAsm<>(SB), NOSPLIT, $0-57
	MOVD dst+0(FP), R0
	MOVD src+8(FP), R1
	MOVD dstStride+16(FP), R2
	MOVD srcStride+24(FP), R3
	MOVD width+32(FP), R4
	MOVD height+40(FP), R5
	MOVD f+48(FP), R6
	MOVBU mix+56(FP), R7
	TAPS(0, V16, V17)
	TAPS(32, V18, V19)
	TAPS(64, V20, V21)
	TAPS(96, V22, V23)
	CMP  $16, R4
	BLT  small
	BEQ  row16
	SUB  $16, R2
	SUB  $16, R3

row32:
	FILTER_16
	CBZ  R7, store32
	VLD1 (R0), [V0.B16]
	VURHADD V0.B16, V4.B16, V4.B16
store32:
	VST1.P [V4.B16], 16(R0)
	ADD  $16, R1
	FILTER_16
	CBZ  R7, store32b
	VLD1 (R0), [V0.B16]
	VURHADD V0.B16, V4.B16, V4.B16
store32b:
	VST1 [V4.B16], (R0)
	NEXT(row32)

row16:
	FILTER_16
	CBZ  R7, store16
	VLD1 (R0), [V0.B16]
	VURHADD V0.B16, V4.B16, V4.B16
store16:
	VST1 [V4.B16], (R0)
	NEXT(row16)

small:
	CMP  $8, R4
	BLT  row4

row8:
	FILTER_8
	CBZ  R7, store8
	VLD1 (R0), [V0.B8]
	VURHADD V0.B8, V4.B8, V4.B8
store8:
	VST1 [V4.B8], (R0)
	NEXT(row8)

row4:
	FILTER_8
	CBZ  R7, store4
	VLD1 (R0), V0.S[0]
	VURHADD V0.B8, V4.B8, V4.B8
store4:
	VST1 V4.S[0], (R0)
	NEXT(row4)
