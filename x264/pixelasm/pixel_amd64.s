// Assembly code for the H.264 and H.265 encoders: the comparison of blocks and their mean
// Copyright (C) 2003-2025 x264 project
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

// Ported to Go from common/x86/pixel-a.asm and common/x86/mc-a.asm in x264 core 165, commit b35605ac.

//go:build !purego

#include "textflag.h"

// The factors of the first horizontal step of the transforms: the sums of adjacent samples, and their differences.
DATA firstStep<>+0(SB)/8, $0x0101010101010101
DATA firstStep<>+8(SB)/8, $0xFF01FF01FF01FF01
GLOBL firstStep<>(SB), RODATA|NOPTR, $16
DATA lowWords<>+0(SB)/4, $0x00000001
GLOBL lowWords<>(SB), RODATA|NOPTR, $4

// ARGUMENTS puts the addresses of the blocks in SI and DI, the distances between their rows in R8 and R9, three times these distances
// in R10 and R11, and the number of rows in CX.
#define ARGUMENTS \
	MOVQ a+0(FP), SI        \
	MOVQ strideA+8(FP), R8  \
	MOVQ b+16(FP), DI       \
	MOVQ strideB+24(FP), R9 \
	MOVQ height+32(FP), CX  \
	LEAQ (R8)(R8*2), R10    \
	LEAQ (R9)(R9*2), R11

// MEANARGUMENTS puts the address of the source in SI, the addresses of the two blocks in DI and DX, the distances between the rows in R8
// and R9, three times these distances in R10 and R11, and the number of rows in CX.
#define MEANARGUMENTS \
	MOVQ source+0(FP), SI  \
	MOVQ a+8(FP), DI       \
	MOVQ b+16(FP), DX      \
	MOVQ stride+24(FP), R9 \
	MOVQ height+32(FP), CX \
	MOVQ $16, R8           \
	MOVQ $48, R10          \
	LEAQ (R9)(R9*2), R11

// NEXT moves the addresses by four rows.
#define NEXT \
	LEAQ (SI)(R8*4), SI \
	LEAQ (DI)(R9*4), DI

// ADDLANES returns the sum of the values with 32 bits in Y.
#define ADDLANES(Y, X, X1) \
	VEXTRACTI128 $1, Y, X1       \
	VPADDD       X1, X, X        \
	VPSHUFD      $0x4E, X, X1    \
	VPADDD       X1, X, X        \
	VPSHUFD      $0xB1, X, X1    \
	VPADDD       X1, X, X        \
	VMOVD        X, AX           \
	VZEROUPPER                   \
	MOVLQZX      AX, AX          \
	MOVQ         AX, ret+40(FP)  \
	RET

// MANY gets the parameters of a function for more than one position. SI has the address of the source, R12 has the address of the picture,
// R8 and R9 have the distances between the rows, and R10 and R11 have three times these distances. BX and DX have the addresses of the
// positions and of the results.
#define MANY \
	MOVQ source+0(FP), SI   \
	MOVQ strideS+8(FP), R8  \
	MOVQ pix+16(FP), R12    \
	MOVQ stride+24(FP), R9  \
	MOVQ places+40(FP), BX  \
	MOVQ results+48(FP), DX \
	MOVQ count+56(FP), R13  \
	LEAQ (R8)(R8*2), R10    \
	LEAQ (R9)(R9*2), R11

// NEXTPLACE writes the result in AX and goes to the next position.
#define NEXTPLACE \
	MOVQ AX, (DX) \
	ADDQ $8, BX   \
	ADDQ $8, DX   \
	DECQ R13

// func SAD16(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SAD16(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR X0, X0, X0
loop:
	VMOVDQU (SI), X1
	VMOVDQU (SI)(R8*1), X2
	VMOVDQU (SI)(R8*2), X3
	VMOVDQU (SI)(R10*1), X4
	VPSADBW (DI), X1, X1
	VPSADBW (DI)(R9*1), X2, X2
	VPSADBW (DI)(R9*2), X3, X3
	VPSADBW (DI)(R11*1), X4, X4
	VPADDD  X1, X2, X1
	VPADDD  X3, X4, X3
	VPADDD  X1, X0, X0
	VPADDD  X3, X0, X0
	NEXT
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	MOVQ    AX, ret+40(FP)
	RET

// func SAD8(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SAD8(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR X0, X0, X0
loop:
	VMOVQ   (SI), X1
	VMOVHPS (SI)(R8*1), X1, X1
	VMOVQ   (SI)(R8*2), X2
	VMOVHPS (SI)(R10*1), X2, X2
	VMOVQ   (DI), X3
	VMOVHPS (DI)(R9*1), X3, X3
	VMOVQ   (DI)(R9*2), X4
	VMOVHPS (DI)(R11*1), X4, X4
	VPSADBW X3, X1, X1
	VPSADBW X4, X2, X2
	VPADDD  X1, X0, X0
	VPADDD  X2, X0, X0
	NEXT
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	MOVQ    AX, ret+40(FP)
	RET

// FOUR reads four rows of four samples.
#define FOUR(address, stride, stride3, X) \
	VMOVD   (address), X                   \
	VPINSRD $1, (address)(stride*1), X, X  \
	VPINSRD $2, (address)(stride*2), X, X  \
	VPINSRD $3, (address)(stride3*1), X, X

// func SAD4(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SAD4(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR X0, X0, X0
loop:
	FOUR(SI, R8, R10, X1)
	FOUR(DI, R9, R11, X2)
	VPSADBW X2, X1, X1
	VPADDD  X1, X0, X0
	NEXT
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	MOVQ    AX, ret+40(FP)
	RET

// SQUARES adds the squared differences of two groups of 16 values to Y0.
#define SQUARES(Y1, Y2) \
	VPSUBW   Y2, Y1, Y1 \
	VPMADDWD Y1, Y1, Y1 \
	VPADDD   Y1, Y0, Y0

