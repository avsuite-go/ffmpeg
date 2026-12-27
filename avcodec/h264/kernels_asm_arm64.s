// H.264 video decoder: assembly code for samples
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

// The methods are from h264qpel_neon.S, h264cmc_neon.S, h264idct_neon.S and h264dsp_neon.S in libavcodec/aarch64 in FFmpeg 9.1.

//go:build ffasm && goexperiment.simd

#include "textflag.h"

// The assembler of Go does not have the next instructions. The parameters are the numbers of the registers.
//
// SQRSHRUN moves the words of n to the right, with a round operation, and limits them to bytes for the first or the second half of d.
#define SQRSHRUN(shift, n, d) WORD $(0x2f008c00 | (16-(shift))<<16 | (n)<<5 | (d))
#define SQRSHRUN2(shift, n, d) WORD $(0x6f008c00 | (16-(shift))<<16 | (n)<<5 | (d))
// SQRSHRN3 is SQRSHRUN for bytes with a sign and a shift of 3 bits.
#define SQRSHRN3(n, d) WORD $(0x0f0d9c00 | (n)<<5 | (d))
#define SQRSHRN3_2(n, d) WORD $(0x4f0d9c00 | (n)<<5 | (d))
// UABD writes the absolute differences of n and m to d.
#define UABD(m, n, d) WORD $(0x6e207400 | (m)<<16 | (n)<<5 | (d))
// USUBL writes the differences n-m of the first 8 bytes to the words of d. USUBL2 uses the last 8 bytes.
#define USUBL(m, n, d) WORD $(0x2e202000 | (m)<<16 | (n)<<5 | (d))
#define USUBL2(m, n, d) WORD $(0x6e202000 | (m)<<16 | (n)<<5 | (d))
// USUBW subtracts the first 8 bytes of m from the words of d. USUBW2 subtracts the last 8 bytes.
#define USUBW(m, d) WORD $(0x2e203000 | (m)<<16 | (d)<<5 | (d))
#define USUBW2(m, d) WORD $(0x6e203000 | (m)<<16 | (d)<<5 | (d))

// STORE writes one row of the output for a width: 16, 8, 4 or 2 samples.
#define STORE16(from) VST1.P [from.B16], (R0)(R2)
#define STORE8(from) VST1.P [from.B8], (R0)(R2)
#define STORE4(from) VST1.P from.S[0], (R0)(R2)
#define STORE2(from) VST1.P from.H[0], (R0)(R2)

// LOAD is the opposite. It reads from a different register, and goes to the next row.
#define LOAD16(from, stride, to) VLD1.P (from)(stride), [to.B16]
#define LOAD8(from, stride, to) VLD1.P (from)(stride), [to.B8]
#define LOAD4(from, stride, to) VLD1.P (from)(stride), to.S[0]
#define LOAD2(from, stride, to) VLD1.P (from)(stride), to.H[0]

// PARAMETERS reads the parameters of the functions for motion.
#define PARAMETERS \
	MOVD dst+0(FP), R0        \
	MOVD src+8(FP), R1        \
	MOVD dstStride+16(FP), R2 \
	MOVD srcStride+24(FP), R3 \
	MOVD width+32(FP), R4     \
	MOVD height+40(FP), R5

// SELECT goes to the loop for the width in R4.
#define SELECT(loop8, loop4, loop2) \
	CMP $8, R4 \
	BEQ loop8  \
	CMP $4, R4 \
	BEQ loop4  \
	BLT loop2

// NEXT goes to the next row.
#define NEXT(loop) \
	SUBS $1, R5 \
	BNE  loop   \
	RET

// FACTORS puts the factors 5 and 20 of the filter in registers.
#define FACTORS \
	VMOVI $5, V30.B16      \
	VMOVI $20, V31.B16     \
	VUXTL V30.B8, V30.H8   \
	VUXTL V31.B8, V31.H8

