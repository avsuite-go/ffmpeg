// Assembly code for the x265 encoder: the predictions from the same picture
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

// The functions agree with those in common/x86/intrapred8.asm in x265 4.2, commit e444744c.

//go:build !purego

#include "textflag.h"

// The factors for the left and the right sample of a row in the planar prediction, for blocks with 4, 8, 16 and 32 columns. The position
// of the factors for a size is two times the size, less 8.
DATA planarFactors<>+0(SB)/8, $0x0400030102020103
DATA planarFactors<>+8(SB)/8, $0x0404030502060107
DATA planarFactors<>+16(SB)/8, $0x0800070106020503
DATA planarFactors<>+24(SB)/8, $0x040C030D020E010F
DATA planarFactors<>+32(SB)/8, $0x08080709060A050B
DATA planarFactors<>+40(SB)/8, $0x0C040B050A060907
DATA planarFactors<>+48(SB)/8, $0x10000F010E020D03
DATA planarFactors<>+56(SB)/8, $0x041C031D021E011F
DATA planarFactors<>+64(SB)/8, $0x08180719061A051B
DATA planarFactors<>+72(SB)/8, $0x0C140B150A160917
DATA planarFactors<>+80(SB)/8, $0x10100F110E120D13
DATA planarFactors<>+88(SB)/8, $0x140C130D120E110F
DATA planarFactors<>+96(SB)/8, $0x18081709160A150B
DATA planarFactors<>+104(SB)/8, $0x1C041B051A061907
DATA planarFactors<>+112(SB)/8, $0x20001F011E021D03
GLOBL planarFactors<>(SB), RODATA|NOPTR, $120

// The factors for two adjacent samples at each position between them.
DATA slantFactors<>+0(SB)/8, $0x031D021E011F0020
DATA slantFactors<>+8(SB)/8, $0x0719061A051B041C
DATA slantFactors<>+16(SB)/8, $0x0B150A1609170818
DATA slantFactors<>+24(SB)/8, $0x0F110E120D130C14
DATA slantFactors<>+32(SB)/8, $0x130D120E110F1010
DATA slantFactors<>+40(SB)/8, $0x1709160A150B140C
DATA slantFactors<>+48(SB)/8, $0x1B051A0619071808
DATA slantFactors<>+56(SB)/8, $0x1F011E021D031C04
GLOBL slantFactors<>(SB), RODATA|NOPTR, $64

// The instruction VPMULHRSW and this factor give the division by 32 with rounding.
DATA divide32<>+0(SB)/4, $0x04000400
GLOBL divide32<>(SB), RODATA|NOPTR, $4

// The order that exchanges the rows and the columns of 4x4 samples.
DATA turn4<>+0(SB)/8, $0x0D0905010C080400
DATA turn4<>+8(SB)/8, $0x0F0B07030E0A0602
GLOBL turn4<>(SB), RODATA|NOPTR, $16


// PLANARROW calculates the part of a planar prediction that depends on the left and the right sample. AX gets the left sample.
#define PLANARROW(OUT, X) \
	MOVBLZX      (DI), AX \
	INCQ         DI       \
	ORL          BX, AX   \
	VMOVD        AX, X    \
	VPBROADCASTW X, OUT

// func planarAsm(dst *uint8, stride int, edge *uint8, size int)
TEXT ·planarAsm(SB), NOSPLIT, $0-32
	MOVQ dst+0(FP), DX
	MOVQ stride+8(FP), R8
	MOVQ edge+16(FP), SI
	MOVQ size+24(FP), CX
	INCQ SI                         // The samples above the block.
	LEAQ (SI)(CX*2), DI             // The samples at the left side.
	MOVBLZX (SI)(CX*1), BX          // The sample at the right end.
	SHLL    $8, BX
	VPBROADCASTB (DI)(CX*1), Y5     // The sample at the lower end.
	VPMOVZXBW    X5, Y5
	VMOVD        CX, X6
	VPBROADCASTW X6, Y6
	LEAQ         planarFactors<>(SB), R9
	// Y0 and Y1 have the sums of the parts that depend on the column. Y2 and Y3 have their changes for each row.
	CMPQ CX, $16
	JEQ  size16
	JGT  size32
	CMPQ CX, $8
	JEQ  size8
	VMOVD     (SI), X0
	VPMOVZXBW X0, X0
	VPSUBW    X0, X5, X2
	VPSLLW    $2, X0, X0
	VPADDW    X6, X0, X0
	VMOVQ     (R9), X4