// func SADMany16(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)
TEXT ·SADMany16(SB), NOSPLIT, $0-64
	MANY
place:
	MOVQ  (BX), DI
	ADDQ  R12, DI
	MOVQ  SI, AX
	MOVQ  height+32(FP), CX
	VPXOR X0, X0, X0
loop:
	VMOVDQU (DI), X1
	VMOVDQU (DI)(R9*1), X2
	VMOVDQU (DI)(R9*2), X3
	VMOVDQU (DI)(R11*1), X4
	VPSADBW (AX), X1, X1
	VPSADBW (AX)(R8*1), X2, X2
	VPSADBW (AX)(R8*2), X3, X3
	VPSADBW (AX)(R10*1), X4, X4
	VPADDD  X1, X2, X1
	VPADDD  X3, X4, X3
	VPADDD  X1, X0, X0
	VPADDD  X3, X0, X0
	LEAQ    (AX)(R8*4), AX
	LEAQ    (DI)(R9*4), DI
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	NEXTPLACE
	JNE     place
	RET

// func SADMany8(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)
TEXT ·SADMany8(SB), NOSPLIT, $0-64
	MANY
place:
	MOVQ  (BX), DI
	ADDQ  R12, DI
	MOVQ  SI, AX
	MOVQ  height+32(FP), CX
	VPXOR X0, X0, X0
loop:
	VMOVQ   (AX), X1
	VMOVHPS (AX)(R8*1), X1, X1
	VMOVQ   (AX)(R8*2), X2
	VMOVHPS (AX)(R10*1), X2, X2
	VMOVQ   (DI), X3
	VMOVHPS (DI)(R9*1), X3, X3
	VMOVQ   (DI)(R9*2), X4
	VMOVHPS (DI)(R11*1), X4, X4
	VPSADBW X3, X1, X1
	VPSADBW X4, X2, X2
	VPADDD  X1, X0, X0
	VPADDD  X2, X0, X0
	LEAQ    (AX)(R8*4), AX
	LEAQ    (DI)(R9*4), DI
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	NEXTPLACE
	JNE     place
	RET

// func SSD16(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SSD16(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR Y0, Y0, Y0
loop:
	VPMOVZXBW (SI), Y1
	VPMOVZXBW (DI), Y2
	VPMOVZXBW (SI)(R8*1), Y3
	VPMOVZXBW (DI)(R9*1), Y4
	SQUARES(Y1, Y2)
	SQUARES(Y3, Y4)
	VPMOVZXBW (SI)(R8*2), Y1
	VPMOVZXBW (DI)(R9*2), Y2
	VPMOVZXBW (SI)(R10*1), Y3
	VPMOVZXBW (DI)(R11*1), Y4
	SQUARES(Y1, Y2)
	SQUARES(Y3, Y4)
	NEXT
	SUBQ $4, CX
	JNE  loop
	ADDLANES(Y0, X0, X1)

// func SSD8(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SSD8(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR Y0, Y0, Y0
loop:
	VMOVQ   (SI), X1
	VMOVHPS (SI)(R8*1), X1, X1
	VMOVQ   (DI), X2
	VMOVHPS (DI)(R9*1), X2, X2
	VMOVQ   (SI)(R8*2), X3
	VMOVHPS (SI)(R10*1), X3, X3
	VMOVQ   (DI)(R9*2), X4
	VMOVHPS (DI)(R11*1), X4, X4
	VPMOVZXBW X1, Y1
	VPMOVZXBW X2, Y2
	VPMOVZXBW X3, Y3
	VPMOVZXBW X4, Y4
	SQUARES(Y1, Y2)
	SQUARES(Y3, Y4)
	NEXT
	SUBQ $4, CX
	JNE  loop
	ADDLANES(Y0, X0, X1)

// The transforms do the first horizontal step while they read the samples: each vector then has the sums of adjacent samples and their
// differences. The next steps are vertical. The last horizontal step operates on pairs of values. The sum of |a+b| and |a-b| is two
// times the larger one of |a| and |b|, thus the code calculates only the larger one. The result is then the half of the sum.

// DIFFERENCE calculates the first step for a row of the two blocks. The result is in A.
#define DIFFERENCE(rowA, rowB, A, B) \
	VBROADCASTI128 rowA, A   \
	VBROADCASTI128 rowB, B   \
	VPMADDUBSW     Y7, A, A  \
	VPMADDUBSW     Y7, B, B  \
	VPSUBW         B, A, A

// DIFFERENCE8 is DIFFERENCE for two rows with 8 samples. One is in the lower half of the vector and the other one in the upper half.
#define DIFFERENCE8(rowA, lowerA, rowB, lowerB, A, B) \
	VPBROADCASTQ rowA, A              \
	VPBROADCASTQ lowerA, B            \
	VPBLENDD     $0xF0, B, A, A       \
	VPBROADCASTQ rowB, B              \
	VPBROADCASTQ lowerB, Y6           \
	VPBLENDD     $0xF0, Y6, B, B      \
	VPMADDUBSW   Y7, A, A             \
	VPMADDUBSW   Y7, B, B             \
	VPSUBW       B, A, A

// HALF8 is DIFFERENCE for one row with 8 samples. The upper half of the result is zero.
#define HALF8(rowA, rowB, A, B) \
	VMOVDDUP   rowA, A      \
	VMOVDDUP   rowB, B      \
	VPMADDUBSW X7, A, A     \
	VPMADDUBSW X7, B, B     \
	VPSUBW     B, A, A