// TAPS applies the filter with the factors 1, -5, 20, 20, -5 and 1 to the samples in V0 to V5, for one half of the registers.
#define TAPS(half, UXTL, UADDW, to) \
	UXTL V0.half, to.H8           \
	UADDW V5.half, to.H8, to.H8   \
	UXTL V1.half, V6.H8           \
	UADDW V4.half, V6.H8, V6.H8   \
	UXTL V2.half, V7.H8           \
	UADDW V3.half, V7.H8, V7.H8   \
	VMLS V30.H8, V6.H8, to.H8     \
	VMLA V31.H8, V7.H8, to.H8
#define TAPS8 TAPS(B8, VUXTL, VUADDW, V16)
#define TAPS16 \
	TAPS8 \
	TAPS(B16, VUXTL2, VUADDW2, V17)

// SPREAD moves the samples after those in V0, one to five columns, to V1 to V5. V6 has the samples after the end of V0.
#define SPREAD \
	VEXT $1, V6.B16, V0.B16, V1.B16 \
	VEXT $2, V6.B16, V0.B16, V2.B16 \
	VEXT $3, V6.B16, V0.B16, V3.B16 \
	VEXT $4, V6.B16, V0.B16, V4.B16 \
	VEXT $5, V6.B16, V0.B16, V5.B16

// ROW16 and ROW8 apply the filter to one row. ROW16 does not read more than 21 samples. R7 is the sixth sample.
#define ROW16 \
	VLD1.P (R1)(R3), [V0.B16]        \
	VLD1.P (R7)(R3), [V6.B16]        \
	VEXT $11, V6.B16, V6.B16, V6.B16 \
	SPREAD                           \
	TAPS16
#define ROW8 \
	VLD1.P (R1)(R3), [V0.B16]        \
	SPREAD                           \
	TAPS8

// HORIZONTAL is the loop of horizontalAsm for up to 8 columns.
#define HORIZONTAL(loop, store) \
loop:                    \
	ROW8                 \
	SQRSHRUN(5, 16, 16)  \
	store(V16)           \
	NEXT(loop)

// COLUMN reads six rows. R1 goes to the next row.
#define COLUMN(load) \
	MOVD R1, R6         \
	load(R6, R3, V0)    \
	load(R6, R3, V1)    \
	load(R6, R3, V2)    \
	load(R6, R3, V3)    \
	load(R6, R3, V4)    \
	load(R6, R3, V5)    \
	ADD  R3, R1

// VERTICAL is the loop of verticalAsm for up to 8 columns.
#define VERTICAL(loop, store) \
loop:                    \
	COLUMN(LOAD8)        \
	TAPS8                \
	SQRSHRUN(5, 16, 16)  \
	store(V16)           \
	NEXT(loop)

// BOTH applies the filter to six rows of words. The sum of the products needs more than 16 bits. This order of additions and shifts
// gives the same result with 16 bits.
#define BOTH(a, b, c, d, e, f, to) \
	VADD f.H8, a.H8, to.H8      \
	VADD e.H8, b.H8, V6.H8      \
	VADD d.H8, c.H8, V7.H8      \
	VSUB V6.H8, to.H8, to.H8    \
	VSSHR $2, to.H8, to.H8      \
	VSQSUB V6.H8, to.H8, to.H8  \
	VSQADD V7.H8, to.H8, to.H8  \
	VSSHR $2, to.H8, to.H8      \
	VADD V7.H8, to.H8, to.H8

// BOTH8 is the second loop of bothAsm for up to 8 columns. The buffer at R8 has the words, with 16 bytes for each row.
#define BOTH8(loop, store) \
loop:                               \
	VLD1 (R8), [V0.H8, V1.H8, V2.H8, V3.H8] \
	ADD  $64, R8, R6                \
	VLD1 (R6), [V4.H8, V5.H8]       \
	ADD  $16, R8                    \
	BOTH(V0, V1, V2, V3, V4, V5, V16) \
	SQRSHRUN(6, 16, 16)             \
	store(V16)                      \
	NEXT(loop)

// COPY and MEAN are the loops of copyAsm and meanAsm.
#define COPY(loop, load, store) \
loop:                    \
	load(R1, R3, V0)     \
	store(V0)            \
	NEXT(loop)
#define MEAN(loop, load, store) \
loop:                    \
	load(R1, R3, V0)     \
	load(R6, R2, V1)     \
	VURHADD V1.B16, V0.B16, V0.B16 \
	store(V0)            \
	NEXT(loop)

