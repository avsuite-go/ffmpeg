// dav1d, inverse transforms: assembly code
// Copyright © 2018-2019, VideoLAN and dav1d authors
// Copyright © 2018-2019, Two Orioles, LLC
// The file COPYING has the licence.

//go:build !purego && goexperiment.simd

#include "textflag.h"

DATA half<>+0(SB)/4, $2048
GLOBL half<>(SB), RODATA|NOPTR, $4

// The operations are the same as in newCosineNetwork, and in the same order. DI is the address of the slots, SI is the address of the
// factors, and Y15 has the number 2048 in each part.

// slot is the address of a slot.
#define slot(i) 32*(i)(DI)

// ROTATE does the rotation k of the network for 32 values.
#define ROTATE(X, Y, k) \
	VPUNPCKLWD Y, X, Y13             \
	VPUNPCKHWD Y, X, Y14             \
	VPMADDWD   64*(k)(SI), Y13, X    \
	VPMADDWD   64*(k)(SI), Y14, Y    \
	VPMADDWD   64*(k)+32(SI), Y13, Y13 \
	VPMADDWD   64*(k)+32(SI), Y14, Y14 \
	VPADDD     Y15, X, X             \
	VPADDD     Y15, Y, Y             \
	VPADDD     Y15, Y13, Y13         \
	VPADDD     Y15, Y14, Y14         \
	VPSRAD     $12, X, X             \
	VPSRAD     $12, Y, Y             \
	VPSRAD     $12, Y13, Y13         \
	VPSRAD     $12, Y14, Y14         \
	VPACKSSDW  Y, X, X               \
	VPACKSSDW  Y14, Y13, Y

// BUTTERFLY replaces X and Y with their sum and their difference.
#define BUTTERFLY(X, Y) \
	VPSUBSW Y, X, Y13 \
	VPADDSW Y, X, X   \
	VMOVDQA Y13, Y

// FINISH does a butterfly with a slot. The sum goes to this slot, and the difference goes to the slot to.
#define FINISH(from, Y, to) \
	VMOVDQU slot(from), Y12  \
	VPADDSW Y, Y12, Y13      \
	VPSUBSW Y, Y12, Y12      \
	VMOVDQU Y13, slot(from)  \
	VMOVDQU Y12, slot(to)

// SPLIT does a butterfly with a slot. The sum goes to this slot, and the difference goes to Y.
#define SPLIT(from, Y) \
	VMOVDQU slot(from), Y12 \
	VPADDSW Y, Y12, Y13     \
	VPSUBSW Y, Y12, Y       \
	VMOVDQU Y13, slot(from)

