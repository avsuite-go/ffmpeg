// Assembly code for the x265 encoder: transforms and coefficients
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

// The functions agree with those in common/x86/dct8.asm and common/x86/pixel-util8.asm in x265 4.2, commit e444744c.

//go:build !purego

#include "textflag.h"

// PASS4 makes the transform of four rows with four values. The input and the output are in Y0. R8 has the factors, and X15 has the number of
// bits to remove.
//
// Parameters:
//   - round: The register with the value to add for the rounding.
#define PASS4(round) \
	VPSHUFD   $0xD8, Y0, Y0  \
	VPERMQ    $0xDD, Y0, Y1  \
	VPERMQ    $0x88, Y0, Y0  \
	VPMADDWD  (R8), Y0, Y2   \
	VPMADDWD  32(R8), Y1, Y3 \
	VPMADDWD  64(R8), Y0, Y0 \
	VPMADDWD  96(R8), Y1, Y1 \
	VPADDD    Y3, Y2, Y2     \
	VPADDD    Y1, Y0, Y0     \
	VPADDD    round, Y2, Y2  \
	VPADDD    round, Y0, Y0  \
	VPSRAD    X15, Y2, Y2    \
	VPSRAD    X15, Y0, Y0    \
	VPACKSSDW Y0, Y2, Y0

// ROUND makes the values for the rounding. The number of bits goes to X15 and the value to add goes to all elements of Y14.
//
// Parameters:
//   - shift: The register with the number of bits. The code uses AX and CX.
#define ROUND(shift) \
	MOVQ         shift, CX \
	MOVL         $1, AX    \
	SHLL         CX, AX    \
	SHRL         $1, AX    \
	VMOVD        AX, X14   \
	VMOVD        CX, X15   \
	VPBROADCASTD X14, Y14

// func forwardFourAsm(dst, src *int16, stride int, factors *[4][16]int16, first, second uint)
TEXT ·forwardFourAsm(SB), NOSPLIT, $0-48
	MOVQ        dst+0(FP), DI
	MOVQ        src+8(FP), SI
	MOVQ        stride+16(FP), R9
	MOVQ        factors+24(FP), R8
	MOVQ        first+32(FP), R10
	MOVQ        second+40(FP), R11
	ADDQ        R9, R9
	VMOVQ       (SI), X0
	VMOVHPS     (SI)(R9*1), X0, X0
	LEAQ        (SI)(R9*2), SI
	VMOVQ       (SI), X1
	VMOVHPS     (SI)(R9*1), X1, X1
	VINSERTI128 $1, X1, Y0, Y0
	ROUND(R10)
	PASS4(Y14)
	ROUND(R11)
	PASS4(Y14)
	VMOVDQU     Y0, (DI)
	VZEROUPPER
	RET

// SUM8 multiplies the pairs of values of eight rows by a row of the matrix. The pairs are in Y4 to Y7.
//
// Parameters:
//   - at: The position of the factors from R8.
//   - to, T: The output and a temporary register.
#define SUM8(at, to, T) \
	VPMADDWD at(R8), Y4, to   \
	VPMADDWD at+32(R8), Y5, T \
	VPADDD   T, to, to        \
	VPMADDWD at+64(R8), Y6, T \
	VPADDD   T, to, to        \
	VPMADDWD at+96(R8), Y7, T \
	VPADDD   T, to, to        \
	VPADDD   Y14, to, to      \
	VPSRAD   X15, to, to

// ROWS8 makes two rows of the output: a row of the first half and the same row of the second half.
//
// Parameters:
//   - at: The position of the factors for the first row.
//   - to: The output.
#define ROWS8(at, to) \
	SUM8(at, to, Y9)        \
	SUM8(at+512, Y8, Y9)    \
	VPACKSSDW Y8, to, to    \
	VPERMQ    $0xD8, to, to

// PASS8 makes the transform of eight rows with eight values. The register i of Y0 to Y3 has the rows i and i+4.
#define PASS8 \
	VPUNPCKLDQ Y2, Y0, Y8 \
	VPUNPCKHDQ Y2, Y0, Y9 \
	VPUNPCKLDQ Y3, Y1, Y0 \
	VPUNPCKHDQ Y3, Y1, Y1 \
	VPUNPCKLDQ Y0, Y8, Y4 \
	VPUNPCKHDQ Y0, Y8, Y5 \
	VPUNPCKLDQ Y1, Y9, Y6 \
	VPUNPCKHDQ Y1, Y9, Y7 \
	ROWS8(0, Y0)          \
	ROWS8(128, Y1)        \
	ROWS8(256, Y2)        \
	ROWS8(384, Y3)