// CHROMAROW calculates the horizontal mean of a row. V28 and V29 have the factors of two adjacent samples.
#define CHROMAROW(to) \
	VLD1.P (R1)(R3), [V2.B8]       \
	VLD1.P (R6)(R3), [V3.B8]       \
	VUMULL V28.B8, V2.B8, to.H8    \
	VUMLAL V29.B8, V3.B8, to.H8

// CHROMA is the loop of chromaAsm. V30 and V31 have the factors of two rows.
#define CHROMA(loop, store) \
loop:                               \
	CHROMAROW(V1)                   \
	VMUL V30.H8, V0.H8, V4.H8       \
	VMLA V31.H8, V1.H8, V4.H8       \
	SQRSHRUN(6, 4, 4)               \
	VMOV V1.B16, V0.B16             \
	store(V4)                       \
	NEXT(loop)

// The next macros are for the transforms. MINUS calculates a-b.
#define PLUS(b, a, to) VADD b.H8, a.H8, to.H8
#define MINUS(b, a, to) VSUB b.H8, a.H8, to.H8
#define SHIFT(count, a, to) VSSHR $count, a.H8, to.H8

// TRANSFORM8 applies the inverse transform to the columns of V0 to V7. The results are in V12, V14, V2, V4, V9, V6, V15 and V13.
#define TRANSFORM8 \
	PLUS(V4, V0, V8) \
	MINUS(V4, V0, V0) \
	SHIFT(1, V2, V9) \
	MINUS(V6, V9, V9) \
	SHIFT(1, V6, V6) \
	PLUS(V2, V6, V6) \
	PLUS(V6, V8, V10) \
	MINUS(V6, V8, V8) \
	PLUS(V9, V0, V11) \
	MINUS(V9, V0, V0) \
	MINUS(V3, V5, V2) \
	MINUS(V7, V2, V2) \
	SHIFT(1, V7, V4) \
	MINUS(V4, V2, V2) \
	PLUS(V7, V1, V4) \
	MINUS(V3, V4, V4) \
	SHIFT(1, V3, V6) \
	MINUS(V6, V4, V4) \
	MINUS(V1, V7, V6) \
	PLUS(V5, V6, V6) \
	SHIFT(1, V5, V9) \
	PLUS(V9, V6, V6) \
	PLUS(V5, V3, V9) \
	PLUS(V1, V9, V9) \
	SHIFT(1, V1, V1) \
	PLUS(V1, V9, V9) \
	SHIFT(2, V9, V1) \
	PLUS(V2, V1, V1) \
	SHIFT(2, V6, V3) \
	PLUS(V4, V3, V3) \
	SHIFT(2, V4, V5) \
	MINUS(V6, V5, V5) \
	SHIFT(2, V2, V7) \
	MINUS(V7, V9, V7) \
	PLUS(V7, V10, V12) \
	MINUS(V7, V10, V13) \
	PLUS(V5, V11, V14) \
	MINUS(V5, V11, V15) \
	PLUS(V3, V0, V2) \
	MINUS(V3, V0, V6) \
	PLUS(V1, V8, V4) \
	MINUS(V1, V8, V9)

// TRANSFORM4 applies the inverse transform to the columns of V0 to V3. It changes V4 to V7.
#define TRANSFORM4 \
	PLUS(V2, V0, V4) \
	MINUS(V2, V0, V5) \
	SHIFT(1, V1, V6) \
	MINUS(V3, V6, V6) \
	SHIFT(1, V3, V7) \
	PLUS(V1, V7, V7) \
	PLUS(V7, V4, V0) \
	PLUS(V6, V5, V1) \
	MINUS(V6, V5, V2) \
	MINUS(V7, V4, V3)

// TRANSPOSE_STEP is one step of a transposition for two registers.
#define TRANSPOSE_STEP(a, b, size, first, second) \
	VTRN1 b.size, a.size, first.size \
	VTRN2 b.size, a.size, second.size

