// HEVC inverse transforms: assembly code
// Copyright (C) 2012 - 2013 Guillaume Martres
// Copyright (C) 2012 - 2013 Mickael Raulet
// Copyright (C) 2012 - 2013 Gildas Cocherel
// Copyright (C) 2012 - 2013 Wassim Hamidouche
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

//go:build !purego && goexperiment.simd

#include "textflag.h"

// joinHalves puts the elements of the two halves of a part in turn.
DATA joinHalves<>+0(SB)/8, $0x0B0A030209080100
DATA joinHalves<>+8(SB)/8, $0x0F0E07060D0C0504
DATA joinHalves<>+16(SB)/8, $0x0B0A030209080100
DATA joinHalves<>+24(SB)/8, $0x0F0E07060D0C0504
GLOBL joinHalves<>(SB), RODATA|NOPTR, $32

// The numbers 1 and 64 for each pair.
DATA one<>+0(SB)/4, $1
GLOBL one<>(SB), RODATA|NOPTR, $4
DATA sumPair<>+0(SB)/4, $0x00400040
GLOBL sumPair<>(SB), RODATA|NOPTR, $4
DATA differencePair<>+0(SB)/4, $0xFFC00040
GLOBL differencePair<>(SB), RODATA|NOPTR, $4

// ROUNDING puts the half of the last bit in Y15 and the shift in X14. AX has the shift.
#define ROUNDING \
	VMOVD        AX, X14            \
	DECQ         AX                 \
	VMOVD        AX, X13            \
	VPBROADCASTD one<>(SB), Y15     \
	VPSLLD       X13, Y15, Y15

// PAIRS changes a vector with two rows to pairs of elements of the two rows.
#define PAIRS(Y) \
	VPERMQ  $0xD8, Y, Y               \
	VPSHUFB joinHalves<>(SB), Y, Y

// ODD calculates the odd part of row i and then two rows of the output from the even part E.
#define ODD(i, E, last) \
	VPMADDWD 64*(i)+128(SI), Y1, Y8 \
	VPMADDWD 64*(i)+160(SI), Y3, Y9 \
	VPADDD   Y9, Y8, Y8             \
	VPSUBD   Y8, E, last            \
	VPADDD   Y8, E, E               \
	VPSRAD   X14, last, last        \
	VPSRAD   X14, E, E

// PASS8 does one pass of the transform with 8 rows. Y0 to Y3 have the rows i and i+4. The output has the rows as columns.
#define PASS8 \
	PAIRS(Y0)                    \
	PAIRS(Y1)                    \
	PAIRS(Y2)                    \
	PAIRS(Y3)                    \
	VPMADDWD   (SI), Y0, Y4      \
	VPMADDWD   32(SI), Y0, Y5    \
	VPMADDWD   64(SI), Y2, Y8    \
	VPMADDWD   96(SI), Y2, Y9    \
	VPADDD     Y15, Y4, Y4       \
	VPADDD     Y15, Y5, Y5       \
	VPSUBD     Y8, Y4, Y7        \
	VPADDD     Y8, Y4, Y4        \
	VPSUBD     Y9, Y5, Y6        \
	VPADDD     Y9, Y5, Y5        \
	ODD(0, Y4, Y13)              \
	ODD(1, Y5, Y12)              \
	ODD(2, Y6, Y11)              \
	ODD(3, Y7, Y10)              \
	VPACKSSDW  Y6, Y4, Y4        \
	VPACKSSDW  Y7, Y5, Y5        \
	VPACKSSDW  Y12, Y10, Y10     \
	VPACKSSDW  Y13, Y11, Y11     \
	VPUNPCKLWD Y5, Y4, Y6        \
	VPUNPCKHWD Y5, Y4, Y7        \
	VPUNPCKLWD Y11, Y10, Y8      \
	VPUNPCKHWD Y11, Y10, Y9      \
	VPUNPCKLDQ Y7, Y6, Y4        \
	VPUNPCKHDQ Y7, Y6, Y5        \
	VPUNPCKLDQ Y9, Y8, Y10       \
	VPUNPCKHDQ Y9, Y8, Y11       \
	VPUNPCKLQDQ Y10, Y4, Y0      \
	VPUNPCKHQDQ Y10, Y4, Y1      \
	VPUNPCKLQDQ Y11, Y5, Y2      \
	VPUNPCKHQDQ Y11, Y5, Y3