// JOINED4 is DIFFERENCE for two rows with 4 samples.
#define JOINED4(rowA, lowerA, rowB, lowerB, A, B) \
	VMOVD      rowA, A             \
	VPINSRD    $1, lowerA, A, A    \
	VMOVD      rowB, B             \
	VPINSRD    $1, lowerB, B, B    \
	VMOVDDUP   A, A                \
	VMOVDDUP   B, B                \
	VPMADDUBSW X7, A, A            \
	VPMADDUBSW X7, B, B            \
	VPSUBW     B, A, A

// LARGER replaces each pair with the larger absolute value. This value is in the lower half of the 32 bits.
#define LARGER(Y, T) \
	VPABSW  Y, Y       \
	VPSRLD  $16, Y, T  \
	VPMAXUW T, Y, Y

// STEPS4 does the vertical steps for the rows in Y0 to Y3. The results are in Y1, Y4, Y3 and Y0. Y1 has the sums of the four rows.
#define STEPS4 \
	VPADDW Y1, Y0, Y4  \
	VPSUBW Y1, Y0, Y0  \
	VPADDW Y3, Y2, Y5  \
	VPSUBW Y3, Y2, Y2  \
	VPADDW Y5, Y4, Y1  \
	VPSUBW Y5, Y4, Y4  \
	VPADDW Y2, Y0, Y3  \
	VPSUBW Y2, Y0, Y0

// LAST4 does the last horizontal step for the results of STEPS4. It adds the results to SUM. The upper half of each 32 bits of SUM is
// not correct.
#define LAST4(SUM) \
	LARGER(Y1, Y5)     \
	LARGER(Y4, Y5)     \
	LARGER(Y3, Y5)     \
	LARGER(Y0, Y5)     \
	VPADDW Y1, Y4, Y1  \
	VPADDW Y3, Y0, Y0  \
	VPADDW Y1, SUM, SUM \
	VPADDW Y0, SUM, SUM

// VERTICAL4 does all steps of the transform with 4 rows after the first one.
#define VERTICAL4(SUM) \
	STEPS4     \
	LAST4(SUM)

// FINISH4 returns the sum of the lower halves in Y8. The sum for 16 rows is less than 65536 in each element.
#define FINISH4 \
	VPSLLD $16, Y8, Y8 \
	VPSRLD $16, Y8, Y8 \
	ADDLANES(Y8, X8, X1)

// func SATD16(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SATD16(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU firstStep<>(SB), X6
	VPERMQ  $0x50, Y6, Y7
	VPXOR   Y8, Y8, Y8
loop:
	DIFFERENCE((SI), (DI), Y0, Y4)
	DIFFERENCE((SI)(R8*1), (DI)(R9*1), Y1, Y4)
	DIFFERENCE((SI)(R8*2), (DI)(R9*2), Y2, Y4)
	DIFFERENCE((SI)(R10*1), (DI)(R11*1), Y3, Y4)
	VERTICAL4(Y8)
	NEXT
	SUBQ $4, CX
	JNE  loop
	FINISH4

// ROWS8 reads eight rows with 8 samples. AX and BX are the addresses of the fifth row.
#define ROWS8 \
	LEAQ (SI)(R8*4), AX \
	LEAQ (DI)(R9*4), BX \
	DIFFERENCE8((SI), (AX), (DI), (BX), Y0, Y4) \
	DIFFERENCE8((SI)(R8*1), (AX)(R8*1), (DI)(R9*1), (BX)(R9*1), Y1, Y4) \
	DIFFERENCE8((SI)(R8*2), (AX)(R8*2), (DI)(R9*2), (BX)(R9*2), Y2, Y4) \
	DIFFERENCE8((SI)(R10*1), (AX)(R10*1), (DI)(R11*1), (BX)(R11*1), Y3, Y4)

// func SATD8(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SATD8(SB), NOSPLIT, $0-48
	ARGUMENTS
	VBROADCASTI128 firstStep<>(SB), Y7
	VPXOR          Y8, Y8, Y8
loop:
	ROWS8
	VERTICAL4(Y8)
	LEAQ (AX)(R8*4), SI
	LEAQ (BX)(R9*4), DI
	SUBQ $8, CX
	JNE  loop
	FINISH4

// func SATD4(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SATD4(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU firstStep<>(SB), X7
	VPXOR   Y8, Y8, Y8
loop:
	LEAQ (SI)(R8*4), AX
	LEAQ (DI)(R9*4), BX
	JOINED4((SI), (AX), (DI), (BX), X0, X4)
	JOINED4((SI)(R8*1), (AX)(R8*1), (DI)(R9*1), (BX)(R9*1), X1, X4)
	JOINED4((SI)(R8*2), (AX)(R8*2), (DI)(R9*2), (BX)(R9*2), X2, X4)
	JOINED4((SI)(R10*1), (AX)(R10*1), (DI)(R11*1), (BX)(R11*1), X3, X4)
	VERTICAL4(Y8)
	LEAQ (AX)(R8*4), SI
	LEAQ (BX)(R9*4), DI
	SUBQ $8, CX
	JNE  loop
	FINISH4

// func SATD8x4(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SATD8x4(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU firstStep<>(SB), X7
	VPXOR   Y8, Y8, Y8
	HALF8((SI), (DI), X0, X4)
	HALF8((SI)(R8*1), (DI)(R9*1), X1, X4)
	HALF8((SI)(R8*2), (DI)(R9*2), X2, X4)
	HALF8((SI)(R10*1), (DI)(R11*1), X3, X4)
	VERTICAL4(Y8)
	FINISH4

// ONE4 is DIFFERENCE for one row with 4 samples.
#define ONE4(rowA, rowB, A, B) \
	VMOVD      rowA, A       \
	VMOVD      rowB, B       \
	VMOVDDUP   A, A          \
	VMOVDDUP   B, B          \
	VPMADDUBSW X7, A, A      \
	VPMADDUBSW X7, B, B      \
	VPSUBW     B, A, A