// TRANSPOSE8 exchanges the rows and the columns of the results of TRANSFORM8. The output is in V0 to V7.
#define TRANSPOSE8 \
	TRANSPOSE_STEP(V12, V14, H8, V16, V17) \
	TRANSPOSE_STEP(V2, V4, H8, V18, V19)   \
	TRANSPOSE_STEP(V9, V6, H8, V20, V21)   \
	TRANSPOSE_STEP(V15, V13, H8, V22, V23) \
	TRANSPOSE_STEP(V16, V18, S4, V24, V26) \
	TRANSPOSE_STEP(V17, V19, S4, V25, V27) \
	TRANSPOSE_STEP(V20, V22, S4, V28, V30) \
	TRANSPOSE_STEP(V21, V23, S4, V29, V31) \
	TRANSPOSE_STEP(V24, V28, D2, V0, V4)   \
	TRANSPOSE_STEP(V25, V29, D2, V1, V5)   \
	TRANSPOSE_STEP(V26, V30, D2, V2, V6)   \
	TRANSPOSE_STEP(V27, V31, D2, V3, V7)

// READWORDS reads eight coefficients with 32 bits and changes them to words.
#define READWORDS(to) \
	VLD1.P 32(R3), [V20.S4, V21.S4]  \
	VSQXTN V20.S4, to.H4             \
	VSQXTN2 V21.S4, to.H8

// ADDROW8 adds a result to 8 samples.
#define ADDROW8(from) \
	VLD1 (R0), [V0.B8]                \
	VSSHR $6, from.H8, from.H8        \
	VUADDW V0.B8, from.H8, from.H8    \
	VSQXTUN from.H8, V0.B8            \
	VST1.P [V0.B8], (R0)(R1)

// ADDROW4 adds a result to 4 samples.
#define ADDROW4(from) \
	VLD1 (R0), V4.S[0]                \
	VSSHR $6, from.H8, from.H8        \
	VUADDW V4.B8, from.H8, from.H8    \
	VSQXTUN from.H8, V4.B8            \
	VST1.P V4.S[0], (R0)(R1)

// ADDMEAN is the loop of addMeanAsm.
#define ADDMEAN(loop, load, store) \
loop:                               \
	load(R3, R2, V0)                \
	VUQADD V1.B16, V0.B16, V0.B16   \
	VUQSUB V2.B16, V0.B16, V0.B16   \
	store(V0)                       \
	NEXT(loop)

// The next macros filter an edge. V0 to V5 are the samples p2, p1, p0, q0, q1 and q2, and R2 is the address of the thresholds.

// The positions of the bytes of four 32-bit strengths for 16 samples of luma, and for 8 samples of chroma.
DATA lumaStrengths<>+0(SB)/8, $0x0404040400000000
DATA lumaStrengths<>+8(SB)/8, $0x0C0C0C0C08080808
GLOBL lumaStrengths<>(SB), RODATA|NOPTR, $16
DATA chromaStrengths<>+0(SB)/8, $0x0C0C080804040000
DATA chromaStrengths<>+8(SB)/8, $0x0C0C080804040000
GLOBL chromaStrengths<>(SB), RODATA|NOPTR, $16

// FILTERMASK calculates the mask of the samples to filter in V16. V18 gets beta, and V17 gets the strength of each sample.
#define FILTERMASK(strengths) \
	MOVWU.P 4(R2), R9                 \
	VDUP R9, V19.B16                  \
	MOVWU.P 4(R2), R9                 \
	VDUP R9, V18.B16                  \
	VLD1 (R2), [V17.B16]              \
	MOVD $strengths<>(SB), R9         \
	VLD1 (R9), [V20.B16]              \
	VTBL V20.B16, [V17.B16], V17.B16  \
	UABD(2, 3, 20)                    \
	UABD(1, 2, 21)                    \
	UABD(4, 3, 22)                    \
	VCMHI V20.B16, V19.B16, V16.B16   \
	VCMHI V21.B16, V18.B16, V21.B16   \
	VCMHI V22.B16, V18.B16, V22.B16   \
	VAND V21.B16, V16.B16, V16.B16    \
	VAND V22.B16, V16.B16, V16.B16