// func forwardEightAsm(dst, src *int16, stride int, factors *[8][4][16]int16, first, second uint)
TEXT ·forwardEightAsm(SB), NOSPLIT, $0-48
	MOVQ         dst+0(FP), DI
	MOVQ         src+8(FP), SI
	MOVQ         stride+16(FP), R9
	MOVQ         factors+24(FP), R8
	MOVQ         first+32(FP), R10
	MOVQ         second+40(FP), R11
	ADDQ         R9, R9
	LEAQ         (R9)(R9*2), BX
	LEAQ         (SI)(R9*4), DX
	VMOVDQU      (SI), X0
	VMOVDQU      (SI)(R9*1), X1
	VMOVDQU      (SI)(R9*2), X2
	VMOVDQU      (SI)(BX*1), X3
	VINSERTI128  $1, (DX), Y0, Y0
	VINSERTI128  $1, (DX)(R9*1), Y1, Y1
	VINSERTI128  $1, (DX)(R9*2), Y2, Y2
	VINSERTI128  $1, (DX)(BX*1), Y3, Y3
	ROUND(R10)
	PASS8
	ROUND(R11)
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

// PAIRS reads two rows of 16 values and writes their values in turn. The values stay in their lanes.
//
// Parameters:
//   - A, B: The registers with the rows.
//   - L, H: The registers for the result.
//   - at: The position of the result from DX.
#define PAIRS(A, B, L, H, at) \
	VPUNPCKLWD B, A, L   \
	VPUNPCKHWD B, A, H   \
	VMOVDQU    L, at(DX) \
	VMOVDQU    H, at+32(DX)

// MATRIX calculates rows of the output from pairs of rows at R11. The output is at R13 and the factors are at R12.
//
// Parameters:
//   - count: The register with the number of rows. It is zero after this.
//   - stepD, stepF: The registers with the distances between the rows of the output and of the factors.
//   - length: The register with the number of pairs.
//   - row, pair: The names for the labels.
#define MATRIX(count, stepD, stepF, length, row, pair) \
row: \
	VMOVDQA      Y14, Y0           \
	VMOVDQA      Y14, Y1           \
	MOVQ         R11, DX           \
	XORQ         BX, BX            \
pair: \
	VPBROADCASTD (R12)(BX*4), Y3   \
	VPMADDWD     (DX), Y3, Y2      \
	VPMADDWD     32(DX), Y3, Y3    \
	VPADDD       Y2, Y0, Y0        \
	VPADDD       Y3, Y1, Y1        \
	ADDQ         $64, DX           \
	INCQ         BX                \
	CMPQ         BX, length        \
	JLT          pair              \
	VPSRAD       X15, Y0, Y0       \
	VPSRAD       X15, Y1, Y1       \
	VPACKSSDW    Y1, Y0, Y0        \
	VMOVDQU      Y0, (R13)         \
	ADDQ         stepD, R13        \
	ADDQ         stepF, R12        \
	DECQ         count             \
	JNE          row

// func forwardColumnsAsm(dst, src *int16, size int, shift uint, memory *int16, near, opposite *int32)
//
// SI is the address of the input, R8 is the distance between its rows, and R9 is the number of its rows. R11 is the address of the pairs.
TEXT ·forwardColumnsAsm(SB), NOSPLIT, $0-56
	MOVQ shift+24(FP), R10
	ROUND(R10)
	MOVQ src+8(FP), SI
	MOVQ size+16(FP), R9
	MOVQ memory+32(FP), R11
	LEAQ (R9)(R9*1), R8

	// Y4 gets the bits of the values that are too large for sums with 16 bits. The largest sum has size/2 values.
	MOVL         $65534, AX
	XORL         DX, DX
	DIVL         R9
	VMOVD        AX, X5
	VPBROADCASTW X5, Y5
	VPXOR        Y4, Y4, Y4
	MOVQ         SI, AX
	MOVQ         R9, CX
limit:
	VPABSW   (AX), Y0
	VPSUBUSW Y5, Y0, Y0
	VPOR     Y0, Y4, Y4
	ADDQ     R8, AX
	DECQ     CX
	JNE      limit
	VPTEST   Y4, Y4
	JNE      large

	// Each step divides the transform into an odd part, which is complete after one multiplication with a matrix, and an even part, which
	// is a smaller transform. R10 is the number of rows in the full output for each row of the current transform.
	MOVQ $1, R10
step:
	LEAQ  -1(R9), AX
	IMULQ R8, AX
	ADDQ  SI, AX
	MOVQ  R11, DX
	LEAQ  512(R11), DI
	MOVQ  R9, CX
	SHRQ  $2, CX