// func SATD4x4(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SATD4x4(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU firstStep<>(SB), X7
	VPXOR   Y8, Y8, Y8
	ONE4((SI), (DI), X0, X4)
	ONE4((SI)(R8*1), (DI)(R9*1), X1, X4)
	ONE4((SI)(R8*2), (DI)(R9*2), X2, X4)
	ONE4((SI)(R10*1), (DI)(R11*1), X3, X4)
	VERTICAL4(Y8)
	FINISH4

// BUTTERFLY replaces A and B with their sum and their difference.
#define BUTTERFLY(A, B, T) \
	VPSUBW B, A, T \
	VPADDW B, A, A \
	VMOVDQA T, B

// LAST8 does the two last horizontal steps of the transform with 8 columns for the rows A and B. It adds the results to Y14 with 32 bits.
#define LAST8(A, B) \
	VSHUFPS  $0x88, B, A, Y12    \
	VSHUFPS  $0xDD, B, A, Y13    \
	VPADDW   Y13, Y12, A         \
	VPSUBW   Y13, Y12, B         \
	LARGER(A, Y12)               \
	LARGER(B, Y12)               \
	VPADDW   A, B, A             \
	VPMADDWD Y15, A, A           \
	VPADDD   A, Y14, Y14

// STEPS8 does the vertical steps of the transform with 8 rows. Y0 then has the sums of the rows.
#define STEPS8 \
	BUTTERFLY(Y0, Y4, Y12) \
	BUTTERFLY(Y1, Y5, Y12) \
	BUTTERFLY(Y2, Y6, Y12) \
	BUTTERFLY(Y3, Y8, Y12) \
	BUTTERFLY(Y0, Y2, Y12) \
	BUTTERFLY(Y1, Y3, Y12) \
	BUTTERFLY(Y4, Y6, Y12) \
	BUTTERFLY(Y5, Y8, Y12) \
	BUTTERFLY(Y0, Y1, Y12) \
	BUTTERFLY(Y2, Y3, Y12) \
	BUTTERFLY(Y4, Y5, Y12) \
	BUTTERFLY(Y6, Y8, Y12)

// ROWS8LAST does the two last horizontal steps for the results of STEPS8.
#define ROWS8LAST \
	LAST8(Y0, Y1)          \
	LAST8(Y2, Y3)          \
	LAST8(Y4, Y5)          \
	LAST8(Y6, Y8)

// TRANSFORM8 does all steps of the transform with 8 rows after the first one.
#define TRANSFORM8 \
	STEPS8    \
	ROWS8LAST

// func SA8D16(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SA8D16(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU      firstStep<>(SB), X6
	VPERMQ       $0x50, Y6, Y7
	VPBROADCASTD lowWords<>(SB), Y15
	VPXOR        Y14, Y14, Y14
loop:
	LEAQ (SI)(R8*4), AX
	LEAQ (DI)(R9*4), BX
	DIFFERENCE((SI), (DI), Y0, Y12)
	DIFFERENCE((SI)(R8*1), (DI)(R9*1), Y1, Y12)
	DIFFERENCE((SI)(R8*2), (DI)(R9*2), Y2, Y12)
	DIFFERENCE((SI)(R10*1), (DI)(R11*1), Y3, Y12)
	DIFFERENCE((AX), (BX), Y4, Y12)
	DIFFERENCE((AX)(R8*1), (BX)(R9*1), Y5, Y12)
	DIFFERENCE((AX)(R8*2), (BX)(R9*2), Y6, Y12)
	DIFFERENCE((AX)(R10*1), (BX)(R11*1), Y8, Y12)
	TRANSFORM8
	LEAQ (AX)(R8*4), SI
	LEAQ (BX)(R9*4), DI
	SUBQ $8, CX
	JNE  loop
	ADDLANES(Y14, X14, X1)

// func SA8D8(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SA8D8(SB), NOSPLIT, $0-48
	ARGUMENTS
	VMOVDQU      firstStep<>(SB), X7
	VPBROADCASTD lowWords<>(SB), Y15
	VPXOR        Y14, Y14, Y14
	LEAQ (SI)(R8*4), AX
	LEAQ (DI)(R9*4), BX
	HALF8((SI), (DI), X0, X12)
	HALF8((SI)(R8*1), (DI)(R9*1), X1, X12)
	HALF8((SI)(R8*2), (DI)(R9*2), X2, X12)
	HALF8((SI)(R10*1), (DI)(R11*1), X3, X12)
	HALF8((AX), (BX), X4, X12)
	HALF8((AX)(R8*1), (BX)(R9*1), X5, X12)
	HALF8((AX)(R8*2), (BX)(R9*2), X6, X12)
	HALF8((AX)(R10*1), (BX)(R11*1), X8, X12)
	TRANSFORM8
	ADDLANES(Y14, X14, X1)

// func Mean(dst *uint8, strideD int, a *uint8, strideA int, b *uint8, strideB, width, height int)
TEXT ·Mean(SB), NOSPLIT, $0-64
	MOVQ dst+0(FP), DX
	MOVQ strideD+8(FP), R10
	MOVQ a+16(FP), SI
	MOVQ strideA+24(FP), R8
	MOVQ b+32(FP), DI
	MOVQ strideB+40(FP), R9
	MOVQ width+48(FP), AX
	MOVQ height+56(FP), CX
	CMPQ AX, $8
	JEQ  row8
	JLT  row4
row16:
	VMOVDQU (SI), X0
	VPAVGB  (DI), X0, X0
	VMOVDQU X0, (DX)
	ADDQ    R8, SI
	ADDQ    R9, DI
	ADDQ    R10, DX
	DECQ    CX
	JNE     row16
	RET
row8:
	VMOVQ  (SI), X0
	VMOVQ  (DI), X1
	VPAVGB X1, X0, X0
	VMOVQ  X0, (DX)
	ADDQ   R8, SI
	ADDQ   R9, DI
	ADDQ   R10, DX
	DECQ   CX
	JNE    row8
	RET