// FILTERMIDDLE changes p0 in V2 and q0 in V3. V17 has the largest changes. p1 and q1 must have their original values.
#define FILTERMIDDLE \
	USUBL(2, 3, 20)                   \
	USUBL2(2, 3, 21)                  \
	VSHL $2, V20.H8, V20.H8           \
	VSHL $2, V21.H8, V21.H8           \
	VUADDW V1.B8, V20.H8, V20.H8      \
	VUADDW2 V1.B16, V21.H8, V21.H8    \
	USUBW(4, 20)                      \
	USUBW2(4, 21)                     \
	SQRSHRN3(20, 20)                  \
	SQRSHRN3_2(21, 20)                \
	VNEG V17.B16, V21.B16             \
	VSMIN V17.B16, V20.B16, V20.B16   \
	VSMAX V21.B16, V20.B16, V20.B16   \
	VMOVI $0, V22.B16                 \
	VNEG V20.B16, V21.B16             \
	VSMAX V22.B16, V20.B16, V20.B16   \
	VSMAX V22.B16, V21.B16, V21.B16   \
	VUQADD V20.B16, V2.B16, V2.B16    \
	VUQSUB V21.B16, V2.B16, V2.B16    \
	VUQSUB V20.B16, V3.B16, V3.B16    \
	VUQADD V21.B16, V3.B16, V3.B16

// FILTEROUTER calculates a new value for p1 or q1. V17 is the limit of the change, V23 is the mean of p0 and q0, and near is the mask of
// the positions. outer is p2 or q2.
#define FILTEROUTER(sample, outer, near, to) \
	VUHADD V23.B16, outer.B16, V24.B16    \
	VAND near.B16, V17.B16, V25.B16       \
	VUQSUB V25.B16, sample.B16, V26.B16   \
	VUQADD V25.B16, sample.B16, V27.B16   \
	VUMAX V26.B16, V24.B16, V24.B16       \
	VUMIN V27.B16, V24.B16, to.B16

// FILTERLUMA filters 16 positions of an edge. V28, V2, V3 and V29 get the new values of p1, p0, q0 and q1.
#define FILTERLUMA \
	FILTERMASK(lumaStrengths)            \
	VCMLT $0, V17.B16, V20.B16           \
	VBIC V20.B16, V16.B16, V16.B16       \
	VAND V16.B16, V17.B16, V17.B16       \
	UABD(0, 2, 20)                       \
	UABD(5, 3, 21)                       \
	VCMHI V20.B16, V18.B16, V20.B16      \
	VCMHI V21.B16, V18.B16, V21.B16      \
	VAND V16.B16, V20.B16, V6.B16        \
	VAND V16.B16, V21.B16, V7.B16        \
	VURHADD V3.B16, V2.B16, V23.B16      \
	FILTEROUTER(V1, V0, V6, V28)         \
	FILTEROUTER(V4, V5, V7, V29)         \
	VSUB V6.B16, V17.B16, V17.B16        \
	VSUB V7.B16, V17.B16, V17.B16        \
	FILTERMIDDLE

// FILTERCHROMA filters 8 positions of an edge of chroma. It changes only p0 and q0.
#define FILTERCHROMA \
	FILTERMASK(chromaStrengths)          \
	VMOVI $1, V20.B16                    \
	VADD V20.B16, V17.B16, V17.B16       \
	VAND V16.B16, V17.B16, V17.B16       \
	FILTERMIDDLE

// COLUMNS8 reads 8 samples of 8 rows to one half of V0 to V7. R3 is the address of the first row.
#define COLUMNS8(half) \
	VLD1.P (R3)(R1), V0.D[half] \
	VLD1.P (R3)(R1), V1.D[half] \
	VLD1.P (R3)(R1), V2.D[half] \
	VLD1.P (R3)(R1), V3.D[half] \
	VLD1.P (R3)(R1), V4.D[half] \
	VLD1.P (R3)(R1), V5.D[half] \
	VLD1.P (R3)(R1), V6.D[half] \
	VLD1.P (R3)(R1), V7.D[half]

// WRITEFOUR writes 4 samples to each of 4 rows.
#define WRITEFOUR(from) \
	VST1.P from.S[0], (R3)(R1) \
	VST1.P from.S[1], (R3)(R1) \
	VST1.P from.S[2], (R3)(R1) \
	VST1.P from.S[3], (R3)(R1)

