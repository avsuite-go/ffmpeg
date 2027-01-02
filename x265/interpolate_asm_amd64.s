// Assembly code for the x265 encoder: the pixels at positions between the pixels
// Copyright (C) 2013-2020 MulticoreWare, Inc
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

// The functions agree with those in common/x86/ipfilter8.asm in x265 4.2, commit e444744c.

//go:build !purego

#include "textflag.h"

// The order of the samples for each pair of factors. An element has 32 bytes.
DATA pairOrders<>+0(SB)/8, $0x0403030202010100
DATA pairOrders<>+8(SB)/8, $0x0807070606050504
DATA pairOrders<>+16(SB)/8, $0x0403030202010100
DATA pairOrders<>+24(SB)/8, $0x0807070606050504
DATA pairOrders<>+32(SB)/8, $0x0605050404030302
DATA pairOrders<>+40(SB)/8, $0x0A09090808070706
DATA pairOrders<>+48(SB)/8, $0x0605050404030302
DATA pairOrders<>+56(SB)/8, $0x0A09090808070706
DATA pairOrders<>+64(SB)/8, $0x0807070606050504
DATA pairOrders<>+72(SB)/8, $0x0C0B0B0A0A090908
DATA pairOrders<>+80(SB)/8, $0x0807070606050504
DATA pairOrders<>+88(SB)/8, $0x0C0B0B0A0A090908
DATA pairOrders<>+96(SB)/8, $0x0A09090808070706
DATA pairOrders<>+104(SB)/8, $0x0E0D0D0C0C0B0B0A
DATA pairOrders<>+112(SB)/8, $0x0A09090808070706
DATA pairOrders<>+120(SB)/8, $0x0E0D0D0C0C0B0B0A
GLOBL pairOrders<>(SB), RODATA|NOPTR, $128

// The instruction VPMULHRSW and this factor give the division by 64 with rounding.
DATA divide64<>+0(SB)/8, $0x0200020002000200
DATA divide64<>+8(SB)/8, $0x0200020002000200
DATA divide64<>+16(SB)/8, $0x0200020002000200
DATA divide64<>+24(SB)/8, $0x0200020002000200
GLOBL divide64<>(SB), RODATA|NOPTR, $32

// The value for the rounding after the two filters.
DATA half4096<>+0(SB)/8, $0x0000080000000800
DATA half4096<>+8(SB)/8, $0x0000080000000800
DATA half4096<>+16(SB)/8, $0x0000080000000800
DATA half4096<>+24(SB)/8, $0x0000080000000800
GLOBL half4096<>(SB), RODATA|NOPTR, $32

// FILTERARGUMENTS gets the parameters that all functions share. The distances become numbers of bytes.
#define FILTERARGUMENTS \
	MOVQ dst+0(FP), DI       \
	MOVQ strideD+8(FP), R8   \
	MOVQ src+16(FP), SI      \
	MOVQ strideS+24(FP), R9  \
	MOVQ width+32(FP), BX    \
	MOVQ height+40(FP), CX   \
	MOVQ filter+48(FP), R10  \
	MOVQ words+56(FP), R11

// COLUMNARGUMENTS gets the parameters of a vertical filter.
#define COLUMNARGUMENTS \
	MOVQ dst+0(FP), DI      \
	MOVQ strideD+8(FP), R8  \
	MOVQ src+16(FP), SI     \
	MOVQ strideS+24(FP), R9 \
	MOVQ height+32(FP), CX  \
	MOVQ filter+40(FP), R10

// ROWSUM multiplies the samples in S by the eight factors of a horizontal filter. The samples start three columns before the output.
#define ROWSUM(S, OUT, T) \
	VPSHUFB    Y8, S, OUT    \
	VPSHUFB    Y9, S, T      \
	VPMADDUBSW Y4, OUT, OUT  \
	VPMADDUBSW Y5, T, T      \
	VPADDW     T, OUT, OUT   \
	VPSHUFB    Y10, S, T     \
	VPMADDUBSW Y6, T, T      \
	VPADDW     T, OUT, OUT   \
	VPSHUFB    Y11, S, T     \
	VPMADDUBSW Y7, T, T      \
	VPADDW     T, OUT, OUT

// SHORTROWSUM does the same for a filter with four factors. The samples start one column before the output.
#define SHORTROWSUM(S, OUT, T) \
	VPSHUFB    Y8, S, OUT    \
	VPSHUFB    Y9, S, T      \
	VPMADDUBSW Y5, OUT, OUT  \
	VPMADDUBSW Y6, T, T      \
	VPADDW     T, OUT, OUT