// func cosineAsm(slots *[16]int16, factors *[2][16]int16, size int)
TEXT ·cosineAsm(SB), NOSPLIT, $0-24
	MOVQ         slots+0(FP), DI
	MOVQ         factors+8(FP), SI
	MOVQ         size+16(FP), CX
	VPBROADCASTD half<>(SB), Y15
	VMOVDQU slot(0), Y0
	VMOVDQU slot(1), Y1
	VMOVDQU slot(2), Y2
	VMOVDQU slot(3), Y3
	VMOVDQU slot(4), Y4
	VMOVDQU slot(5), Y5
	VMOVDQU slot(6), Y6
	VMOVDQU slot(7), Y7
	ROTATE(Y0, Y1, 0)
	ROTATE(Y2, Y3, 1)
	BUTTERFLY(Y0, Y3)
	BUTTERFLY(Y1, Y2)
	ROTATE(Y4, Y7, 2)
	ROTATE(Y5, Y6, 3)
	BUTTERFLY(Y4, Y5)
	BUTTERFLY(Y7, Y6)
	ROTATE(Y5, Y6, 4)
	BUTTERFLY(Y0, Y7)
	BUTTERFLY(Y1, Y6)
	BUTTERFLY(Y2, Y5)
	BUTTERFLY(Y3, Y4)
	VMOVDQU Y0, slot(0)
	VMOVDQU Y1, slot(1)
	VMOVDQU Y2, slot(2)
	VMOVDQU Y3, slot(3)
	VMOVDQU Y4, slot(4)
	VMOVDQU Y5, slot(5)
	VMOVDQU Y6, slot(6)
	VMOVDQU Y7, slot(7)
	CMPQ         CX, $8
	JEQ          done

	// The slots 8 to 15.
	VMOVDQU slot(8), Y0
	VMOVDQU slot(9), Y1
	VMOVDQU slot(10), Y2
	VMOVDQU slot(11), Y3
	VMOVDQU slot(12), Y4
	VMOVDQU slot(13), Y5
	VMOVDQU slot(14), Y6
	VMOVDQU slot(15), Y7
	ROTATE(Y0, Y7, 5)
	ROTATE(Y1, Y6, 6)
	ROTATE(Y2, Y5, 7)
	ROTATE(Y3, Y4, 8)
	BUTTERFLY(Y0, Y1)
	BUTTERFLY(Y3, Y2)
	BUTTERFLY(Y4, Y5)
	BUTTERFLY(Y7, Y6)
	ROTATE(Y1, Y6, 9)
	ROTATE(Y2, Y5, 10)
	BUTTERFLY(Y0, Y3)
	BUTTERFLY(Y7, Y4)
	BUTTERFLY(Y1, Y2)
	BUTTERFLY(Y6, Y5)
	ROTATE(Y2, Y5, 11)
	ROTATE(Y3, Y4, 12)
	FINISH(0, Y7, 15)
	FINISH(1, Y6, 14)
	FINISH(2, Y5, 13)
	FINISH(3, Y4, 12)
	FINISH(4, Y3, 11)
	FINISH(5, Y2, 10)
	FINISH(6, Y1, 9)
	FINISH(7, Y0, 8)
	CMPQ         CX, $16
	JEQ          done

	// The slots 16 to 19 and 28 to 31.
	VMOVDQU slot(16), Y0
	VMOVDQU slot(17), Y1
	VMOVDQU slot(18), Y2
	VMOVDQU slot(19), Y3
	VMOVDQU slot(28), Y4
	VMOVDQU slot(29), Y5
	VMOVDQU slot(30), Y6
	VMOVDQU slot(31), Y7
	ROTATE(Y0, Y7, 13)
	ROTATE(Y1, Y6, 14)
	ROTATE(Y2, Y5, 15)
	ROTATE(Y3, Y4, 16)
	BUTTERFLY(Y0, Y1)
	BUTTERFLY(Y3, Y2)
	BUTTERFLY(Y4, Y5)
	BUTTERFLY(Y7, Y6)
	ROTATE(Y1, Y6, 21)
	ROTATE(Y2, Y5, 22)
	BUTTERFLY(Y0, Y3)
	BUTTERFLY(Y1, Y2)
	BUTTERFLY(Y7, Y4)
	BUTTERFLY(Y6, Y5)
	ROTATE(Y2, Y5, 25)
	ROTATE(Y3, Y4, 26)
	VMOVDQU Y0, slot(16)
	VMOVDQU Y1, slot(17)
	VMOVDQU Y2, slot(18)
	VMOVDQU Y3, slot(19)
	VMOVDQU Y4, slot(28)
	VMOVDQU Y5, slot(29)
	VMOVDQU Y6, slot(30)
	VMOVDQU Y7, slot(31)

	// The slots 20 to 27.
	VMOVDQU slot(20), Y0
	VMOVDQU slot(21), Y1
	VMOVDQU slot(22), Y2
	VMOVDQU slot(23), Y3
	VMOVDQU slot(24), Y4
	VMOVDQU slot(25), Y5
	VMOVDQU slot(26), Y6
	VMOVDQU slot(27), Y7
	ROTATE(Y0, Y7, 17)
	ROTATE(Y1, Y6, 18)
	ROTATE(Y2, Y5, 19)
	ROTATE(Y3, Y4, 20)
	BUTTERFLY(Y0, Y1)
	BUTTERFLY(Y3, Y2)
	BUTTERFLY(Y4, Y5)
	BUTTERFLY(Y7, Y6)
	ROTATE(Y1, Y6, 23)
	ROTATE(Y2, Y5, 24)
	BUTTERFLY(Y3, Y0)
	BUTTERFLY(Y2, Y1)
	BUTTERFLY(Y4, Y7)
	BUTTERFLY(Y5, Y6)
	ROTATE(Y0, Y7, 27)
	ROTATE(Y1, Y6, 28)
	SPLIT(16, Y3)
	SPLIT(17, Y2)
	SPLIT(18, Y1)
	SPLIT(19, Y0)
	SPLIT(31, Y4)
	SPLIT(30, Y5)
	SPLIT(29, Y6)
	SPLIT(28, Y7)
	ROTATE(Y0, Y7, 29)
	ROTATE(Y1, Y6, 30)
	ROTATE(Y2, Y5, 31)
	ROTATE(Y3, Y4, 32)
	FINISH(4, Y7, 27)
	FINISH(5, Y6, 26)
	FINISH(6, Y5, 25)
	FINISH(7, Y4, 24)
	FINISH(8, Y3, 23)
	FINISH(9, Y2, 22)
	FINISH(10, Y1, 21)
	FINISH(11, Y0, 20)

	// The last butterflies between slots.
	VMOVDQU slot(31), Y0
	FINISH(0, Y0, 31)
	VMOVDQU slot(30), Y0
	FINISH(1, Y0, 30)
	VMOVDQU slot(29), Y0
	FINISH(2, Y0, 29)
	VMOVDQU slot(28), Y0
	FINISH(3, Y0, 28)
	VMOVDQU slot(19), Y0
	FINISH(12, Y0, 19)
	VMOVDQU slot(18), Y0
	FINISH(13, Y0, 18)
	VMOVDQU slot(17), Y0
	FINISH(14, Y0, 17)
	VMOVDQU slot(16), Y0
	FINISH(15, Y0, 16)

