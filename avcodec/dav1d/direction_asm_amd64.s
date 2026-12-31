// dav1d, search for the direction of a pattern: assembly code
// Copyright © 2018-2021, VideoLAN and dav1d authors
// Copyright © 2018-2021, Two Orioles, LLC
// The file COPYING has the licence.

// The method is from src/x86/cdef_avx2.asm in dav1d 1.4.1.

//go:build !purego

#include "textflag.h"

DATA words128<>+0(SB)/8, $0x0080008000800080
GLOBL words128<>(SB), RODATA|NOPTR, $8

// The weights are 840 divided by the number of samples in a line.
DATA weights<>+0(SB)/4, $840
DATA weights<>+4(SB)/4, $420
DATA weights<>+8(SB)/4, $280
DATA weights<>+12(SB)/4, $210
DATA weights<>+16(SB)/4, $168
DATA weights<>+20(SB)/4, $140
DATA weights<>+24(SB)/4, $120
DATA weights<>+28(SB)/4, $105
DATA weights<>+32(SB)/4, $420
DATA weights<>+36(SB)/4, $210
DATA weights<>+40(SB)/4, $140
DATA weights<>+44(SB)/4, $105
GLOBL weights<>(SB), RODATA|NOPTR, $48

// turn puts the first seven words of a register in the opposite order.
DATA turn<>+0(SB)/8, $0x070609080B0A0D0C
DATA turn<>+8(SB)/8, $0x0F0E010003020504
GLOBL turn<>(SB), RODATA|NOPTR, $16

// order gives the positions of the costs. The first half is for the costs 4 to 7, and the second half is for the costs 0 to 3.
DATA order<>+0(SB)/4, $4
DATA order<>+4(SB)/4, $7
DATA order<>+8(SB)/4, $1
DATA order<>+12(SB)/4, $3
DATA order<>+16(SB)/4, $0
DATA order<>+20(SB)/4, $2
DATA order<>+24(SB)/4, $5
DATA order<>+28(SB)/4, $6
GLOBL order<>(SB), RODATA|NOPTR, $32

// SLANT adds four registers. Each one moves one word more than the register before it. IN gets the sums of the words that stay, and
// OUT gets the sums of the words that leave the register.
#define SLANT(A, B, C, D, IN, OUT, T, U) \
	VPSLLDQ $2, B, IN \
	VPSRLDQ $14, B, OUT \
	VPSLLDQ $4, C, T \
	VPSRLDQ $12, C, U \
	VPADDW  T, IN, IN \
	VPADDW  U, OUT, OUT \
	VPSLLDQ $6, D, T \
	VPSRLDQ $10, D, U \
	VPADDW  T, IN, IN \
	VPADDW  U, OUT, OUT \
	VPADDW  A, IN, IN

// WEIGH multiplies the squares of the sums by the weights LOW and HIGH. A gets four parts of the cost in each half.
#define WEIGH(A, B, LOW, HIGH) \
	VPMADDWD A, A, A \
	VPMADDWD B, B, B \
	VPMULLD  LOW, A, A \
	VPMULLD  HIGH, B, B \
	VPADDD   B, A, A