row4:
	PLANARROW(X7, X7)
	VPMADDUBSW X4, X7, X7
	VPADDW     X2, X0, X0
	VPADDW     X0, X7, X7
	VPSRLW     $3, X7, X7
	VPACKUSWB  X7, X7, X7
	VMOVD      X7, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row4
	VZEROUPPER
	RET
size8:
	VPMOVZXBW (SI), X0
	VPSUBW    X0, X5, X2
	VPSLLW    $3, X0, X0
	VPADDW    X6, X0, X0
	VMOVDQU   8(R9), X4
row8:
	PLANARROW(X7, X7)
	VPMADDUBSW X4, X7, X7
	VPADDW     X2, X0, X0
	VPADDW     X0, X7, X7
	VPSRLW     $4, X7, X7
	VPACKUSWB  X7, X7, X7
	VMOVQ      X7, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row8
	VZEROUPPER
	RET
size16:
	VPMOVZXBW (SI), Y0
	VPSUBW    Y0, Y5, Y2
	VPSLLW    $4, Y0, Y0
	VPADDW    Y6, Y0, Y0
	VMOVDQU   24(R9), Y4
row16:
	PLANARROW(Y7, X7)
	VPMADDUBSW   Y4, Y7, Y7
	VPADDW       Y2, Y0, Y0
	VPADDW       Y0, Y7, Y7
	VPSRLW       $5, Y7, Y7
	VEXTRACTI128 $1, Y7, X8
	VPACKUSWB    X8, X7, X7
	VMOVDQU      X7, (DX)
	ADDQ         R8, DX
	DECQ         CX
	JNE          row16
	VZEROUPPER
	RET
size32:
	VPMOVZXBW (SI), Y0
	VPMOVZXBW 16(SI), Y1
	VPSUBW    Y0, Y5, Y2
	VPSUBW    Y1, Y5, Y3
	VPSLLW    $5, Y0, Y0
	VPSLLW    $5, Y1, Y1
	VPADDW    Y6, Y0, Y0
	VPADDW    Y6, Y1, Y1
	VMOVDQU   56(R9), Y4
	VMOVDQU   88(R9), Y5
row32:
	PLANARROW(Y8, X8)
	VPMADDUBSW Y4, Y8, Y7
	VPMADDUBSW Y5, Y8, Y8
	VPADDW     Y2, Y0, Y0
	VPADDW     Y3, Y1, Y1
	VPADDW     Y0, Y7, Y7
	VPADDW     Y1, Y8, Y8
	VPSRLW     $6, Y7, Y7
	VPSRLW     $6, Y8, Y8
	VPACKUSWB  Y8, Y7, Y7
	VPERMQ     $0xD8, Y7, Y7
	VMOVDQU    Y7, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row32
	VZEROUPPER
	RET

// SLANTPOSITION goes to the next row. AX gets the position of its first sample, and Y4 gets the factors.
#define SLANTPOSITION \
	ADDQ         R9, R10 \
	MOVQ         R10, AX \
	MOVQ         R10, R11 \
	SARQ         $5, AX  \
	ANDL         $31, R11 \
	VPBROADCASTW (BX)(R11*2), Y4

