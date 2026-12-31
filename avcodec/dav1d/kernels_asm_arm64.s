// dav1d, assembly code for the directional filter
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018-2021, Two Orioles, LLC
// The file COPYING has the licence.

// The method is from src/arm/64/cdef_tmpl.S in dav1d 1.x.

//go:build !purego

#include "textflag.h"

// CHANGE limits the difference between the samples at one side and the block. V5 gets the change, and V1 and V2 get the smallest and
// the largest samples. V0 is the block, V16 is the strength, and V7 is the negative shift.
#define CHANGE(from) \
	VLD1   (from), [V4.H8]        \
	VUMIN  V4.H8, V1.H8, V1.H8    \
	VSMAX  V4.H8, V2.H8, V2.H8    \
	VSUB   V0.H8, V4.H8, V5.H8    \
	VABS   V5.H8, V6.H8           \
	VUSHL  V7.H8, V6.H8, V6.H8    \
	VUQSUB V6.H8, V16.H8, V6.H8   \
	VNEG   V6.H8, V18.H8          \
	VSMIN  V6.H8, V5.H8, V5.H8    \
	VSMAX  V18.H8, V5.H8, V5.H8

// func filterAlongAsm(dst *uint8, stride int, src *int16, from int, taps *alongTap, count, width, height, size int)
TEXT ·filterAlongAsm(SB), NOSPLIT, $0-72
	MOVD dst+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD src+16(FP), R2
	MOVD from+24(FP), R3
	MOVD taps+32(FP), R4
	MOVD count+40(FP), R5
	MOVD width+48(FP), R6
	MOVD height+56(FP), R7
	MOVD size+64(FP), R8
	MUL  R8, R6 // The size of the output in a row: 4, 8 or 16 bytes.
row:
	VLD1 (R2), [V0.H8]
	VMOV V0.B16, V1.B16
	VMOV V0.B16, V2.B16
	VMOVI $0, V3.B16
	MOVD R4, R9
	MOVD R5, R10
tap:
	MOVD (R9), R11
	SUB  R11, R2, R13
	ADD  R2, R11
	MOVD 8(R9), R12
	NEG  R12, R12
	VDUP R12, V7.H8
	ADD  $16, R9, R12
	VLD1R (R12), [V16.H8]
	ADD  $18, R9, R12
	VLD1R (R12), [V17.H8]
	CHANGE(R11)
	VMLA V17.H8, V5.H8, V3.H8
	CHANGE(R13)
	VMLA V17.H8, V5.H8, V3.H8
	ADD  $24, R9
	SUBS $1, R10
	BNE  tap
	VSSHR $15, V3.H8, V4.H8
	VADD V4.H8, V3.H8, V3.H8
	VSRSHR $4, V3.H8, V3.H8
	VADD V3.H8, V0.H8, V0.H8
	VSMAX V1.H8, V0.H8, V0.H8
	VSMIN V2.H8, V0.H8, V0.H8
	CMP  $1, R8
	BNE  words
	VSQXTUN V0.H8, V0.B8
words:
	CMP  $8, R6
	BLT  store4
	BEQ  store8
	VST1.P [V0.B16], (R0)(R1)
	B    next
store4:
	VST1.P V0.S[0], (R0)(R1)
	B    next
store8:
	VST1.P [V0.B8], (R0)(R1)
next:
	ADD  R3, R2
	SUBS $1, R7
	BNE  row
	RET