// func findDirectionAsm(src *int16, stride int, extra uint64) (direction int, variance uint32)
//
// The high halves of Y0 to Y3 have the last four rows in the opposite order. Thus the code finds two directions at the same time.
TEXT ·findDirectionAsm(SB), NOSPLIT, $0-36
	MOVQ         src+0(FP), SI
	MOVQ         stride+8(FP), BX
	VMOVQ        extra+16(FP), X15
	LEAQ         (BX)(BX*2), CX
	LEAQ         (SI)(BX*4), DI
	VMOVDQU      (SI), X0
	VMOVDQU      (SI)(BX*1), X1
	VMOVDQU      (SI)(BX*2), X2
	VMOVDQU      (SI)(CX*1), X3
	VINSERTI128  $1, (DI)(CX*1), Y0, Y0
	VINSERTI128  $1, (DI)(BX*2), Y1, Y1
	VINSERTI128  $1, (DI)(BX*1), Y2, Y2
	VINSERTI128  $1, (DI), Y3, Y3
	VPBROADCASTQ words128<>(SB), Y4
	VPSRAW       X15, Y0, Y0
	VPSRAW       X15, Y1, Y1
	VPSRAW       X15, Y2, Y2
	VPSRAW       X15, Y3, Y3
	VPSUBW       Y4, Y0, Y0
	VPSUBW       Y4, Y1, Y1
	VPSUBW       Y4, Y2, Y2
	VPSUBW       Y4, Y3, Y3

	// The last four rows, with the halves in the other order. Y4 has row 4 in its low half.
	VPERM2I128 $1, Y0, Y0, Y7
	VPERM2I128 $1, Y1, Y1, Y6
	VPERM2I128 $1, Y2, Y2, Y5
	VPERM2I128 $1, Y3, Y3, Y4

	// The sums of the columns and of the rows. The low half of Y8 gets the parts of cost 6, and the high half gets those of cost 2.
	VPADDW       Y1, Y0, Y8
	VPADDW       Y3, Y2, Y9
	VPHADDW      Y1, Y0, Y10
	VPHADDW      Y3, Y2, Y11
	VPADDW       Y9, Y8, Y8
	VPHADDW      Y11, Y10, Y10
	VEXTRACTI128 $1, Y8, X9
	VEXTRACTI128 $1, Y10, X11
	VPADDW       X9, X8, X8
	VPHADDW      X11, X10, X10
	VINSERTI128  $1, X10, Y8, Y8
	VPBROADCASTD weights<>+44(SB), Y9
	VPMADDWD     Y8, Y8, Y8
	VPMULLD      Y9, Y8, Y8

	// The diagonal lines: costs 0 and 4.
	SLANT(Y0, Y1, Y2, Y3, Y9, Y10, Y11, Y12)
	VPSLLDQ        $8, Y4, Y11
	VPSRLDQ        $8, Y4, Y12
	VPSLLDQ        $10, Y5, Y13
	VPSRLDQ        $6, Y5, Y14
	VPADDW         Y11, Y9, Y9
	VPADDW         Y12, Y10, Y10
	VPADDW         Y13, Y9, Y9
	VPADDW         Y14, Y10, Y10
	VPSLLDQ        $12, Y6, Y11
	VPSRLDQ        $4, Y6, Y12
	VPSLLDQ        $14, Y7, Y13
	VPSRLDQ        $2, Y7, Y14
	VPADDW         Y11, Y9, Y9
	VPADDW         Y12, Y10, Y10
	VPADDW         Y13, Y9, Y9
	VPADDW         Y14, Y10, Y10
	VBROADCASTI128 turn<>(SB), Y14
	VBROADCASTI128 weights<>+16(SB), Y13
	VBROADCASTI128 weights<>+0(SB), Y12
	VPSHUFB        Y14, Y10, Y10
	VPUNPCKHWD     Y10, Y9, Y11
	VPUNPCKLWD     Y10, Y9, Y9
	WEIGH(Y9, Y11, Y12, Y13)

	// The sums of two rows, and the sums of two samples in a row.
	VPADDW  Y1, Y0, Y10
	VPADDW  Y3, Y2, Y11
	VPADDW  Y5, Y4, Y12
	VPADDW  Y7, Y6, Y13
	VPHADDW Y4, Y0, Y0
	VPHADDW Y5, Y1, Y1
	VPHADDW Y6, Y2, Y2
	VPHADDW Y7, Y3, Y3

	// The steep lines: costs 7 and 5.
	SLANT(Y10, Y11, Y12, Y13, Y4, Y5, Y6, Y7)
	VPBROADCASTD   weights<>+44(SB), Y12
	VBROADCASTI128 weights<>+32(SB), Y13
	VPSHUFLW       $0xC6, Y5, Y6
	VPUNPCKHWD     Y4, Y5, Y7
	VPUNPCKLWD     Y6, Y4, Y4
	WEIGH(Y4, Y7, Y13, Y12)

	// The flat lines: costs 1 and 3.
	SLANT(Y0, Y1, Y2, Y3, Y5, Y6, Y7, Y10)
	VPSHUFLW   $0xC6, Y6, Y0
	VPUNPCKHWD Y5, Y6, Y1
	VPUNPCKLWD Y0, Y5, Y5
	WEIGH(Y5, Y1, Y13, Y12)

	// The sums of the parts, in the order of the directions: X0 gets the costs 0 to 3 and X1 gets the costs 4 to 7.
	VMOVDQU order<>+16(SB), X0
	VMOVDQU order<>+0(SB), Y1
	VPHADDD Y8, Y9, Y9
	VPHADDD Y4, Y5, Y5
	VPHADDD Y5, Y9, Y9
	VPERMD  Y9, Y0, Y0
	VPERMD  Y9, Y1, Y1

	// The largest cost. The other costs become negative, and then the smallest value without a sign is the first largest cost.
	VPMAXSD     X1, X0, X2
	VPSHUFD     $0x4E, X2, X3
	VPMAXSD     X3, X2, X2
	VPSHUFD     $0xB1, X2, X3
	VPMAXSD     X3, X2, X2
	VPSUBD      X2, X1, X4
	VPSUBD      X2, X0, X3
	VPACKSSDW   X4, X3, X3
	VPHMINPOSUW X3, X3
	VPSRLD      $16, X3, X3
	VMOVD       X3, AX
	MOVQ        AX, direction+24(FP)

	// The high half of Y1 has the costs 0 to 3, thus this instruction gets the cost of the perpendicular direction.
	VPERMD Y1, Y3, Y3
	VPSUBD X3, X2, X2
	VPSRLD $10, X2, X2
	VMOVD  X2, AX
	MOVL   AX, variance+32(FP)
	VZEROUPPER
	RET
