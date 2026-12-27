// VP9 video decoder: assembly code for the loop filter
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

// Ported from libavcodec/aarch64/vp9lpf_neon.S in FFmpeg 9.1.

//go:build ffasm && goexperiment.simd

#include "textflag.h"

// The assembler of Go does not have the next instructions. The parameters are the numbers of the registers. UABD writes the absolute
// differences of n and m to d.
#define UABD(m, n, d) WORD $(0x6e207400 | (m)<<16 | (n)<<5 | (d))
// USUBW subtracts the first 8 bytes of m from the words of d, and USUBW2 subtracts the last 8 bytes.
#define USUBW(m, d) WORD $(0x2e203000 | (m)<<16 | (d)<<5 | (d))
#define USUBW2(m, d) WORD $(0x6e203000 | (m)<<16 | (d)<<5 | (d))
// SQRSHRUN moves words to the right, with a round operation, and writes them as bytes to the first or the second half of d.
#define SQRSHRUN(shift, n, d) WORD $(0x2f008c00 | (16-(shift))<<16 | (n)<<5 | (d))
#define SQRSHRUN2(shift, n, d) WORD $(0x6f008c00 | (16-(shift))<<16 | (n)<<5 | (d))

// The positions of the parts of edgeLimits.
#define EDGE 0
#define INSIDE 16
#define HIGH 32
#define WIDTH4 48
#define WIDTH8 64
#define WIDTH16 80

// The registers V0 to V7 have the four lines before the edge and the four lines after it. These are the lines 4 to 11.
// The registers V8 to V15 have the lines 0 to 3 and 12 to 15.

// MORE changes V19 to the maximum of itself and the absolute differences of two registers.
#define MORE(a, b) \
	UABD(a, b, 20)               \
	VUMAX V20.B16, V19.B16, V19.B16

// TEST puts zero in R9 if all bits of a mask are zero.
#define TEST(mask) \
	VUMAXV mask.B16, V20 \
	VMOV   V20.B[0], R9

// The sum of samples is in V24 and V25.

// PLUS adds a line to the sum.
#define PLUS(line) \
	VUADDW line.B8, V24.H8, V24.H8   \
	VUADDW2 line.B16, V25.H8, V25.H8

// SMOOTH writes the mean value of 8 or 16 samples to the line at R5, but only where the mask is 1. The sum does not have the sample in
// the middle. Then it moves the sum by one sample, and R5 by one line.
#define SMOOTH(shift, mask, middle, add, remove) \
	VUADDW middle.B8, V24.H8, V26.H8   \
	VUADDW2 middle.B16, V25.H8, V27.H8 \
	SQRSHRUN(shift, 26, 28)            \
	SQRSHRUN2(shift, 27, 28)           \
	VLD1 (R5), [V29.B16]               \
	VBIT mask.B16, V28.B16, V29.B16    \
	VST1.P [V29.B16], (R5)(R1)         \
	PLUS(add)                          \
	USUBW(remove, 24)                  \
	USUBW2(remove, 25)

// TRANSPOSE_STEP is one step of TRANSPOSE for two registers.
#define TRANSPOSE_STEP(a, b, size, first, second) \
	VTRN1 b.size, a.size, first \
	VTRN2 b.size, a.size, second

// TRANSPOSE exchanges the rows and the columns of two blocks with 8 rows and 8 columns of bytes. The rows are in V0 to V7. The
// first block is in the first halves of the registers.
#define TRANSPOSE \
	TRANSPOSE_STEP(V0, V1, B16, V16.B16, V17.B16) \
	TRANSPOSE_STEP(V2, V3, B16, V18.B16, V19.B16) \
	TRANSPOSE_STEP(V4, V5, B16, V20.B16, V21.B16) \
	TRANSPOSE_STEP(V6, V7, B16, V22.B16, V23.B16) \
	TRANSPOSE_STEP(V16, V18, H8, V24.H8, V26.H8)  \
	TRANSPOSE_STEP(V17, V19, H8, V25.H8, V27.H8)  \
	TRANSPOSE_STEP(V20, V22, H8, V28.H8, V30.H8)  \
	TRANSPOSE_STEP(V21, V23, H8, V29.H8, V31.H8)  \
	TRANSPOSE_STEP(V24, V28, S4, V0.S4, V4.S4)    \
	TRANSPOSE_STEP(V25, V29, S4, V1.S4, V5.S4)    \
	TRANSPOSE_STEP(V26, V30, S4, V2.S4, V6.S4)    \
	TRANSPOSE_STEP(V27, V31, S4, V3.S4, V7.S4)