row4:
	VMOVD  (SI), X0
	VMOVD  (DI), X1
	VPAVGB X1, X0, X0
	VMOVD  X0, (DX)
	ADDQ   R8, SI
	ADDQ   R9, DI
	ADDQ   R10, DX
	DECQ   CX
	JNE    row4
	RET

// The signs of the first horizontal step for four samples, which are two times in eight bytes.
DATA signsOf4<>+0(SB)/8, $0xFF01FF0101010101
GLOBL signsOf4<>(SB), RODATA|NOPTR, $8

// The orders of the samples for a 4x4 block that has its four rows in 16 bytes: each row two times.
DATA rowTwice<>+0(SB)/8, $0x0302010003020100
DATA rowTwice<>+8(SB)/8, $0x0706050407060504
DATA rowTwice<>+16(SB)/8, $0x0B0A09080B0A0908
DATA rowTwice<>+24(SB)/8, $0x0F0E0D0C0F0E0D0C
GLOBL rowTwice<>(SB), RODATA|NOPTR, $32

// The order that makes the line of neighbors from the samples above the block (0 to 7), the corner (8) and the left column (9 to 12).
DATA neighborLine<>+0(SB)/8, $0x010008090A0B0C0C
DATA neighborLine<>+8(SB)/8, $0x0707070605040302
GLOBL neighborLine<>(SB), RODATA|NOPTR, $16

// The four samples at the left and the four samples above the block in the line of neighbors.
DATA meanLine<>+0(SB)/8, $0x0908070604030201
DATA meanLine<>+8(SB)/8, $0x8080808080808080
GLOBL meanLine<>(SB), RODATA|NOPTR, $16
DATA oneBytes<>+0(SB)/4, $0x01010101
GLOBL oneBytes<>(SB), RODATA|NOPTR, $4
DATA oneWords<>+0(SB)/4, $0x00010001
GLOBL oneWords<>(SB), RODATA|NOPTR, $4
DATA four<>+0(SB)/8, $4
GLOBL four<>(SB), RODATA|NOPTR, $8

// DIRECTION writes a prediction to P. The parts from Y1 have the mean values of two samples, and the parts from Y2 those of three
// samples. The offset selects the orders of the mode.
#define DIRECTION(offset, P, T) \
	VPSHUFB offset+0(BX), Y1, P  \
	VPSHUFB offset+32(BX), Y2, T \
	VPOR    T, P, P

// PAIR4 compares the predictions P and Q with the source in Y4. It writes four numbers with 32 bits for each prediction to P: the lower
// lane is for P, and the upper lane is for Q. Their sum is the result.
#define PAIR4(P, Q, T, U) \
	VPMADDUBSW  Y3, P, P       \
	VPMADDUBSW  Y3, Q, Q       \
	VPSUBW      Y4, P, P       \
	VPSUBW      Y4, Q, Q       \
	VPERM2I128  $0x20, Q, P, T \
	VPERM2I128  $0x31, Q, P, U \
	VPADDW      U, T, P        \
	VPSUBW      U, T, Q        \
	VPUNPCKLQDQ Q, P, T        \
	VPUNPCKHQDQ Q, P, U        \
	VPADDW      U, T, P        \
	VPSUBW      U, T, Q        \
	VPABSW      P, P           \
	VPABSW      Q, Q           \
	VPSRLD      $16, P, T      \ // The larger absolute value replaces the last step.
	VPSLLD      $16, Q, U      \
	VPMAXSW     T, P, P        \
	VPMAXSW     U, Q, Q        \
	VPBLENDW    $0xAA, Q, P, P \
	VPMADDWD    Y5, P, P

// func SATDModes4(source, p *uint8, orders *[9][2][32]uint8, results *[12]uint32)
TEXT ·SATDModes4(SB), NOSPLIT, $0-32
	MOVQ source+0(FP), SI
	MOVQ p+8(FP), DI
	MOVQ orders+16(FP), BX
	MOVQ results+24(FP), DX

	// The stores of the neighbors have four samples. A larger load must wait for them.
	VMOVD          1(DI), X0
	VPINSRD        $1, 5(DI), X0, X0
	VPINSRB        $8, (DI), X0, X0
	VPINSRB        $9, 32(DI), X0, X0
	VPINSRB        $10, 64(DI), X0, X0
	VPINSRB        $11, 96(DI), X0, X0
	VPINSRB        $12, 128(DI), X0, X0
	VPSHUFB        neighborLine<>(SB), X0, X0
	VPSRLDQ        $1, X0, X1
	VPSLLDQ        $1, X0, X2
	VPBROADCASTD   oneBytes<>(SB), X3
	VPXOR          X1, X2, X4
	VPAND          X3, X4, X4
	VPAVGB         X1, X2, X2
	VPSUBB         X4, X2, X2
	VPAVGB         X0, X2, X2
	VPAVGB         X0, X1, X1
	VPSHUFB        meanLine<>(SB), X0, X13
	VPXOR          X5, X5, X5
	VPSADBW        X5, X13, X13
	VPADDW         four<>(SB), X13, X13
	VPSRLW         $3, X13, X13
	VPBROADCASTB   X13, Y13                // The mean value.
	VINSERTI128    $1, X0, Y0, Y0          // The line.
	VINSERTI128    $1, X1, Y1, Y1
	VINSERTI128    $1, X2, Y2, Y2
	VPBROADCASTQ   signsOf4<>(SB), Y3
	VPBROADCASTD   oneWords<>(SB), Y5
	VMOVD          (SI), X4
	VPINSRD        $1, 16(SI), X4, X4
	VPINSRD        $2, 32(SI), X4, X4
	VPINSRD        $3, 48(SI), X4, X4
	VINSERTI128    $1, X4, Y4, Y4
	VPSHUFB        rowTwice<>(SB), Y4, Y4
	VPMADDUBSW     Y3, Y4, Y4

	// The modes N and N+4 are a pair.
	VPSHUFB (BX), Y0, Y6
	DIRECTION(256, Y7, Y14)
	PAIR4(Y6, Y7, Y14, Y15)
	VPSHUFB 64(BX), Y0, Y7
	DIRECTION(320, Y8, Y14)
	PAIR4(Y7, Y8, Y14, Y15)
	DIRECTION(384, Y9, Y14)
	PAIR4(Y13, Y9, Y14, Y15)
	DIRECTION(192, Y9, Y14)
	DIRECTION(448, Y10, Y14)
	PAIR4(Y9, Y10, Y14, Y15)
	DIRECTION(512, Y10, Y14)
	VMOVDQA Y10, Y11
	PAIR4(Y10, Y11, Y14, Y15)
	VPHADDD Y7, Y6, Y6
	VPHADDD Y9, Y13, Y13
	VPHADDD Y13, Y6, Y6
	VPHADDD X10, X10, X10
	VPHADDD X10, X10, X10
	VMOVDQU Y6, (DX)
	VMOVDQU X10, 32(DX)
	VZEROUPPER
	RET