// ROWS makes the loops of a horizontal filter for each width.
//
//	before: The number of columns before the output that the filter needs.
//	SUM: The macro that multiplies the samples.
#define ROWS(before, SUM) \
	CMPQ BX, $8             \
	JEQ  row8               \
	JGT  wide               \
row4:                      \
	VMOVDQU    -before(SI), X0 \
	SUM(Y0, Y1, Y2)         \
	TESTQ      R11, R11     \
	JNE        words4       \
	VPMULHRSW  X12, X1, X1  \
	VPACKUSWB  X1, X1, X1   \
	VMOVD      X1, (DI)     \
	JMP        next4        \
words4:                    \
	VMOVQ X1, (DI)          \
next4:                     \
	ADDQ R9, SI             \
	ADDQ R8, DI             \
	DECQ CX                 \
	JNE  row4               \
	VZEROUPPER              \
	RET                     \
row8:                      \
	VMOVDQU    -before(SI), X0 \
	SUM(Y0, Y1, Y2)         \
	TESTQ      R11, R11     \
	JNE        words8       \
	VPMULHRSW  X12, X1, X1  \
	VPACKUSWB  X1, X1, X1   \
	VMOVQ      X1, (DI)     \
	JMP        next8        \
words8:                    \
	VMOVDQU X1, (DI)        \
next8:                     \
	ADDQ R9, SI             \
	ADDQ R8, DI             \
	DECQ CX                 \
	JNE  row8               \
	VZEROUPPER              \
	RET                     \
wide:                      \
	XORQ  AX, AX            \
	TESTQ R11, R11          \
	JNE   wordsWide         \
bytes16:                   \
	VMOVDQU      -before(SI)(AX*1), X0             \
	VINSERTI128  $1, (8-before)(SI)(AX*1), Y0, Y0  \
	SUM(Y0, Y1, Y2)         \
	VPMULHRSW    Y12, Y1, Y1 \
	VEXTRACTI128 $1, Y1, X2 \
	VPACKUSWB    X2, X1, X1 \
	VMOVDQU      X1, (DI)(AX*1) \
	ADDQ         $16, AX    \
	CMPQ         AX, BX     \
	JLT          bytes16    \
	JMP          nextWide   \
wordsWide:                 \
	VMOVDQU      -before(SI)(AX*1), X0             \
	VINSERTI128  $1, (8-before)(SI)(AX*1), Y0, Y0  \
	SUM(Y0, Y1, Y2)         \
	VMOVDQU      Y1, (DI)(AX*2) \
	ADDQ         $16, AX    \
	CMPQ         AX, BX     \
	JLT          wordsWide  \
nextWide:                  \
	ADDQ R9, SI             \
	ADDQ R8, DI             \
	DECQ CX                 \
	JNE  wide               \
	VZEROUPPER              \
	RET

// COLUMNSUM multiplies pairs of rows by the eight factors of a vertical filter.
#define COLUMNSUM(P0, P1, P2, P3, MULTIPLY, ADD, OUT, T) \
	MULTIPLY Y8, P0, OUT  \
	MULTIPLY Y9, P1, T    \
	ADD      T, OUT, OUT  \
	MULTIPLY Y10, P2, T   \
	ADD      T, OUT, OUT  \
	MULTIPLY Y11, P3, T   \
	ADD      T, OUT, OUT

// NEXTPAIR reads the next row, and joins its values with the values of the row before it in Y12.
#define NEXTPAIR(LOAD, UNPACK, P) \
	LOAD((SI), X13, Y13)   \
	ADDQ   R9, SI          \
	UNPACK Y13, Y12, P     \
	VMOVDQA Y13, Y12

// COLUMNS makes the loop of a vertical filter with eight factors. It calculates two rows in each step.
#define COLUMNS(LOAD, UNPACK, MULTIPLY, ADD, STORE) \
	LOAD((SI), X12, Y12)   \
	ADDQ R9, SI            \
	NEXTPAIR(LOAD, UNPACK, Y0) \
	NEXTPAIR(LOAD, UNPACK, Y1) \
	NEXTPAIR(LOAD, UNPACK, Y2) \
	NEXTPAIR(LOAD, UNPACK, Y3) \
	NEXTPAIR(LOAD, UNPACK, Y4) \
	NEXTPAIR(LOAD, UNPACK, Y5) \