// func invertEightAsm(block *int16, factors *[8]int32, shift uint)
TEXT ·invertEightAsm(SB), NOSPLIT, $0-24
	MOVQ         block+0(FP), DI
	MOVQ         factors+8(FP), SI
	VMOVDQU      (DI), X0
	VMOVDQU      16(DI), X1
	VMOVDQU      32(DI), X2
	VMOVDQU      48(DI), X3
	VINSERTI128  $1, 64(DI), Y0, Y0
	VINSERTI128  $1, 80(DI), Y1, Y1
	VINSERTI128  $1, 96(DI), Y2, Y2
	VINSERTI128  $1, 112(DI), Y3, Y3
	MOVQ         $7, AX
	ROUNDING
	PASS8
	MOVQ         shift+16(FP), AX
	ROUNDING
	PASS8
	VMOVDQU      X0, (DI)
	VMOVDQU      X1, 16(DI)
	VMOVDQU      X2, 32(DI)
	VMOVDQU      X3, 48(DI)
	VEXTRACTI128 $1, Y0, 64(DI)
	VEXTRACTI128 $1, Y1, 80(DI)
	VEXTRACTI128 $1, Y2, 96(DI)
	VEXTRACTI128 $1, Y3, 112(DI)
	VZEROUPPER
	RET

// ODDROW calculates the sum of all pairs with their factors for one row of the output. The result is in Y0 and Y1. R12 is the length
// of the pairs. The loop is not necessary if there are no pairs.
#define ODDROW(loop, done) \
	VPXOR        Y0, Y0, Y0        \
	VPXOR        Y1, Y1, Y1        \
	XORL         R14, R14          \
	CMPQ         R12, $0           \
	JEQ          done              \
loop:                              \
	VPBROADCASTD (DX)(R14*1), Y2   \
	VPMADDWD     (SI)(R14*1), Y2, Y3   \
	VPMADDWD     32(SI)(R14*1), Y2, Y4 \
	VPADDD       Y3, Y0, Y0        \
	VPADDD       Y4, Y1, Y1        \
	ADDQ         $64, R14          \
	CMPQ         R14, R12          \
	JNE          loop              \
done:

// func invertColumnsAsm(block, pairs *int16, sums *int32, factors *[8][16]int32, bits uint, count int, shift uint)
//
// DI is the address of the block, SI of the pairs, R8 of the sums and DX of the factors for the level. R9 is the distance between two
// rows, R10 is the end of the rows with coefficients, AX is the distance between two rows of the level and BX is half of its size.
TEXT ·invertColumnsAsm(SB), NOSPLIT, $0-56
	MOVQ         block+0(FP), DI
	MOVQ         pairs+8(FP), SI
	MOVQ         sums+16(FP), R8
	MOVQ         factors+24(FP), DX
	MOVQ         bits+32(FP), CX
	MOVQ         count+40(FP), R10
	MOVQ         $2, R9
	SHLQ         CX, R9
	SHLQ         CX, R10
	ADDQ         R10, R10
	MOVQ         shift+48(FP), AX
	ROUNDING

	// The first level has the first row and the row in the middle.
	MOVQ         R9, AX
	DECQ         CX
	SHLQ         CX, AX
	VMOVDQU      (DI), Y0
	VPXOR        Y1, Y1, Y1
	CMPQ         AX, R10
	JGE          first
	VMOVDQU      (DI)(AX*1), Y1