// NEXTMEAN moves the three addresses by four rows.
#define NEXTMEAN \
	NEXT                \
	LEAQ (DX)(R9*4), DX

// JOINEDMEAN8 calculates the mean of two rows with 8 samples. X has the first row in its lower half.
#define JOINEDMEAN8(rowA, lowerA, rowB, lowerB, X, T) \
	VMOVQ   rowA, X         \
	VMOVHPS lowerA, X, X    \
	VMOVQ   rowB, T         \
	VMOVHPS lowerB, T, T    \
	VPAVGB  T, X, X

// func SADMean16(source, a, b *uint8, stride, height int) int
TEXT ·SADMean16(SB), NOSPLIT, $0-48
	MEANARGUMENTS
	VPXOR X0, X0, X0
loop:
	VMOVDQU (DI), X1
	VMOVDQU (DI)(R9*1), X2
	VMOVDQU (DI)(R9*2), X3
	VMOVDQU (DI)(R11*1), X4
	VPAVGB  (DX), X1, X1
	VPAVGB  (DX)(R9*1), X2, X2
	VPAVGB  (DX)(R9*2), X3, X3
	VPAVGB  (DX)(R11*1), X4, X4
	VPSADBW (SI), X1, X1
	VPSADBW (SI)(R8*1), X2, X2
	VPSADBW (SI)(R8*2), X3, X3
	VPSADBW (SI)(R10*1), X4, X4
	VPADDD  X1, X2, X1
	VPADDD  X3, X4, X3
	VPADDD  X1, X0, X0
	VPADDD  X3, X0, X0
	NEXTMEAN
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	MOVQ    AX, ret+40(FP)
	RET

// func SADMean8(source, a, b *uint8, stride, height int) int
TEXT ·SADMean8(SB), NOSPLIT, $0-48
	MEANARGUMENTS
	VPXOR X0, X0, X0
loop:
	JOINEDMEAN8((DI), (DI)(R9*1), (DX), (DX)(R9*1), X1, X3)
	JOINEDMEAN8((DI)(R9*2), (DI)(R11*1), (DX)(R9*2), (DX)(R11*1), X2, X3)
	VMOVQ   (SI), X3
	VMOVHPS (SI)(R8*1), X3, X3
	VMOVQ   (SI)(R8*2), X4
	VMOVHPS (SI)(R10*1), X4, X4
	VPSADBW X3, X1, X1
	VPSADBW X4, X2, X2
	VPADDD  X1, X0, X0
	VPADDD  X2, X0, X0
	NEXTMEAN
	SUBQ    $4, CX
	JNE     loop
	VPSHUFD $0x4E, X0, X1
	VPADDD  X1, X0, X0
	VMOVD   X0, AX
	MOVQ    AX, ret+40(FP)
	RET

// MEANDIFFERENCE calculates the first step for a row of the source, and a row of the mean of the two blocks. The result is in A.
#define MEANDIFFERENCE(row, rowA, rowB, A) \
	VMOVDQU        rowA, X4      \
	VPAVGB         rowB, X4, X4  \
	VINSERTI128    $1, X4, Y4, Y4 \
	VBROADCASTI128 row, A        \
	VPMADDUBSW     Y7, A, A      \
	VPMADDUBSW     Y7, Y4, Y4    \
	VPSUBW         Y4, A, A

// func SATDMean16(source, a, b *uint8, stride, height int) int
TEXT ·SATDMean16(SB), NOSPLIT, $0-48
	MEANARGUMENTS
	VMOVDQU firstStep<>(SB), X6
	VPERMQ  $0x50, Y6, Y7
	VPXOR   Y8, Y8, Y8
loop:
	MEANDIFFERENCE((SI), (DI), (DX), Y0)
	MEANDIFFERENCE((SI)(R8*1), (DI)(R9*1), (DX)(R9*1), Y1)
	MEANDIFFERENCE((SI)(R8*2), (DI)(R9*2), (DX)(R9*2), Y2)
	MEANDIFFERENCE((SI)(R10*1), (DI)(R11*1), (DX)(R11*1), Y3)
	VERTICAL4(Y8)
	NEXTMEAN
	SUBQ $4, CX
	JNE  loop
	FINISH4