// func slantAsm(dst *uint8, stride int, line *uint8, size, angle int)
TEXT ·slantAsm(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DX
	MOVQ stride+8(FP), R8
	MOVQ line+16(FP), SI
	MOVQ size+24(FP), CX
	MOVQ angle+32(FP), R9
	XORQ R10, R10
	LEAQ slantFactors<>(SB), BX
	VPBROADCASTD divide32<>(SB), Y5
	CMPQ CX, $16
	JEQ  row16
	JGT  row32
	CMPQ CX, $8
	JEQ  row8
row4:
	SLANTPOSITION
	VMOVD      (SI)(AX*1), X0
	VMOVD      1(SI)(AX*1), X1
	VPUNPCKLBW X1, X0, X0
	VPMADDUBSW X4, X0, X0
	VPMULHRSW  X5, X0, X0
	VPACKUSWB  X0, X0, X0
	VMOVD      X0, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row4
	VZEROUPPER
	RET
row8:
	SLANTPOSITION
	VMOVQ      (SI)(AX*1), X0
	VMOVQ      1(SI)(AX*1), X1
	VPUNPCKLBW X1, X0, X0
	VPMADDUBSW X4, X0, X0
	VPMULHRSW  X5, X0, X0
	VPACKUSWB  X0, X0, X0
	VMOVQ      X0, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row8
	VZEROUPPER
	RET
row16:
	SLANTPOSITION
	VMOVDQU    (SI)(AX*1), X0
	VMOVDQU    1(SI)(AX*1), X1
	VPUNPCKLBW X1, X0, X2
	VPUNPCKHBW X1, X0, X3
	VPMADDUBSW X4, X2, X2
	VPMADDUBSW X4, X3, X3
	VPMULHRSW  X5, X2, X2
	VPMULHRSW  X5, X3, X3
	VPACKUSWB  X3, X2, X2
	VMOVDQU    X2, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row16
	VZEROUPPER
	RET
row32:
	SLANTPOSITION
	VMOVDQU    (SI)(AX*1), Y0
	VMOVDQU    1(SI)(AX*1), Y1
	VPUNPCKLBW Y1, Y0, Y2
	VPUNPCKHBW Y1, Y0, Y3
	VPMADDUBSW Y4, Y2, Y2
	VPMADDUBSW Y4, Y3, Y3
	VPMULHRSW  Y5, Y2, Y2
	VPMULHRSW  Y5, Y3, Y3
	VPACKUSWB  Y3, Y2, Y2
	VMOVDQU    Y2, (DX)
	ADDQ       R8, DX
	DECQ       CX
	JNE        row32
	VZEROUPPER
	RET

// TWOROWS reads a row, and the row that is eight rows below it, for 16 columns.
#define TWOROWS(upper, lower, X, Y) \
	VMOVDQU     upper, X       \
	VINSERTI128 $1, lower, Y, Y

// TWOCOLUMNS writes two rows of the output, which are two columns of the input.
#define TWOCOLUMNS(X, Y, first, second) \
	VPERMQ       $0xD8, Y, Y   \
	VMOVDQU      X, first      \
	VEXTRACTI128 $1, Y, second

// func turnAsm(dst *uint8, strideD int, src *uint8, strideS, size int)
TEXT ·turnAsm(SB), NOSPLIT, $0-40
	MOVQ dst+0(FP), DI
	MOVQ strideD+8(FP), R8
	MOVQ src+16(FP), SI
	MOVQ strideS+24(FP), R9
	LEAQ (R8)(R8*2), R10
	LEAQ (R9)(R9*2), R11
	MOVQ size+32(FP), CX
	CMPQ CX, $8
	JEQ  size8
	JGT  size16
	VMOVD   (SI), X0
	VPINSRD $1, (SI)(R9*1), X0, X0
	VPINSRD $2, (SI)(R9*2), X0, X0
	VPINSRD $3, (SI)(R11*1), X0, X0
	VPSHUFB turn4<>(SB), X0, X0
	VMOVD   X0, (DI)
	VPEXTRD $1, X0, (DI)(R8*1)
	VPEXTRD $2, X0, (DI)(R8*2)
	VPEXTRD $3, X0, (DI)(R10*1)
	RET
size8:
	LEAQ       (SI)(R9*4), AX
	LEAQ       (DI)(R8*4), BX
	VMOVQ      (SI), X0
	VMOVQ      (SI)(R9*1), X1
	VMOVQ      (SI)(R9*2), X2
	VMOVQ      (SI)(R11*1), X3
	VMOVQ      (AX), X4
	VMOVQ      (AX)(R9*1), X5
	VMOVQ      (AX)(R9*2), X6
	VMOVQ      (AX)(R11*1), X7
	VPUNPCKLBW X1, X0, X0
	VPUNPCKLBW X3, X2, X2
	VPUNPCKLBW X5, X4, X4
	VPUNPCKLBW X7, X6, X6
	VPUNPCKHWD X2, X0, X1
	VPUNPCKLWD X2, X0, X0
	VPUNPCKHWD X6, X4, X5
	VPUNPCKLWD X6, X4, X4
	VPUNPCKLDQ X4, X0, X2
	VPUNPCKHDQ X4, X0, X3
	VPUNPCKLDQ X5, X1, X6
	VPUNPCKHDQ X5, X1, X7
	VMOVQ      X2, (DI)
	VMOVHPS    X2, (DI)(R8*1)
	VMOVQ      X3, (DI)(R8*2)
	VMOVHPS    X3, (DI)(R10*1)
	VMOVQ      X6, (BX)
	VMOVHPS    X6, (BX)(R8*1)
	VMOVQ      X7, (BX)(R8*2)
	VMOVHPS    X7, (BX)(R10*1)
	RET
size16:
	LEAQ (SI)(R9*8), AX
	TWOROWS((SI), (AX), X0, Y0)
	TWOROWS((SI)(R9*1), (AX)(R9*1), X1, Y1)
	TWOROWS((SI)(R9*2), (AX)(R9*2), X2, Y2)
	TWOROWS((SI)(R11*1), (AX)(R11*1), X3, Y3)
	LEAQ (SI)(R9*4), SI
	LEAQ (AX)(R9*4), AX
	TWOROWS((SI), (AX), X4, Y4)
	TWOROWS((SI)(R9*1), (AX)(R9*1), X5, Y5)
	TWOROWS((SI)(R9*2), (AX)(R9*2), X6, Y6)
	TWOROWS((SI)(R11*1), (AX)(R11*1), X7, Y7)
	VPUNPCKLBW Y1, Y0, Y8
	VPUNPCKHBW Y1, Y0, Y9
	VPUNPCKLBW Y3, Y2, Y10
	VPUNPCKHBW Y3, Y2, Y11
	VPUNPCKLBW Y5, Y4, Y12
	VPUNPCKHBW Y5, Y4, Y13
	VPUNPCKLBW Y7, Y6, Y14
	VPUNPCKHBW Y7, Y6, Y15
	VPUNPCKLWD Y10, Y8, Y0  // The columns 0 to 3 of the rows 0 to 3, and of the rows 8 to 11.
	VPUNPCKHWD Y10, Y8, Y1
	VPUNPCKLWD Y11, Y9, Y2
	VPUNPCKHWD Y11, Y9, Y3
	VPUNPCKLWD Y14, Y12, Y4
	VPUNPCKHWD Y14, Y12, Y5
	VPUNPCKLWD Y15, Y13, Y6
	VPUNPCKHWD Y15, Y13, Y7
	VPUNPCKLDQ Y4, Y0, Y8
	VPUNPCKHDQ Y4, Y0, Y9
	VPUNPCKLDQ Y5, Y1, Y10
	VPUNPCKHDQ Y5, Y1, Y11
	VPUNPCKLDQ Y6, Y2, Y12
	VPUNPCKHDQ Y6, Y2, Y13
	VPUNPCKLDQ Y7, Y3, Y14
	VPUNPCKHDQ Y7, Y3, Y15
	TWOCOLUMNS(X8, Y8, (DI), (DI)(R8*1))
	TWOCOLUMNS(X9, Y9, (DI)(R8*2), (DI)(R10*1))
	LEAQ (DI)(R8*4), DI
	TWOCOLUMNS(X10, Y10, (DI), (DI)(R8*1))
	TWOCOLUMNS(X11, Y11, (DI)(R8*2), (DI)(R10*1))
	LEAQ (DI)(R8*4), DI
	TWOCOLUMNS(X12, Y12, (DI), (DI)(R8*1))
	TWOCOLUMNS(X13, Y13, (DI)(R8*2), (DI)(R10*1))
	LEAQ (DI)(R8*4), DI
	TWOCOLUMNS(X14, Y14, (DI), (DI)(R8*1))
	TWOCOLUMNS(X15, Y15, (DI)(R8*2), (DI)(R10*1))
	VZEROUPPER
	RET