// func horizontalAsm(dst, src *uint8, dstStride, srcStride, width, height int)
TEXT ·horizontalAsm(SB), NOSPLIT, $0-48
	PARAMETERS
	FACTORS
	SELECT(loop8, loop4, loop2)
	ADD  $5, R1, R7

loop16:
	ROW16
	SQRSHRUN(5, 16, 16)
	SQRSHRUN2(5, 17, 16)
	STORE16(V16)
	NEXT(loop16)
	HORIZONTAL(loop8, STORE8)
	HORIZONTAL(loop4, STORE4)
	HORIZONTAL(loop2, STORE2)

// func verticalAsm(dst, src *uint8, dstStride, srcStride, width, height int)
TEXT ·verticalAsm(SB), NOSPLIT, $0-48
	PARAMETERS
	FACTORS
	SELECT(loop8, loop4, loop2)

loop16:
	COLUMN(LOAD16)
	TAPS16
	SQRSHRUN(5, 16, 16)
	SQRSHRUN2(5, 17, 16)
	STORE16(V16)
	NEXT(loop16)
	VERTICAL(loop8, STORE8)
	VERTICAL(loop4, STORE4)
	VERTICAL(loop2, STORE2)

// func bothAsm(dst, src *uint8, dstStride, srcStride, width, height int)
//
// The buffer has the results of the horizontal filter: up to 21 rows with 16 words.
TEXT ·bothAsm(SB), NOSPLIT, $672-48
	PARAMETERS
	FACTORS
	ADD  $5, R1, R7
	ADD  $5, R5, R9
	MOVD $rows-672(SP), R8
	MOVD R8, R10
	CMP  $16, R4
	BLT  small

rows16:
	ROW16
	VST1.P [V16.H8, V17.H8], 32(R10)
	SUBS $1, R9
	BNE  rows16

loop16:
	MOVD R8, R6
	VLD1.P 64(R6), [V0.H8, V1.H8, V2.H8, V3.H8]
	VLD1.P 64(R6), [V18.H8, V19.H8, V20.H8, V21.H8]
	VLD1 (R6), [V22.H8, V23.H8, V24.H8, V25.H8]
	ADD  $32, R8
	BOTH(V0, V2, V18, V20, V22, V24, V16)
	BOTH(V1, V3, V19, V21, V23, V25, V17)
	SQRSHRUN(6, 16, 16)
	SQRSHRUN2(6, 17, 16)
	STORE16(V16)
	NEXT(loop16)

small:
	ROW8
	VST1.P [V16.H8], 16(R10)
	SUBS $1, R9
	BNE  small
	SELECT(loop8, loop4, loop2)
	BOTH8(loop8, STORE8)
	BOTH8(loop4, STORE4)
	BOTH8(loop2, STORE2)

// func copyAsm(dst, src *uint8, dstStride, srcStride, width, height int)
TEXT ·copyAsm(SB), NOSPLIT, $0-48
	PARAMETERS
	SELECT(loop8, loop4, loop2)
	COPY(loop16, LOAD16, STORE16)
	COPY(loop8, LOAD8, STORE8)
	COPY(loop4, LOAD4, STORE4)
	COPY(loop2, LOAD2, STORE2)

// func meanAsm(dst, src *uint8, dstStride, srcStride, width, height int)
TEXT ·meanAsm(SB), NOSPLIT, $0-48
	PARAMETERS
	MOVD R0, R6
	SELECT(loop8, loop4, loop2)
	MEAN(loop16, LOAD16, STORE16)
	MEAN(loop8, LOAD8, STORE8)
	MEAN(loop4, LOAD4, STORE4)
	MEAN(loop2, LOAD2, STORE2)

// func chromaAsm(dst, src *uint8, dstStride, srcStride, width, height, x, y int)
TEXT ·chromaAsm(SB), NOSPLIT, $0-64
	PARAMETERS
	ADD  $1, R1, R6
	MOVD x+48(FP), R9
	MOVD y+56(FP), R10
	MOVD $8, R11
	SUB  R9, R11, R12
	VDUP R12, V28.B16
	VDUP R9, V29.B16
	SUB  R10, R11, R12
	VDUP R12, V30.H8
	VDUP R10, V31.H8
	CHROMAROW(V0)
	SELECT(loop8, loop4, loop2)
	CHROMA(loop8, STORE8)
	CHROMA(loop4, STORE4)
	CHROMA(loop2, STORE2)

