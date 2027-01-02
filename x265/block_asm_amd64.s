// Assembly code for the x265 encoder: copies, differences and sums of blocks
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

// The functions agree with those in common/x86/blockcopy8.asm and common/x86/pixel-util8.asm in x265 4.2, commit e444744c.

//go:build !purego

#include "textflag.h"

// BLOCKS gets the parameters that the functions with two inputs share: the output in DX, the inputs in SI and DI, the distances between
// their rows in R10, R8 and R9, the width in BX, and the number of rows in CX. The distances are numbers of values.
#define BLOCKS \
	MOVQ dst+0(FP), DX      \
	MOVQ strideD+8(FP), R10 \
	MOVQ a+16(FP), SI       \
	MOVQ strideA+24(FP), R8 \
	MOVQ b+32(FP), DI       \
	MOVQ strideB+40(FP), R9 \
	MOVQ width+48(FP), BX   \
	MOVQ height+56(FP), CX

// func moveRowsAsm(dst unsafe.Pointer, strideD int, src unsafe.Pointer, strideS, width, height int)
TEXT ·moveRowsAsm(SB), NOSPLIT, $0-48
	MOVQ dst+0(FP), DI
	MOVQ strideD+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ strideS+24(FP), R9
	MOVQ width+32(FP), BX
	MOVQ height+40(FP), CX
	CMPQ BX, $16
	JEQ  row16
	JGT  large
	CMPQ BX, $8
	JEQ  row8
row4:
	MOVL (SI), AX
	MOVL AX, (DI)
	ADDQ R9, SI
	ADDQ R8, DI
	DECQ CX
	JNE  row4
	RET
row8:
	MOVQ (SI), AX
	MOVQ AX, (DI)
	ADDQ R9, SI
	ADDQ R8, DI
	DECQ CX
	JNE  row8
	RET
row16:
	VMOVDQU (SI), X0
	VMOVDQU X0, (DI)
	ADDQ    R9, SI
	ADDQ    R8, DI
	DECQ    CX
	JNE     row16
	RET
large:
	CMPQ BX, $32
	JNE  wide
row32:
	VMOVDQU (SI), Y0
	VMOVDQU Y0, (DI)
	ADDQ    R9, SI
	ADDQ    R8, DI
	DECQ    CX
	JNE     row32
	VZEROUPPER
	RET
wide:
	XORQ AX, AX
next:
	VMOVDQU (SI)(AX*1), Y0
	VMOVDQU 32(SI)(AX*1), Y1
	VMOVDQU Y0, (DI)(AX*1)
	VMOVDQU Y1, 32(DI)(AX*1)
	ADDQ    $64, AX
	CMPQ    AX, BX
	JLT     next
	ADDQ    R9, SI
	ADDQ    R8, DI
	DECQ    CX
	JNE     wide
	VZEROUPPER
	RET

// func fillRowsAsm(dst unsafe.Pointer, stride, width, height int, pattern uint64)
TEXT ·fillRowsAsm(SB), NOSPLIT, $0-40
	MOVQ         dst+0(FP), DI
	MOVQ         stride+8(FP), R8
	MOVQ         width+16(FP), BX
	MOVQ         height+24(FP), CX
	MOVQ         pattern+32(FP), AX
	VPBROADCASTQ pattern+32(FP), Y0
	CMPQ         BX, $16
	JEQ          row16
	JGT          wide
	CMPQ         BX, $8
	JEQ          row8
row4:
	MOVL AX, (DI)
	ADDQ R8, DI
	DECQ CX
	JNE  row4
	VZEROUPPER
	RET
row8:
	MOVQ AX, (DI)
	ADDQ R8, DI
	DECQ CX
	JNE  row8
	VZEROUPPER
	RET
row16:
	VMOVDQU X0, (DI)
	ADDQ    R8, DI
	DECQ    CX
	JNE     row16
	VZEROUPPER
	RET
wide:
	XORQ AX, AX
next:
	VMOVDQU Y0, (DI)(AX*1)
	ADDQ    $32, AX
	CMPQ    AX, BX
	JLT     next
	ADDQ    R8, DI
	DECQ    CX
	JNE     wide
	VZEROUPPER
	RET

// func subtractAsm(dst *int16, strideD int, a *uint8, strideA int, b *uint8, strideB, width, height int)
TEXT ·subtractAsm(SB), NOSPLIT, $0-64
	BLOCKS
	ADDQ R10, R10
	CMPQ BX, $8
	JEQ  row8
	JGT  wide
row4:
	VMOVD     (SI), X0
	VMOVD     (DI), X1
	VPMOVZXBW X0, X0
	VPMOVZXBW X1, X1
	VPSUBW    X1, X0, X0
	VMOVQ     X0, (DX)
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       row4
	RET
row8:
	VPMOVZXBW (SI), X0
	VPMOVZXBW (DI), X1
	VPSUBW    X1, X0, X0
	VMOVDQU   X0, (DX)
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       row8
	RET
wide:
	XORQ AX, AX
next:
	VPMOVZXBW (SI)(AX*1), Y0
	VPMOVZXBW (DI)(AX*1), Y1
	VPSUBW    Y1, Y0, Y0
	VMOVDQU   Y0, (DX)(AX*2)
	ADDQ      $16, AX
	CMPQ      AX, BX
	JLT       next
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       wide
	VZEROUPPER
	RET

// func addResidualAsm(dst *uint8, strideD int, a *uint8, strideA int, b *int16, strideB, width, height int)
TEXT ·addResidualAsm(SB), NOSPLIT, $0-64
	BLOCKS
	ADDQ R9, R9
	CMPQ BX, $8
	JEQ  row8
	JGT  wide
row4:
	VMOVD     (SI), X0
	VMOVQ     (DI), X1
	VPMOVZXBW X0, X0
	VPADDSW   X1, X0, X0
	VPACKUSWB X0, X0, X0
	VMOVD     X0, (DX)
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       row4
	RET
row8:
	VPMOVZXBW (SI), X0
	VPADDSW   (DI), X0, X0
	VPACKUSWB X0, X0, X0
	VMOVQ     X0, (DX)
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       row8
	RET
wide:
	CMPQ BX, $16
	JNE  wide32
row16:
	VPMOVZXBW    (SI), Y0
	VPADDSW      (DI), Y0, Y0
	VEXTRACTI128 $1, Y0, X1
	VPACKUSWB    X1, X0, X0
	VMOVDQU      X0, (DX)
	ADDQ         R8, SI
	ADDQ         R9, DI
	ADDQ         R10, DX
	DECQ         CX
	JNE          row16
	VZEROUPPER
	RET
wide32:
	XORQ AX, AX
next:
	VPMOVZXBW (SI)(AX*1), Y0
	VPMOVZXBW 16(SI)(AX*1), Y1
	VPADDSW   (DI)(AX*2), Y0, Y0
	VPADDSW   32(DI)(AX*2), Y1, Y1
	VPACKUSWB Y1, Y0, Y0
	VPERMQ    $0xD8, Y0, Y0
	VMOVDQU   Y0, (DX)(AX*1)
	ADDQ      $32, AX
	CMPQ      AX, BX
	JLT       next
	ADDQ      R8, SI
	ADDQ      R9, DI
	ADDQ      R10, DX
	DECQ      CX
	JNE       wide32
	VZEROUPPER
	RET