loop:                     \
	NEXTPAIR(LOAD, UNPACK, Y6) \
	NEXTPAIR(LOAD, UNPACK, Y7) \
	COLUMNSUM(Y0, Y2, Y4, Y6, MULTIPLY, ADD, Y14, Y15) \
	STORE((DI), X14, Y14, X15)   \
	COLUMNSUM(Y1, Y3, Y5, Y7, MULTIPLY, ADD, Y14, Y15) \
	STORE((DI)(R8*1), X14, Y14, X15) \
	VMOVDQA Y2, Y0         \
	VMOVDQA Y3, Y1         \
	VMOVDQA Y4, Y2         \
	VMOVDQA Y5, Y3         \
	VMOVDQA Y6, Y4         \
	VMOVDQA Y7, Y5         \
	LEAQ    (DI)(R8*2), DI \
	SUBQ    $2, CX         \
	JNE     loop           \
	VZEROUPPER             \
	RET

// SHORTCOLUMNS makes the loop of a vertical filter with four factors.
#define SHORTCOLUMNS(LOAD, UNPACK, MULTIPLY, ADD, STORE) \
	LOAD((SI), X12, Y12)   \
	ADDQ R9, SI            \
	NEXTPAIR(LOAD, UNPACK, Y0) \
	NEXTPAIR(LOAD, UNPACK, Y1) \
loop:                     \
	NEXTPAIR(LOAD, UNPACK, Y2) \
	NEXTPAIR(LOAD, UNPACK, Y3) \
	MULTIPLY Y9, Y0, Y14   \
	MULTIPLY Y10, Y2, Y15  \
	ADD      Y15, Y14, Y14 \
	STORE((DI), X14, Y14, X15) \
	MULTIPLY Y9, Y1, Y14   \
	MULTIPLY Y10, Y3, Y15  \
	ADD      Y15, Y14, Y14 \
	STORE((DI)(R8*1), X14, Y14, X15) \
	VMOVDQA Y2, Y0         \
	VMOVDQA Y3, Y1         \
	LEAQ    (DI)(R8*2), DI \
	SUBQ    $2, CX         \
	JNE     loop           \
	VZEROUPPER             \
	RET

// These macros read one row. A half of the output for 8 or 16 values has a half of the row in its lower part.
#define LOADBYTES4(from, X, Y) VMOVD from, X
#define LOADBYTES8(from, X, Y) VMOVQ from, X
#define LOADFULL(from, X, Y) \
	VMOVDQU from, X     \
	VPERMQ  $0x50, Y, Y

// These macros write one row of sums after a vertical filter for pixels: as pixels, or with 16 bits.
#define BYTESTO4(to, X, Y, T) \
	VPMULHRSW divide64<>(SB), X, X \
	VPACKUSWB X, X, X \
	VMOVD     X, to
#define BYTESTO8(to, X, Y, T) \
	VPMULHRSW divide64<>(SB), X, X \
	VPACKUSWB X, X, X \
	VMOVQ     X, to
#define BYTESTO16(to, X, Y, T) \
	VPMULHRSW    divide64<>(SB), Y, Y \
	VEXTRACTI128 $1, Y, T \
	VPACKUSWB    T, X, X  \
	VMOVDQU      X, to
#define WORDSTO4(to, X, Y, T) VMOVQ X, to
#define WORDSTO8(to, X, Y, T) VMOVDQU X, to
#define WORDSTO16(to, X, Y, T) VMOVDQU Y, to

// These macros write one row of sums after the two filters: as pixels, or with 16 bits.
#define FINALBYTES4(to, X, Y, T) \
	VPADDD    half4096<>(SB), X, X \
	VPSRAD    $12, X, X   \
	VPACKSSDW X, X, X     \
	VPACKUSWB X, X, X     \
	VMOVD     X, to
#define FINALBYTES8(to, X, Y, T) \
	VPADDD       half4096<>(SB), Y, Y \
	VPSRAD       $12, Y, Y   \
	VEXTRACTI128 $1, Y, T    \
	VPACKSSDW    T, X, X     \
	VPACKUSWB    X, X, X     \
	VMOVQ        X, to
#define FINALWORDS4(to, X, Y, T) \
	VPSRAD    $6, X, X    \
	VPACKSSDW X, X, X     \
	VMOVQ     X, to
#define FINALWORDS8(to, X, Y, T) \
	VPSRAD       $6, Y, Y    \
	VEXTRACTI128 $1, Y, T    \
	VPACKSSDW    T, X, X     \
	VMOVDQU      X, to

// BYTEFACTORS reads the factors of a filter for the function VPMADDUBSW.
#define BYTEFACTORS(Y1, Y2, Y3, Y4) \
	VPBROADCASTW (R10), Y1  \
	VPBROADCASTW 2(R10), Y2 \
	VPBROADCASTW 4(R10), Y3 \
	VPBROADCASTW 6(R10), Y4