// COLUMNS reads or writes 8 samples of 16 rows. R3 is the address of the first row. The instruction gets the part of a register.
#define LOAD(part) VLD1.P (R3)(R4), part
#define STORE(part) VST1.P part, (R3)(R4)
#define COLUMNS(ONE) \
	ONE(V0.D[0]) \
	ONE(V1.D[0]) \
	ONE(V2.D[0]) \
	ONE(V3.D[0]) \
	ONE(V4.D[0]) \
	ONE(V5.D[0]) \
	ONE(V6.D[0]) \
	ONE(V7.D[0]) \
	ONE(V0.D[1]) \
	ONE(V1.D[1]) \
	ONE(V2.D[1]) \
	ONE(V3.D[1]) \
	ONE(V4.D[1]) \
	ONE(V5.D[1]) \
	ONE(V6.D[1]) \
	ONE(V7.D[1])

// READCOLUMNS changes 16 rows with 8 samples to 8 lines in the buffer at R6. R6 then is the end of these lines.
#define READCOLUMNS \
	COLUMNS(LOAD)                                           \
	TRANSPOSE                                               \
	VST1.P [V0.B16, V1.B16, V2.B16, V3.B16], 64(R6)         \
	VST1.P [V4.B16, V5.B16, V6.B16, V7.B16], 64(R6)

// WRITECOLUMNS is the opposite of READCOLUMNS.
#define WRITECOLUMNS \
	VLD1.P 64(R6), [V0.B16, V1.B16, V2.B16, V3.B16]         \
	VLD1.P 64(R6), [V4.B16, V5.B16, V6.B16, V7.B16]         \
	TRANSPOSE                                               \
	COLUMNS(STORE)