// func addTransform8Asm(pix *uint8, stride int, block *[64]int32)
TEXT ·addTransform8Asm(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD block+16(FP), R2
	MOVD R2, R3
	READWORDS(V0)
	READWORDS(V1)
	READWORDS(V2)
	READWORDS(V3)
	READWORDS(V4)
	READWORDS(V5)
	READWORDS(V6)
	READWORDS(V7)
	MOVD $32, R4 // This rounds all results.
	VMOVI $0, V8.B16
	VMOV R4, V8.H[0]
	PLUS(V8, V0, V0)
	TRANSFORM8
	TRANSPOSE8
	TRANSFORM8
	ADDROW8(V12)
	ADDROW8(V14)
	ADDROW8(V2)
	ADDROW8(V4)
	ADDROW8(V9)
	ADDROW8(V6)
	ADDROW8(V15)
	ADDROW8(V13)
	VMOVI $0, V0.B16
	VMOVI $0, V1.B16
	VMOVI $0, V2.B16
	VMOVI $0, V3.B16
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R2)
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R2)
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R2)
	VST1.P [V0.S4, V1.S4, V2.S4, V3.S4], 64(R2)
	RET

// func addTransform4Asm(pix *uint8, stride int, block *[16]int32)
TEXT ·addTransform4Asm(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD block+16(FP), R2
	VLD1 (R2), [V16.S4, V17.S4, V18.S4, V19.S4]
	VSQXTN V16.S4, V0.H4
	VSQXTN V17.S4, V1.H4
	VSQXTN V18.S4, V2.H4
	VSQXTN V19.S4, V3.H4
	MOVD $32, R4 // This rounds all results.
	VMOVI $0, V8.B16
	VMOV R4, V8.H[0]
	PLUS(V8, V0, V0)
	TRANSFORM4
	TRANSPOSE_STEP(V0, V1, H8, V4, V5)
	TRANSPOSE_STEP(V2, V3, H8, V6, V7)
	TRANSPOSE_STEP(V4, V6, S4, V0, V2)
	TRANSPOSE_STEP(V5, V7, S4, V1, V3)
	TRANSFORM4
	ADDROW4(V0)
	ADDROW4(V1)
	ADDROW4(V2)
	ADDROW4(V3)
	VMOVI $0, V0.B16
	VMOVI $0, V1.B16
	VMOVI $0, V2.B16
	VMOVI $0, V3.B16
	VST1 [V0.S4, V1.S4, V2.S4, V3.S4], (R2)
	RET

// func addMeanAsm(pix *uint8, stride, n int, more, less uint8)
TEXT ·addMeanAsm(SB), NOSPLIT, $0-26
	MOVD pix+0(FP), R0
	MOVD R0, R3
	MOVD stride+8(FP), R2
	MOVD n+16(FP), R5
	MOVBU more+24(FP), R6
	MOVBU less+25(FP), R7
	VDUP R6, V1.B16
	VDUP R7, V2.B16
	CMP  $8, R5
	BEQ  loop8
	ADDMEAN(loop4, LOAD4, STORE4)
	ADDMEAN(loop8, LOAD8, STORE8)

// func lumaBetweenRows(pix *uint8, stride int, l *limits)
TEXT ·lumaBetweenRows(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD l+16(FP), R2
	ADD  R1<<1, R1, R4
	SUB  R4, R0, R3
	ADD  R1, R3, R4
	VLD1.P (R3)(R1), [V0.B16]
	VLD1.P (R3)(R1), [V1.B16]
	VLD1.P (R3)(R1), [V2.B16]
	VLD1.P (R3)(R1), [V3.B16]
	VLD1.P (R3)(R1), [V4.B16]
	VLD1.P (R3)(R1), [V5.B16]
	FILTERLUMA
	VST1.P [V28.B16], (R4)(R1)
	VST1.P [V2.B16], (R4)(R1)
	VST1.P [V3.B16], (R4)(R1)
	VST1.P [V29.B16], (R4)(R1)
	RET

// func chromaBetweenRows(pix *uint8, stride int, l *limits)
TEXT ·chromaBetweenRows(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD l+16(FP), R2
	SUB  R1<<1, R0, R3
	ADD  R1, R3, R4
	VLD1.P (R3)(R1), [V1.B8]
	VLD1.P (R3)(R1), [V2.B8]
	VLD1.P (R3)(R1), [V3.B8]
	VLD1.P (R3)(R1), [V4.B8]
	FILTERCHROMA
	VST1.P [V2.B8], (R4)(R1)
	VST1.P [V3.B8], (R4)(R1)
	RET

// func lumaBetweenColumns(pix *uint8, stride int, l *limits)
TEXT ·lumaBetweenColumns(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD l+16(FP), R2
	SUB  $4, R0, R3
	COLUMNS8(0)
	COLUMNS8(1)
	// The filter uses the columns from 1 to 6. They go to V0 to V5.
	TRANSPOSE_STEP(V0, V1, B16, V16, V17)
	TRANSPOSE_STEP(V2, V3, B16, V18, V19)
	TRANSPOSE_STEP(V4, V5, B16, V20, V21)
	TRANSPOSE_STEP(V6, V7, B16, V22, V23)
	TRANSPOSE_STEP(V16, V18, H8, V24, V26)
	TRANSPOSE_STEP(V17, V19, H8, V25, V27)
	TRANSPOSE_STEP(V20, V22, H8, V28, V30)
	TRANSPOSE_STEP(V21, V23, H8, V29, V31)
	TRANSPOSE_STEP(V25, V29, S4, V0, V4)
	TRANSPOSE_STEP(V26, V30, S4, V1, V5)
	VTRN1 V31.S4, V27.S4, V2.S4
	VTRN2 V28.S4, V24.S4, V3.S4
	FILTERLUMA
	SUB  $2, R0, R3
	VZIP1 V2.B16, V28.B16, V16.B16
	VZIP2 V2.B16, V28.B16, V17.B16
	VZIP1 V29.B16, V3.B16, V18.B16
	VZIP2 V29.B16, V3.B16, V19.B16
	VZIP1 V18.H8, V16.H8, V20.H8
	VZIP2 V18.H8, V16.H8, V21.H8
	VZIP1 V19.H8, V17.H8, V22.H8
	VZIP2 V19.H8, V17.H8, V23.H8
	WRITEFOUR(V20)
	WRITEFOUR(V21)
	WRITEFOUR(V22)
	WRITEFOUR(V23)
	RET

// func chromaBetweenColumns(pix *uint8, stride int, l *limits)
TEXT ·chromaBetweenColumns(SB), NOSPLIT, $0-24
	MOVD pix+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD l+16(FP), R2
	SUB  $2, R0, R3
	VLD1.P (R3)(R1), V5.S[0]
	VLD1.P (R3)(R1), V6.S[0]
	VLD1.P (R3)(R1), V7.S[0]
	VLD1.P (R3)(R1), V16.S[0]
	VLD1.P (R3)(R1), V5.S[1]
	VLD1.P (R3)(R1), V6.S[1]
	VLD1.P (R3)(R1), V7.S[1]
	VLD1.P (R3)(R1), V16.S[1]
	TRANSPOSE_STEP(V5, V6, B16, V17, V18)
	TRANSPOSE_STEP(V7, V16, B16, V19, V20)
	TRANSPOSE_STEP(V17, V19, H8, V1, V3)
	TRANSPOSE_STEP(V18, V20, H8, V2, V4)
	FILTERCHROMA
	SUB  $1, R0, R3
	VZIP1 V3.B16, V2.B16, V2.B16
	VST1.P V2.H[0], (R3)(R1)
	VST1.P V2.H[1], (R3)(R1)
	VST1.P V2.H[2], (R3)(R1)
	VST1.P V2.H[3], (R3)(R1)
	VST1.P V2.H[4], (R3)(R1)
	VST1.P V2.H[5], (R3)(R1)
	VST1.P V2.H[6], (R3)(R1)
	VST1.P V2.H[7], (R3)(R1)
	RET