// MEANDIFFERENCE8 is MEANDIFFERENCE for two rows with 8 samples.
#define MEANDIFFERENCE8(row, lower, rowA, lowerA, rowB, lowerB, X, Y) \
	JOINEDMEAN8(rowA, lowerA, rowB, lowerB, X4, X5) \
	VMOVQ      row, X         \
	VMOVHPS    lower, X, X    \
	VPERMQ     $0x50, Y4, Y4  \
	VPERMQ     $0x50, Y, Y    \
	VPMADDUBSW Y7, Y, Y       \
	VPMADDUBSW Y7, Y4, Y4     \
	VPSUBW     Y4, Y, Y

// func SATDMean8(source, a, b *uint8, stride, height int) int
TEXT ·SATDMean8(SB), NOSPLIT, $0-48
	MEANARGUMENTS
	VBROADCASTI128 firstStep<>(SB), Y7
	VPXOR          Y8, Y8, Y8
loop:
	LEAQ (SI)(R8*4), AX
	LEAQ (DI)(R9*4), BX
	LEAQ (DX)(R9*4), R12
	MEANDIFFERENCE8((SI), (AX), (DI), (BX), (DX), (R12), X0, Y0)
	MEANDIFFERENCE8((SI)(R8*1), (AX)(R8*1), (DI)(R9*1), (BX)(R9*1), (DX)(R9*1), (R12)(R9*1), X1, Y1)
	MEANDIFFERENCE8((SI)(R8*2), (AX)(R8*2), (DI)(R9*2), (BX)(R9*2), (DX)(R9*2), (R12)(R9*2), X2, Y2)
	MEANDIFFERENCE8((SI)(R10*1), (AX)(R10*1), (DI)(R11*1), (BX)(R11*1), (DX)(R11*1), (R12)(R11*1), X3, Y3)
	VERTICAL4(Y8)
	LEAQ (AX)(R8*4), SI
	LEAQ (BX)(R9*4), DI
	LEAQ (R12)(R9*4), DX
	SUBQ $8, CX
	JNE  loop
	FINISH4

// SAD32ROWS compares four rows of 32 samples and adds the sums to Y0. The registers A, B, and their distances are the parameters.
#define SAD32ROWS(A, strideA, strideA3, B, strideB, strideB3) \
	VMOVDQU (A), Y1                    \
	VMOVDQU (A)(strideA*1), Y2         \
	VMOVDQU (A)(strideA*2), Y3         \
	VMOVDQU (A)(strideA3*1), Y4        \
	VPSADBW (B), Y1, Y1                \
	VPSADBW (B)(strideB*1), Y2, Y2     \
	VPSADBW (B)(strideB*2), Y3, Y3     \
	VPSADBW (B)(strideB3*1), Y4, Y4    \
	VPADDD  Y1, Y2, Y1                 \
	VPADDD  Y3, Y4, Y3                 \
	VPADDD  Y1, Y0, Y0                 \
	VPADDD  Y3, Y0, Y0

// SAD64ROWS does the same for 64 samples.
#define SAD64ROWS(A, strideA, strideA3, B, strideB, strideB3) \
	SAD32ROWS(A, strideA, strideA3, B, strideB, strideB3) \
	VMOVDQU 32(A), Y1                    \
	VMOVDQU 32(A)(strideA*1), Y2         \
	VMOVDQU 32(A)(strideA*2), Y3         \
	VMOVDQU 32(A)(strideA3*1), Y4        \
	VPSADBW 32(B), Y1, Y1                \
	VPSADBW 32(B)(strideB*1), Y2, Y2     \
	VPSADBW 32(B)(strideB*2), Y3, Y3     \
	VPSADBW 32(B)(strideB3*1), Y4, Y4    \
	VPADDD  Y1, Y2, Y1                   \
	VPADDD  Y3, Y4, Y3                   \
	VPADDD  Y1, Y0, Y0                   \
	VPADDD  Y3, Y0, Y0

// SUM64 moves the sum of the differences in Y0 to AX.
#define SUM64 \
	VEXTRACTI128 $1, Y0, X1  \
	VPADDD       X1, X0, X0  \
	VPSHUFD      $0x4E, X0, X1 \
	VPADDD       X1, X0, X0  \
	VMOVD        X0, AX

// func SAD32(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SAD32(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR Y0, Y0, Y0
loop:
	SAD32ROWS(SI, R8, R10, DI, R9, R11)
	NEXT
	SUBQ $4, CX
	JNE  loop
	SUM64
	MOVQ AX, ret+40(FP)
	VZEROUPPER
	RET

// func SAD64(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SAD64(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR Y0, Y0, Y0
loop:
	SAD64ROWS(SI, R8, R10, DI, R9, R11)
	NEXT
	SUBQ $4, CX
	JNE  loop
	SUM64
	MOVQ AX, ret+40(FP)
	VZEROUPPER
	RET

// func SADMany32(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)
TEXT ·SADMany32(SB), NOSPLIT, $0-64
	MANY
place:
	MOVQ  (BX), DI
	ADDQ  R12, DI
	MOVQ  SI, AX
	MOVQ  height+32(FP), CX
	VPXOR Y0, Y0, Y0
loop:
	SAD32ROWS(AX, R8, R10, DI, R9, R11)
	LEAQ (AX)(R8*4), AX
	LEAQ (DI)(R9*4), DI
	SUBQ $4, CX
	JNE  loop
	SUM64
	NEXTPLACE
	JNE  place
	VZEROUPPER
	RET

// func SADMany64(source *uint8, strideS int, pix *uint8, stride, height int, places, results *int, count int)
TEXT ·SADMany64(SB), NOSPLIT, $0-64
	MANY
place:
	MOVQ  (BX), DI
	ADDQ  R12, DI
	MOVQ  SI, AX
	MOVQ  height+32(FP), CX
	VPXOR Y0, Y0, Y0
loop:
	SAD64ROWS(AX, R8, R10, DI, R9, R11)
	LEAQ (AX)(R8*4), AX
	LEAQ (DI)(R9*4), DI
	SUBQ $4, CX
	JNE  loop
	SUM64
	NEXTPLACE
	JNE  place
	VZEROUPPER
	RET