done:
	VZEROUPPER
	RET

DATA words2048<>+0(SB)/8, $0x0800080008000800
GLOBL words2048<>(SB), RODATA|NOPTR, $8

// NEXT gets the address of the next slot in AX. R10 is the number of the row. A slot has 32 bytes.
#define NEXT \
	MOVQ    R10, AX         \
	XORQ    R9, AX          \
	INCQ    R10             \
	MOVBLZX (R8)(AX*1), AX  \
	SHLL    $5, AX          \
	ADDQ    SI, AX

// func addSlotsAsm(dst *uint8, stride int, slots *[16]int16, outputs *uint8, last, width, height int)
//
// The multiplication by 2048 gives the same result as (v + 8) >> 4.
TEXT ·addSlotsAsm(SB), NOSPLIT, $0-56
	MOVQ         dst+0(FP), DI
	MOVQ         stride+8(FP), BX
	MOVQ         slots+16(FP), SI
	MOVQ         outputs+24(FP), R8
	MOVQ         last+32(FP), R9
	XORL         R10, R10
	MOVQ         width+40(FP), CX
	MOVQ         height+48(FP), DX
	VPBROADCASTQ words2048<>(SB), Y7
	CMPQ         CX, $8
	JEQ          row8
	JLT          row4

row16:
	NEXT
	VPMULHRSW    (AX), Y7, Y0
	VPMOVZXBW    (DI), Y1
	VPADDW       Y1, Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB    X1, X0, X0
	VMOVDQU      X0, (DI)
	ADDQ         BX, DI
	DECQ         DX
	JNE          row16
	VZEROUPPER
	RET

row8:
	NEXT
	VPMULHRSW (AX), X7, X0
	VPMOVZXBW (DI), X1
	VPADDW    X1, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ     X0, (DI)
	ADDQ      BX, DI
	DECQ      DX
	JNE       row8
	VZEROUPPER
	RET

row4:
	NEXT
	VPMULHRSW (AX), X7, X0
	VMOVD     (DI), X1
	VPMOVZXBW X1, X1
	VPADDW    X1, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVD     X0, (DI)
	ADDQ      BX, DI
	DECQ      DX
	JNE       row4
	VZEROUPPER
	RET