fold:
	VMOVDQU (SI), Y0
	VMOVDQU (SI)(R8*1), Y1
	VMOVDQU (AX), Y2
	SUBQ    R8, AX
	VMOVDQU (AX), Y3
	SUBQ    R8, AX
	LEAQ    (SI)(R8*2), SI
	VPSUBW  Y2, Y0, Y4
	VPSUBW  Y3, Y1, Y5
	VPADDW  Y2, Y0, Y0
	VPADDW  Y3, Y1, Y1
	PAIRS(Y4, Y5, Y6, Y7, 0)
	VMOVDQU Y0, (DI)
	VMOVDQU Y1, 32(DI)
	ADDQ    $64, DX
	ADDQ    $64, DI
	DECQ    CX
	JNE     fold

	// The odd rows. A row of the factors has 32 bytes, and the factors are for 32 rows.
	MOVQ  size+16(FP), AX
	ADDQ  AX, AX
	IMULQ R10, AX         // The distance to the first odd row of the output.
	MOVQ  $1024, CX
	MOVQ  R9, DX
	TZCNTQ DX, DX
	SHRXQ DX, CX, CX        // The distance to the first odd row of the factors.
	MOVQ  dst+0(FP), R13
	ADDQ  AX, R13
	MOVQ  near+40(FP), R12
	ADDQ  CX, R12
	ADDQ  AX, AX
	ADDQ  CX, CX
	MOVQ  R9, SI
	SHRQ  $1, SI
	MOVQ  R9, DI
	SHRQ  $2, DI
	MATRIX(SI, AX, CX, DI, odd, oddPair)
	LEAQ  512(R11), SI
	MOVQ  $32, R8
	ADDQ  R10, R10
	SHRQ  $1, R9
	CMPQ  R9, $2
	JGT   step

	// The last two rows are the sum and the difference of the remaining values.
	VMOVDQU (SI), Y0
	VMOVDQU 32(SI), Y1
	MOVQ    R11, DX
	PAIRS(Y0, Y1, Y2, Y3, 0)
	MOVQ    size+16(FP), AX
	IMULQ   AX, AX
	MOVQ    $512, CX
	MOVQ    dst+0(FP), R13
	MOVQ    near+40(FP), R12
	MOVQ    $2, SI
	MOVQ    $1, DI
	MATRIX(SI, AX, CX, DI, even, evenPair)
	VZEROUPPER
	RET

large:
	// Multiply all values with the full matrix. A pair has the values of two opposite rows, which have the same factors or opposite factors.
	LEAQ  -1(R9), AX
	IMULQ R8, AX
	ADDQ  SI, AX
	MOVQ  R11, DX
	MOVQ  R9, CX
	SHRQ  $1, CX
	MOVQ  CX, DI
opposite:
	VMOVDQU (SI), Y0
	VMOVDQU (AX), Y1
	PAIRS(Y0, Y1, Y2, Y3, 0)
	ADDQ    R8, SI
	SUBQ    R8, AX
	ADDQ    $64, DX
	DECQ    CX
	JNE     opposite

	// A row of the factors has 64 bytes. The even rows are first, and then the odd rows from another table.
	MOVQ R8, AX
	ADDQ AX, AX
	MOVQ $4096, CX
	TZCNTQ R9, DX
	SHRXQ DX, CX, CX
	MOVQ dst+0(FP), R13
	MOVQ opposite+48(FP), R12
	MOVQ DI, SI
	MATRIX(SI, AX, CX, DI, largeEven, largeEvenPair)
	MOVQ dst+0(FP), R13
	ADDQ R8, R13
	MOVQ opposite+48(FP), R12
	MOVQ CX, DX
	SHRQ $1, DX
	LEAQ 2048(R12)(DX*1), R12
	MOVQ DI, SI
	MATRIX(SI, AX, CX, DI, largeOdd, largeOddPair)
	VZEROUPPER
	RET

// PRODUCTS multiplies the sizes of eight coefficients by their factors.
//
// Parameters:
//   - at, atF: The positions of the coefficients from SI and of their factors from BX.
//   - C, P: The registers for the coefficients and for the products.
#define PRODUCTS(at, atF, C, P) \
	VPMOVSXWD at(SI), C     \
	VPABSD    C, P          \
	VPMULLD   atF(BX), P, P

// LEVELS changes eight products to levels without a sign. Y14 has the value to add and X15 has the number of bits to remove.
//
// Parameters:
//   - P, L: The registers with the products and for the levels.
#define LEVELS(P, L) \
	VPADDD Y14, P, L \
	VPSRAD X15, L, L