first:
	VPBROADCASTD sumPair<>(SB), Y4
	VPBROADCASTD differencePair<>(SB), Y5
	VPUNPCKLWD   Y1, Y0, Y2
	VPUNPCKHWD   Y1, Y0, Y3
	VPMADDWD     Y4, Y2, Y0
	VPMADDWD     Y4, Y3, Y1
	VPMADDWD     Y5, Y2, Y2
	VPMADDWD     Y5, Y3, Y3
	VMOVDQU      Y0, (R8)
	VMOVDQU      Y1, 32(R8)
	VMOVDQU      Y2, 64(R8)
	VMOVDQU      Y3, 96(R8)
	MOVQ         $2, BX

level:
	// Put the elements of the odd rows in pairs.
	SHRQ         $1, AX
	MOVQ         AX, R11
	XORL         R12, R12
	JMP          next
gather:
	VMOVDQU      (DI)(R11*1), Y0
	VPXOR        Y1, Y1, Y1
	LEAQ         (R11)(AX*2), R13
	CMPQ         R13, R10
	JGE          store
	VMOVDQU      (DI)(R13*1), Y1
store:
	VPUNPCKLWD   Y1, Y0, Y2
	VPUNPCKHWD   Y1, Y0, Y3
	VMOVDQU      Y2, (SI)(R12*1)
	VMOVDQU      Y3, 32(SI)(R12*1)
	ADDQ         $64, R12
	LEAQ         (R11)(AX*4), R11
next:
	CMPQ         R11, R10
	JLT          gather
	CMPQ         AX, R9
	JEQ          last

	// The sums of the level replace those of the previous level. R13 and R11 are the addresses of the first and the last row.
	MOVQ         R8, R13
	MOVQ         BX, R11
	SHLQ         $7, R11
	LEAQ         -64(R8)(R11*1), R11
	MOVQ         BX, CX
row:
	ODDROW(pair, added)
	VMOVDQU      (R13), Y2
	VMOVDQU      32(R13), Y3
	VPSUBD       Y0, Y2, Y4
	VPSUBD       Y1, Y3, Y5
	VPADDD       Y0, Y2, Y2
	VPADDD       Y1, Y3, Y3
	VMOVDQU      Y4, (R11)
	VMOVDQU      Y5, 32(R11)
	VMOVDQU      Y2, (R13)
	VMOVDQU      Y3, 32(R13)
	ADDQ         $64, R13
	SUBQ         $64, R11
	ADDQ         $4, DX
	DECQ         CX
	JNE          row
	SHLQ         $2, BX
	SUBQ         BX, DX
	SHRQ         $1, BX
	ADDQ         $512, DX
	JMP          level

last:
	// The last level writes the rows. DI and R11 are the addresses of the first and the last row.
	LEAQ         -1(BX)(BX*1), R11
	IMULQ        R9, R11
	ADDQ         DI, R11
lastRow:
	ODDROW(lastPair, lastAdded)
	VPADDD       (R8), Y15, Y2
	VPADDD       32(R8), Y15, Y3
	VPSUBD       Y0, Y2, Y4
	VPSUBD       Y1, Y3, Y5
	VPADDD       Y0, Y2, Y2
	VPADDD       Y1, Y3, Y3
	VPSRAD       X14, Y4, Y4
	VPSRAD       X14, Y5, Y5
	VPSRAD       X14, Y2, Y2
	VPSRAD       X14, Y3, Y3
	VPACKSSDW    Y5, Y4, Y4
	VPACKSSDW    Y3, Y2, Y2
	VMOVDQU      Y4, (R11)
	VMOVDQU      Y2, (DI)
	ADDQ         $64, R8
	ADDQ         R9, DI
	SUBQ         R9, R11
	ADDQ         $4, DX
	DECQ         BX
	JNE          lastRow
	VZEROUPPER
	RET