// WORDFACTORS reads the factors of a filter for the function VPMADDWD.
#define WORDFACTORS \
	VPMOVSXBW    (R10), X8    \
	VPERMQ       $0x44, Y8, Y8 \
	VPSHUFD      $0x55, Y8, Y9 \
	VPSHUFD      $0xAA, Y8, Y10 \
	VPSHUFD      $0xFF, Y8, Y11 \
	VPSHUFD      $0x00, Y8, Y8

// func filterRowsAsm(dst unsafe.Pointer, strideD int, src *uint8, strideS, width, height int, filter *interpolationFilter, words int)
TEXT ·filterRowsAsm(SB), NOSPLIT, $0-64
	FILTERARGUMENTS
	VPBROADCASTD divide64<>(SB), Y12
	BYTEFACTORS(Y4, Y5, Y6, Y7)
	VMOVDQU pairOrders<>(SB), Y8
	VMOVDQU pairOrders<>+32(SB), Y9
	VMOVDQU pairOrders<>+64(SB), Y10
	VMOVDQU pairOrders<>+96(SB), Y11
	ROWS(3, ROWSUM)

// func filterRowsShortAsm(dst unsafe.Pointer, strideD int, src *uint8, strideS, width, height int, filter *interpolationFilter, words int)
TEXT ·filterRowsShortAsm(SB), NOSPLIT, $0-64
	FILTERARGUMENTS
	VPBROADCASTD divide64<>(SB), Y12
	VPBROADCASTW 2(R10), Y5
	VPBROADCASTW 4(R10), Y6
	VMOVDQU      pairOrders<>(SB), Y8
	VMOVDQU      pairOrders<>+32(SB), Y9
	ROWS(1, SHORTROWSUM)

// func filterColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns4BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADBYTES4, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO4)

// func filterColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns4WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADBYTES4, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO4)

// func filterColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns8BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADBYTES8, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO8)

// func filterColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns8WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADBYTES8, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO8)

// func filterColumns16BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns16BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADFULL, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO16)

// func filterColumns16WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterColumns16WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	COLUMNS(LOADFULL, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO16)

// func filterShortColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns4BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADBYTES4, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO4)

// func filterShortColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns4WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADBYTES4, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO4)

// func filterShortColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns8BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADBYTES8, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO8)

// func filterShortColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns8WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADBYTES8, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO8)

// func filterShortColumns16BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns16BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADFULL, VPUNPCKLBW, VPMADDUBSW, VPADDW, BYTESTO16)

// func filterShortColumns16WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·filterShortColumns16WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	BYTEFACTORS(Y8, Y9, Y10, Y11)
	SHORTCOLUMNS(LOADFULL, VPUNPCKLBW, VPMADDUBSW, VPADDW, WORDSTO16)

// func finishColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishColumns4BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	COLUMNS(LOADBYTES8, VPUNPCKLWD, VPMADDWD, VPADDD, FINALBYTES4)

// func finishColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishColumns4WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	COLUMNS(LOADBYTES8, VPUNPCKLWD, VPMADDWD, VPADDD, FINALWORDS4)

// func finishColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishColumns8BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	COLUMNS(LOADFULL, VPUNPCKLWD, VPMADDWD, VPADDD, FINALBYTES8)

// func finishColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishColumns8WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	COLUMNS(LOADFULL, VPUNPCKLWD, VPMADDWD, VPADDD, FINALWORDS8)

// func finishShortColumns4BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishShortColumns4BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	SHORTCOLUMNS(LOADBYTES8, VPUNPCKLWD, VPMADDWD, VPADDD, FINALBYTES4)

// func finishShortColumns4WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishShortColumns4WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	SHORTCOLUMNS(LOADBYTES8, VPUNPCKLWD, VPMADDWD, VPADDD, FINALWORDS4)

// func finishShortColumns8BytesAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishShortColumns8BytesAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	SHORTCOLUMNS(LOADFULL, VPUNPCKLWD, VPMADDWD, VPADDD, FINALBYTES8)

// func finishShortColumns8WordsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, height int, filter *interpolationFilter)
TEXT ·finishShortColumns8WordsAsm(SB), NOSPLIT, $0-48
	COLUMNARGUMENTS
	WORDFACTORS
	SHORTCOLUMNS(LOADFULL, VPUNPCKLWD, VPMADDWD, VPADDD, FINALWORDS8)