// func SSD4(a *uint8, strideA int, b *uint8, strideB, height int) int
TEXT ·SSD4(SB), NOSPLIT, $0-48
	ARGUMENTS
	VPXOR Y0, Y0, Y0
loop:
	FOUR(SI, R8, R10, X1)
	FOUR(DI, R9, R11, X2)
	VPMOVZXBW X1, Y1
	VPMOVZXBW X2, Y2
	SQUARES(Y1, Y2)
	NEXT
	SUBQ $4, CX
	JNE  loop
	ADDLANES(Y0, X0, X1)

// These are constants for the energy of a block: the factors for the sum of its samples, and the two steps of the rounding.
DATA sumFactors<>+0(SB)/8, $0x0001000100010001
DATA sumFactors<>+8(SB)/8, $0
GLOBL sumFactors<>(SB), RODATA|NOPTR, $16
DATA energyHalf<>+0(SB)/8, $1
GLOBL energyHalf<>(SB), RODATA|NOPTR, $8
DATA energyShift<>+0(SB)/8, $0x0000000200000001
GLOBL energyShift<>(SB), RODATA|NOPTR, $8

// BOTHROWS reads a row with 8 samples of each block and does the first step. The lower half of A is for the first block.
#define BOTHROWS(rowA, rowB, A, T) \
	VPBROADCASTQ rowA, A        \
	VPBROADCASTQ rowB, T        \
	VPBLENDD     $0xF0, T, A, A \
	VPMADDUBSW   Y7, A, A

// func EnergyChange8(a *uint8, strideA int, b *uint8, strideB, size int) int
TEXT ·EnergyChange8(SB), NOSPLIT, $0-48
	ARGUMENTS
	VBROADCASTI128 firstStep<>(SB), Y7
	VBROADCASTI128 sumFactors<>(SB), Y10
	VPBROADCASTD   lowWords<>(SB), Y15
	VPXOR          X9, X9, X9
row:
	MOVQ size+32(FP), DX
column:
	LEAQ (SI)(R8*4), AX
	LEAQ (DI)(R9*4), BX
	BOTHROWS((SI), (DI), Y0, Y12)
	BOTHROWS((SI)(R8*1), (DI)(R9*1), Y1, Y12)
	BOTHROWS((SI)(R8*2), (DI)(R9*2), Y2, Y12)
	BOTHROWS((SI)(R10*1), (DI)(R11*1), Y3, Y12)
	BOTHROWS((AX), (BX), Y4, Y12)
	BOTHROWS((AX)(R8*1), (BX)(R9*1), Y5, Y12)
	BOTHROWS((AX)(R8*2), (BX)(R9*2), Y6, Y12)
	BOTHROWS((AX)(R10*1), (BX)(R11*1), Y8, Y12)
	VPXOR    Y14, Y14, Y14
	STEPS8
	VPMADDWD Y10, Y0, Y11
	ROWS8LAST
	VPHADDD  Y11, Y14, Y14
	VPHADDD  Y14, Y14, Y14 // Each half now has the sum after the transform, and the sum of the samples.
	VPBROADCASTQ energyHalf<>(SB), Y0
	VPBROADCASTQ energyShift<>(SB), Y1
	VPADDD   Y0, Y14, Y14
	VPSRLVD  Y1, Y14, Y14
	VPSRLQ   $32, Y14, Y0
	VPSUBD   Y0, Y14, Y14
	VEXTRACTI128 $1, Y14, X0
	VPSUBD   X0, X14, X14
	VPABSD   X14, X14
	VPADDD   X14, X9, X9
	ADDQ     $8, SI
	ADDQ     $8, DI
	SUBQ     $8, DX
	JNE      column
	MOVQ size+32(FP), DX
	SUBQ DX, SI
	SUBQ DX, DI
	LEAQ (SI)(R8*8), SI
	LEAQ (DI)(R9*8), DI
	SUBQ $8, CX
	JNE  row
	VMOVD X9, AX
	VZEROUPPER
	MOVQ AX, ret+40(FP)
	RET

// BOTHROWS4 does the same for 4 samples.
#define BOTHROWS4(rowA, rowB, X) \
	VMOVD      rowA, X        \
	VPINSRD    $1, rowB, X, X \
	VMOVDDUP   X, X           \
	VPMADDUBSW X7, X, X

// func EnergyChange4(a *uint8, strideA int, b *uint8, strideB int) int
TEXT ·EnergyChange4(SB), NOSPLIT, $0-40
	MOVQ a+0(FP), SI
	MOVQ strideA+8(FP), R8
	MOVQ b+16(FP), DI
	MOVQ strideB+24(FP), R9
	LEAQ (R8)(R8*2), R10
	LEAQ (R9)(R9*2), R11
	VMOVDQU firstStep<>(SB), X7
	VPXOR   Y8, Y8, Y8
	BOTHROWS4((SI), (DI), X0)
	BOTHROWS4((SI)(R8*1), (DI)(R9*1), X1)
	BOTHROWS4((SI)(R8*2), (DI)(R9*2), X2)
	BOTHROWS4((SI)(R10*1), (DI)(R11*1), X3)
	STEPS4
	VPMADDWD sumFactors<>(SB), X1, X6
	LAST4(Y8)
	VPSLLD  $16, X8, X8
	VPSRLD  $16, X8, X8
	VPSHUFD $0x4E, X8, X0
	VPADDD  X0, X8, X8
	VPSRLD  $2, X6, X6
	VPSUBD  X6, X8, X8 // The two energies.
	VPSHUFD $0xE1, X8, X0
	VPSUBD  X0, X8, X8
	VPABSD  X8, X8
	VMOVD   X8, AX
	VZEROUPPER
	MOVQ    AX, ret+32(FP)
	RET