// filterLinesAsm filters the 16 samples of each line.
//
// R0 is the address of the first line after the edge, R1 is the distance between two lines, and R2 is the address of edgeLimits. The
// result in R8 is the number of samples at each side of the edge that can have new values. The function changes R5, R9 and all
// vectors.
TEXT filterLinesAsm<>(SB), NOSPLIT, $0-0
	MOVD $0, R8
	SUB  R1<<2, R0, R5
	VLD1.P (R5)(R1), [V0.B16]
	VLD1.P (R5)(R1), [V1.B16]
	VLD1.P (R5)(R1), [V2.B16]
	VLD1.P (R5)(R1), [V3.B16]
	VLD1.P (R5)(R1), [V4.B16]
	VLD1.P (R5)(R1), [V5.B16]
	VLD1.P (R5)(R1), [V6.B16]
	VLD1.P (R5)(R1), [V7.B16]

	// V21 is the largest difference of the two samples at each side of the edge. V16 is the mask of the lines to filter.
	UABD(2, 3, 19)
	MORE(5, 4)
	VMOV V19.B16, V21.B16
	MORE(0, 1)
	MORE(1, 2)
	MORE(6, 5)
	MORE(7, 6)
	UABD(3, 4, 22)
	UABD(2, 5, 23)
	VUSHR $1, V23.B16, V23.B16
	VUQADD V22.B16, V22.B16, V22.B16
	VUQADD V23.B16, V22.B16, V22.B16
	FMOVQ INSIDE(R2), F24
	FMOVQ EDGE(R2), F25
	FMOVQ WIDTH4(R2), F16
	VCMHS V19.B16, V24.B16, V24.B16
	VCMHS V22.B16, V25.B16, V25.B16
	VAND V24.B16, V16.B16, V16.B16
	VAND V25.B16, V16.B16, V16.B16
	TEST(V16)
	CBZ  R9, done
	MOVD $2, R8

	// V17 is the mask of the lines that are almost flat.
	VMOV V21.B16, V19.B16
	MORE(1, 3)
	MORE(0, 3)
	MORE(6, 4)
	MORE(7, 4)
	VMOVI $1, V18.B16
	FMOVQ WIDTH8(R2), F17
	VCMHS V19.B16, V18.B16, V19.B16
	VAND V16.B16, V17.B16, V17.B16
	VAND V19.B16, V17.B16, V17.B16
	VBIC V17.B16, V16.B16, V16.B16
	TEST(V16)
	CBZ  R9, flat

	// Change one or two samples at each side for the lines in V16. V21 is the mask of the lines without details at the edge.
	// A sample without its half range is a number with a sign. Then all results have the correct limits.
	FMOVQ HIGH(R2), F22
	VCMHS V21.B16, V22.B16, V21.B16
	VMOVI $128, V31.B16
	VEOR V31.B16, V2.B16, V22.B16
	VEOR V31.B16, V3.B16, V23.B16
	VEOR V31.B16, V4.B16, V24.B16
	VEOR V31.B16, V5.B16, V25.B16
	VSQSUB V25.B16, V22.B16, V26.B16
	VBIC V21.B16, V26.B16, V26.B16
	VSQSUB V23.B16, V24.B16, V27.B16
	VSQADD V27.B16, V26.B16, V26.B16
	VSQADD V27.B16, V26.B16, V26.B16
	VSQADD V27.B16, V26.B16, V26.B16
	VAND V16.B16, V26.B16, V26.B16
	VAND V16.B16, V21.B16, V21.B16

	// V27 is (V26+4)/8 and V28 is (V26+3)/8. The outer samples change by half of V27.
	VMOVI $4, V27.B16
	VMOVI $3, V28.B16
	VSQADD V27.B16, V26.B16, V27.B16
	VSQADD V28.B16, V26.B16, V28.B16
	VSSHR $3, V27.B16, V27.B16
	VSSHR $3, V28.B16, V28.B16
	VSQADD V28.B16, V23.B16, V23.B16
	VSQSUB V27.B16, V24.B16, V24.B16
	VSRSHR $1, V27.B16, V27.B16
	VAND V21.B16, V27.B16, V27.B16
	VSQADD V27.B16, V22.B16, V22.B16
	VSQSUB V27.B16, V25.B16, V25.B16
	VEOR V31.B16, V22.B16, V22.B16
	VEOR V31.B16, V23.B16, V23.B16
	VEOR V31.B16, V24.B16, V24.B16
	VEOR V31.B16, V25.B16, V25.B16
	SUB  R1<<1, R0, R5
	VST1.P [V22.B16], (R5)(R1)
	VST1.P [V23.B16], (R5)(R1)
	VST1.P [V24.B16], (R5)(R1)
	VST1.P [V25.B16], (R5)(R1)

flat:
	TEST(V17)
	CBZ  R9, done
	// V18 is the mask of the lines that are flat for 8 samples at each side.
	VMOVI $1, V22.B16
	FMOVQ WIDTH16(R2), F18
	VAND V17.B16, V18.B16, V18.B16
	TEST(V18)
	CBZ  R9, short
	SUB  R1<<3, R0, R5
	VLD1.P (R5)(R1), [V8.B16]
	VLD1.P (R5)(R1), [V9.B16]
	VLD1.P (R5)(R1), [V10.B16]
	VLD1.P (R5)(R1), [V11.B16]
	ADD  R1<<2, R0, R5
	VLD1.P (R5)(R1), [V12.B16]
	VLD1.P (R5)(R1), [V13.B16]
	VLD1.P (R5)(R1), [V14.B16]
	VLD1.P (R5)(R1), [V15.B16]
	UABD(8, 3, 19)
	MORE(9, 3)
	MORE(10, 3)
	MORE(11, 3)
	MORE(12, 4)
	MORE(13, 4)
	MORE(14, 4)
	MORE(15, 4)
	VCMHS V19.B16, V22.B16, V19.B16
	VAND V19.B16, V18.B16, V18.B16
	VBIC V18.B16, V17.B16, V17.B16 // The two masks do not have the same lines.
	TEST(V17)
	CBZ  R9, wide