// ERRORS writes the rounding errors of eight levels. X13 has the number of bits to remove.
//
// Parameters:
//   - P, L: The registers with the products and with the levels. The products change.
//   - at: The position of the output from DX.
#define ERRORS(P, L, at) \
	VPSLLD  X15, L, Y8 \
	VPSUBD  Y8, P, P   \
	VPSRAD  X13, P, P  \
	VMOVDQU P, at(DX)

// PACK writes 16 levels to the address in DI, and subtracts the number of zeros from AX. Y12 is zero.
//
// Parameters:
//   - L, H: The registers with the levels. L changes.
#define PACK(L, H) \
	VPACKSSDW H, L, L     \
	VPERMQ    $0xD8, L, L \
	VMOVDQU   L, (DI)     \
	VPCMPEQW  Y12, L, L   \
	VPMOVMSKB L, R8       \
	POPCNTL   R8, R8      \
	SUBQ      R8, AX

// func quantizeAsm(levels *int16, deltas *int32, coefficients *int16, factors *int32, count int, bits uint, add int32) int
TEXT ·quantizeAsm(SB), NOSPLIT, $0-64
	MOVQ         levels+0(FP), DI
	MOVQ         deltas+8(FP), DX
	MOVQ         coefficients+16(FP), SI
	MOVQ         factors+24(FP), BX
	MOVQ         count+32(FP), CX
	MOVQ         bits+40(FP), AX
	VMOVD        AX, X15
	SUBQ         $8, AX
	VMOVD        AX, X13
	MOVL         add+48(FP), AX
	VMOVD        AX, X14
	VPBROADCASTD X14, Y14
	VPXOR        Y12, Y12, Y12
	LEAQ         (CX)(CX*1), AX
loop:
	PRODUCTS(0, 0, Y0, Y1)
	PRODUCTS(16, 32, Y4, Y5)
	LEVELS(Y1, Y2)
	LEVELS(Y5, Y6)
	ERRORS(Y1, Y2, 0)
	ERRORS(Y5, Y6, 32)
	VPSIGND Y0, Y2, Y2
	VPSIGND Y4, Y6, Y6
	PACK(Y2, Y6)
	ADDQ    $32, DI
	ADDQ    $32, SI
	ADDQ    $64, DX
	ADDQ    $64, BX
	SUBQ    $16, CX
	JNE     loop
	SHRQ    $1, AX
	MOVQ    AX, ret+56(FP)
	VZEROUPPER
	RET

// func quantizeSizesAsm(levels, coefficients *int16, factors *int32, count int, bits uint, add int32) int
TEXT ·quantizeSizesAsm(SB), NOSPLIT, $0-56
	MOVQ         levels+0(FP), DI
	MOVQ         coefficients+8(FP), SI
	MOVQ         factors+16(FP), BX
	MOVQ         count+24(FP), CX
	VMOVQ        bits+32(FP), X15
	MOVL         add+40(FP), AX
	VMOVD        AX, X14
	VPBROADCASTD X14, Y14
	VPXOR        Y12, Y12, Y12
	LEAQ         (CX)(CX*1), AX
loop:
	PRODUCTS(0, 0, Y0, Y1)
	PRODUCTS(16, 32, Y4, Y5)
	LEVELS(Y1, Y2)
	LEVELS(Y5, Y6)
	PACK(Y2, Y6)
	ADDQ $32, DI
	ADDQ $32, SI
	ADDQ $64, BX
	SUBQ $16, CX
	JNE  loop
	SHRQ $1, AX
	MOVQ AX, ret+48(FP)
	VZEROUPPER
	RET

// func dequantizeAsm(coefficients, levels *int16, count int, scale int32, shift uint)
TEXT ·dequantizeAsm(SB), NOSPLIT, $0-40
	MOVQ         coefficients+0(FP), DI
	MOVQ         levels+8(FP), SI
	MOVQ         shift+32(FP), R10
	ROUND(R10)
	MOVQ         count+16(FP), CX
	MOVL         scale+24(FP), AX
	VMOVD        AX, X13
	VPBROADCASTD X13, Y13
loop:
	VPMOVSXWD (SI), Y0
	VPMOVSXWD 16(SI), Y1
	VPMULLD   Y13, Y0, Y0
	VPMULLD   Y13, Y1, Y1
	LEVELS(Y0, Y0)
	LEVELS(Y1, Y1)
	VPACKSSDW Y1, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VMOVDQU   Y0, (DI)
	ADDQ      $32, SI
	ADDQ      $32, DI
	SUBQ      $16, CX
	JNE       loop
	VZEROUPPER
	RET

