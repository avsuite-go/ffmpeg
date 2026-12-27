// Assembly code for the picture scaler
// Copyright (C) 2001-2012 Michael Niedermayer <michaelni@gmx.at>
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

// The methods are from libswscale/aarch64/hscale.S and output.S in FFmpeg 9.1.

//go:build ffasm && goexperiment.simd

#include "textflag.h"

// SHORT multiplies the samples at two positions by four coefficients each. Each half of the result has the two parts of one sum.
// R2 is the list of the positions, R3 is the list of the coefficients, and R1 is the source.
#define SHORT(to) \
	MOVW.P 4(R2), R6              \
	ADD  R1, R6                   \
	VLD1 (R6), V0.S[0]            \
	MOVW.P 4(R2), R6              \
	ADD  R1, R6                   \
	VLD1 (R6), V0.S[1]            \
	VUXTL V0.B8, V0.H8            \
	VLD1.P 16(R3), [V1.H8]        \
	VSMULL V1.H4, V0.H4, V2.S4    \
	VSMULL2 V1.H8, V0.H8, V3.S4   \
	VADDP V3.S4, V2.S4, to.S4

// EIGHT multiplies the samples at one position by eight coefficients. The result has four parts of the sum.
#define EIGHT(to) \
	MOVW.P 4(R2), R6              \
	ADD  R1, R6                   \
	VLD1 (R6), [V0.B8]            \
	VUXTL V0.B8, V0.H8            \
	VLD1.P 16(R3), [V1.H8]        \
	VSMULL V1.H4, V0.H4, to.S4    \
	VSMLAL2 V1.H8, V0.H8, to.S4

// FOUR_SUMS calculates four sums from their parts.
#define FOUR_SUMS(a, b, c, d) \
	VADDP b.S4, a.S4, a.S4 \
	VADDP d.S4, c.S4, c.S4 \
	VADDP c.S4, a.S4, a.S4

// STORE moves the sums in V16 and V20 to the right and writes them.
#define STORE \
	VSSHL V31.S4, V16.S4, V16.S4 \
	VSSHL V31.S4, V20.S4, V20.S4 \
	VSQXTN V16.S4, V16.H4        \
	VSQXTN2 V20.S4, V16.H8       \
	VST1.P [V16.H8], 16(R0)

// ARGUMENTS puts the parameters of the functions for the width in registers.
#define ARGUMENTS \
	MOVD dst+0(FP), R0        \
	MOVD src+8(FP), R1        \
	MOVD positions+16(FP), R2 \
	MOVD filters+24(FP), R3   \
	MOVD groups+32(FP), R4    \
	MOVD shift+40(FP), R5     \
	NEG  R5, R5               \
	VDUP R5, V31.S4

// func scaleShortAsm(dst *int16, src *uint8, positions *int32, filters *int16, groups int, shift int)
TEXT ·scaleShortAsm(SB), NOSPLIT, $0-48
	ARGUMENTS
loop:
	SHORT(V16)
	SHORT(V17)
	SHORT(V20)
	SHORT(V21)
	VADDP V17.S4, V16.S4, V16.S4
	VADDP V21.S4, V20.S4, V20.S4
	STORE
	SUBS $1, R4
	BNE  loop
	RET

// func scaleEightAsm(dst *int16, src *uint8, positions *int32, filters *int16, groups int, shift int)
TEXT ·scaleEightAsm(SB), NOSPLIT, $0-48
	ARGUMENTS
loop:
	EIGHT(V16)
	EIGHT(V17)
	EIGHT(V18)
	EIGHT(V19)
	EIGHT(V20)
	EIGHT(V21)
	EIGHT(V22)
	EIGHT(V23)
	FOUR_SUMS(V16, V17, V18, V19)
	FOUR_SUMS(V20, V21, V22, V23)
	STORE
	SUBS $1, R4
	BNE  loop
	RET

// func mixBytesAsm(dst *uint8, lines *[]int16, filter *int16, bias *[8]int32, size, width, shift int)
TEXT ·mixBytesAsm(SB), NOSPLIT, $0-56
	MOVD dst+0(FP), R0
	MOVD lines+8(FP), R1
	MOVD filter+16(FP), R2
	MOVD bias+24(FP), R3
	MOVD size+32(FP), R4
	MOVD width+40(FP), R5
	MOVD shift+48(FP), R6
	NEG  R6, R6
	VDUP R6, V31.S4
	VLD1 (R3), [V29.S4, V30.S4]
	MOVD $0, R7 // The position in the rows, in bytes.
group:
	VMOV V29.B16, V16.B16
	VMOV V30.B16, V17.B16
	VMOV V29.B16, V18.B16
	VMOV V30.B16, V19.B16
	MOVD R1, R8
	MOVD R2, R9
	MOVD R4, R10
line:
	MOVD.P 24(R8), R11
	ADD  R7, R11
	VLD1 (R11), [V0.H8, V1.H8]
	VLD1R.P 2(R9), [V2.H8]
	VSMLAL V2.H4, V0.H4, V16.S4
	VSMLAL2 V2.H8, V0.H8, V17.S4
	VSMLAL V2.H4, V1.H4, V18.S4
	VSMLAL2 V2.H8, V1.H8, V19.S4
	SUBS $1, R10
	BNE  line
	VSSHL V31.S4, V16.S4, V16.S4
	VSSHL V31.S4, V17.S4, V17.S4
	VSSHL V31.S4, V18.S4, V18.S4
	VSSHL V31.S4, V19.S4, V19.S4
	VSQXTN V16.S4, V16.H4
	VSQXTN2 V17.S4, V16.H8
	VSQXTN V18.S4, V18.H4
	VSQXTN2 V19.S4, V18.H8
	VSQXTUN V16.H8, V16.B8
	VSQXTUN2 V18.H8, V16.B16
	VST1.P [V16.B16], 16(R0)
	ADD  $32, R7
	SUBS $16, R5
	BGT  group
	RET