short:
	MOVD $3, R8
	VUSHLL $1, V0.B8, V24.H8
	VUSHLL2 $1, V0.B16, V25.H8
	PLUS(V0)
	PLUS(V1)
	PLUS(V2)
	PLUS(V3)
	PLUS(V4)
	ADD  R1<<1, R1, R9
	SUB  R9, R0, R5
	SMOOTH(3, V17, V1, V5, 0)
	SMOOTH(3, V17, V2, V6, 0)
	SMOOTH(3, V17, V3, V7, 0)
	SMOOTH(3, V17, V4, V7, 1)
	SMOOTH(3, V17, V5, V7, 2)
	SMOOTH(3, V17, V6, V7, 3)
	TEST(V18)
	CBZ  R9, done

wide:
	// The registers still have the original samples.
	MOVD $7, R8
	VUSHLL $3, V8.B8, V24.H8
	VUSHLL2 $3, V8.B16, V25.H8
	USUBW(8, 24)
	USUBW2(8, 25)
	PLUS(V9)
	PLUS(V10)
	PLUS(V11)
	PLUS(V0)
	PLUS(V1)
	PLUS(V2)
	PLUS(V3)
	PLUS(V4)
	SUB  R1<<3, R0, R5
	ADD  R1, R5
	SMOOTH(4, V18, V9, V5, 8)
	SMOOTH(4, V18, V10, V6, 8)
	SMOOTH(4, V18, V11, V7, 8)
	SMOOTH(4, V18, V0, V12, 8)
	SMOOTH(4, V18, V1, V13, 8)
	SMOOTH(4, V18, V2, V14, 8)
	SMOOTH(4, V18, V3, V15, 8)
	SMOOTH(4, V18, V4, V15, 9)
	SMOOTH(4, V18, V5, V15, 10)
	SMOOTH(4, V18, V6, V15, 11)
	SMOOTH(4, V18, V7, V15, 0)
	SMOOTH(4, V18, V12, V15, 1)
	SMOOTH(4, V18, V13, V15, 2)
	SMOOTH(4, V18, V14, V15, 3)

done:
	RET

// func edgeBetweenRows(pix *uint8, stride int, limits *edgeLimits)
TEXT ·edgeBetweenRows(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD limits+16(FP), R2
	CALL filterLinesAsm<>(SB)
	RET

// func edgeBetweenColumns(pix *uint8, stride int, limits *edgeLimits, wide bool)
TEXT ·edgeBetweenColumns(SB), NOSPLIT, $256-25
	MOVD pix+0(FP), R7
	MOVD stride+8(FP), R4
	MOVD limits+16(FP), R2
	MOVBU wide+24(FP), R10
	// The buffer has 16 lines. If only 8 columns are necessary, it has the lines 4 to 11.
	CBNZ R10, read16
	MOVD $lines-192(SP), R6
	SUB  $4, R7, R3
	READCOLUMNS
	B    filter

read16:
	MOVD $lines-256(SP), R6
	SUB  $8, R7, R3
	READCOLUMNS
	MOVD R7, R3
	READCOLUMNS

filter:
	MOVD $lines-128(SP), R0
	MOVD $16, R1
	CALL filterLinesAsm<>(SB)
	CMP  $3, R8
	BHI  write16
	CBZ  R8, end
	MOVD $lines-192(SP), R6
	SUB  $4, R7, R3
	WRITECOLUMNS
end:
	RET

write16:
	MOVD $lines-256(SP), R6
	SUB  $8, R7, R3
	WRITECOLUMNS
	MOVD R7, R3
	WRITECOLUMNS
	RET