// HALVES puts a part of a row in the lower half of a vector and a part of another row in the upper half.
#define HALVES(first, second, Y, X) \
	VMOVDQU     first, X \
	VINSERTI128 $1, second, Y, Y

// JOIN puts the elements of A and B in turn. The first ones go to the last register, and the other ones go to A.
#define JOIN(low, high, A, B, to) \
	low  B, A, to \
	high B, A, A

// func flipAsm(dst, src *int16, size, columns int)
//
// DI and SI are the addresses of the output and the block. R9 is the distance between two rows and R8 is three times that distance.
// CX is the number of the columns that are not complete, and BX is the number of the other rows for the current columns.
TEXT ·flipAsm(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DI
	MOVQ src+8(FP), SI
	MOVQ size+16(FP), R9
	MOVQ columns+24(FP), CX
	MOVQ R9, R10
	ADDQ R9, R9
	LEAQ (R9)(R9*2), R8

columns:
	MOVQ R10, BX
	MOVQ SI, AX
	MOVQ DI, DX
rows:
	// Each vector has a part of row i and a part of row i+8.
	LEAQ (AX)(R9*4), R11
	LEAQ (AX)(R9*8), R12
	LEAQ (R11)(R9*8), R13
	HALVES((AX), (R12), Y0, X0)
	HALVES((AX)(R9*1), (R12)(R9*1), Y1, X1)
	HALVES((AX)(R9*2), (R12)(R9*2), Y2, X2)
	HALVES((AX)(R8*1), (R12)(R8*1), Y3, X3)
	HALVES((R11), (R13), Y4, X4)
	HALVES((R11)(R9*1), (R13)(R9*1), Y5, X5)
	HALVES((R11)(R9*2), (R13)(R9*2), Y6, X6)
	HALVES((R11)(R8*1), (R13)(R8*1), Y7, X7)
	JOIN(VPUNPCKLWD, VPUNPCKHWD, Y0, Y1, Y8)
	JOIN(VPUNPCKLWD, VPUNPCKHWD, Y2, Y3, Y9)
	JOIN(VPUNPCKLWD, VPUNPCKHWD, Y4, Y5, Y10)
	JOIN(VPUNPCKLWD, VPUNPCKHWD, Y6, Y7, Y11)
	JOIN(VPUNPCKLDQ, VPUNPCKHDQ, Y8, Y9, Y12)
	JOIN(VPUNPCKLDQ, VPUNPCKHDQ, Y10, Y11, Y13)
	JOIN(VPUNPCKLDQ, VPUNPCKHDQ, Y0, Y2, Y14)
	JOIN(VPUNPCKLDQ, VPUNPCKHDQ, Y4, Y6, Y15)
	JOIN(VPUNPCKLQDQ, VPUNPCKHQDQ, Y12, Y13, Y1)
	JOIN(VPUNPCKLQDQ, VPUNPCKHQDQ, Y8, Y10, Y2)
	JOIN(VPUNPCKLQDQ, VPUNPCKHQDQ, Y14, Y15, Y3)
	JOIN(VPUNPCKLQDQ, VPUNPCKHQDQ, Y0, Y4, Y5)
	LEAQ (DX)(R9*4), R11
	VMOVDQU Y1, (DX)
	VMOVDQU Y12, (DX)(R9*1)
	VMOVDQU Y2, (DX)(R9*2)
	VMOVDQU Y8, (DX)(R8*1)
	VMOVDQU Y3, (R11)
	VMOVDQU Y14, (R11)(R9*1)
	VMOVDQU Y5, (R11)(R9*2)
	VMOVDQU Y0, (R11)(R8*1)
	ADDQ $32, DX
	LEAQ (R12)(R9*8), AX
	SUBQ $16, BX
	JNE  rows
	ADDQ $16, SI
	LEAQ (DI)(R9*8), DI
	SUBQ $8, CX
	JGT  columns
	VZEROUPPER
	RET