// func countAsm(values *int16, count int) int
TEXT ·countAsm(SB), NOSPLIT, $0-24
	MOVQ  values+0(FP), SI
	MOVQ  count+8(FP), CX
	MOVQ  CX, AX
	VPXOR X0, X0, X0
loop:
	VMOVDQU   (SI), X1
	VPACKSSWB 16(SI), X1, X1
	VPCMPEQB  X0, X1, X1
	VPMOVMSKB X1, BX
	POPCNTL   BX, BX
	SUBQ      BX, AX
	ADDQ      $32, SI
	SUBQ      $16, CX
	JNE       loop
	MOVQ      AX, ret+16(FP)
	RET

// func findLevelsAsm(signs, flags *uint16, counts *uint8, scan *uint16, levels *int16, size int, order *[32]uint8, count int) int
//
// AX is the number of the group, and CX is the number of coefficients that are not in the map and are not zero.
TEXT ·findLevelsAsm(SB), NOSPLIT, $0-72
	MOVQ    scan+24(FP), DX
	MOVQ    levels+32(FP), SI
	MOVQ    size+40(FP), R8
	MOVQ    order+48(FP), BX
	MOVQ    count+56(FP), CX
	VMOVDQU (BX), X4
	VMOVDQU 16(BX), X5
	MOVQ    signs+0(FP), DI
	MOVQ    flags+8(FP), R13
	MOVQ    counts+16(FP), BX
	VPXOR   X3, X3, X3
	ADDQ    R8, R8
	LEAQ    (R8)(R8*2), R9
	XORQ    AX, AX
loop:
	// The first coefficient of a group is always the one at the top left.
	MOVWQZX   (DX), R10
	LEAQ      (SI)(R10*2), R10
	VMOVQ     (R10), X0
	VMOVHPS   (R10)(R8*1), X0, X0
	VMOVQ     (R10)(R8*2), X1
	VMOVHPS   (R10)(R9*1), X1, X1
	VPACKSSWB X1, X0, X0
	VPSHUFB   X4, X0, X1
	VPCMPEQB  X3, X0, X2
	VPSHUFB   X4, X2, X0
	VPSHUFB   X5, X2, X2
	VPMOVMSKB X1, R10               // The signs, from the first coefficient to the last one.
	VPMOVMSKB X0, R11               // The zeros in the same order.
	VPMOVMSKB X2, R12               // The zeros in the opposite order.
	XORL      $0xFFFF, R11
	XORL      $0xFFFF, R12
	PEXTL     R11, R10, R10
	POPCNTL   R11, R11
	MOVW      R10, (DI)(AX*2)
	MOVW      R12, (R13)(AX*2)
	MOVB      R11, (BX)(AX*1)
	ADDQ      $32, DX
	INCQ      AX
	SUBQ      R11, CX
	JGT       loop
	DECQ      AX
	MOVQ      AX, ret+64(FP)
	RET

// func weighAsm(dst, src *uint8, stride, width, height int, factors int32, precision, shift uint, offset int)
TEXT ·weighAsm(SB), NOSPLIT, $0-72
	MOVQ         dst+0(FP), DI
	MOVQ         src+8(FP), SI
	MOVQ         stride+16(FP), R8
	MOVQ         width+24(FP), BX
	MOVQ         height+32(FP), CX
	MOVL         factors+40(FP), AX
	VMOVD        AX, X10
	VPBROADCASTD X10, Y10
	VMOVQ        precision+48(FP), X11
	VMOVQ        shift+56(FP), X12
	VMOVQ        offset+64(FP), X13
	VPBROADCASTW X13, Y13
	VPCMPEQW     Y14, Y14, Y14
	VPSRLW       $15, Y14, Y14
row:
	XORQ AX, AX
next:
	VPMOVZXBW    (SI)(AX*1), Y0
	VPSLLW       X11, Y0, Y0
	VPUNPCKHWD   Y14, Y0, Y1
	VPUNPCKLWD   Y14, Y0, Y0
	VPMADDWD     Y10, Y0, Y0
	VPMADDWD     Y10, Y1, Y1
	VPSRAD       X12, Y0, Y0
	VPSRAD       X12, Y1, Y1
	VPACKSSDW    Y1, Y0, Y0
	VPADDSW      Y13, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB    X1, X0, X0
	VMOVDQU      X0, (DI)(AX*1)
	ADDQ         $16, AX
	CMPQ         AX, BX
	JLT          next
	ADDQ         R8, SI
	ADDQ         R8, DI
	DECQ         CX
	JNE          row
	VZEROUPPER
	RET
