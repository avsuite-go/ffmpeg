// Assembly code for arithmetic decoding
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

// Based on libavcodec/x86/h264_cabac.c in FFmpeg 9.1.

//go:build !purego

#include "textflag.h"

// REFILL reads the subsequent 4 bytes.
#define REFILL \
	MOVQ   48(DI), CX     \
	MOVQ   24(DI), DX     \
	MOVL   (DX)(CX*1), DX \
	BSWAPL DX             \
	SHLQ   $32, R8        \
	ORQ    DX, R8         \
	ADDQ   $4, CX         \
	MOVQ   CX, 48(DI)     \
	ADDQ   $32, R9

// The functions keep the width in the highest 9 bits of a 32-bit register, thus the number of leading zeros is the shift that
// makes the width large again. R9 is the number of spare bits minus this shift of 23 bits.

// ENTER loads the decoder at DI.
#define ENTER(ready) \
	MOVQ 0(DI), R8              \
	MOVQ 8(DI), R9              \
	MOVL 16(DI), R10            \
	SHLL $23, R10               \
	LEAQ ·stateEntries(SB), R12 \
	SUBQ $23, R9                \
	JGE  ready                  \
	REFILL

// LEAVE stores the decoder at DI.
#define LEAVE \
	ADDQ $23, R9    \
	SHRL $23, R10   \
	MOVQ R8, 0(DI)  \
	MOVQ R9, 8(DI)  \
	MOVL R10, 16(DI)

// READ reads one symbol. R15 is the address of the context. The lowest bit of AX is the symbol.
// DI: the decoder, R8: value, R9: spare bits, R10: width, R12: stateEntries.
#define READ(ready) \
	MOVBLZX (R15), AX        \
	MOVQ    (R12)(AX*8), BX  \
	MOVL    R10, CX          \
	SHRL    $26, CX          \
	ANDL    $24, CX          \
	SHRXQ   CX, BX, DX       \
	ANDL    $0x7F800000, DX  \
	SUBL    DX, R10          \
	SHLXQ   R9, R10, CX      \
	MOVQ    R8, R13          \
	SUBQ    CX, R13          \
	CMOVQCC R13, R8          \
	CMOVLCC DX, R10          \
	SBBL    CX, CX           \
	NOTL    CX               \
	XORL    CX, AX           \
	ANDL    $8, CX           \
	SHRXL   CX, BX, BX       \
	MOVB    BX, (R15)        \
	LZCNTL  R10, CX          \
	SHLXL   CX, R10, R10     \
	SUBQ    CX, R9           \
	JGE     ready            \
	REFILL

// DIRECT reads one symbol that has the same probability for both values. CX is 0 if the symbol is 1, and -1 if it is 0.
#define DIRECT(ready) \
	DECQ    R9          \
	JGE     ready       \
	REFILL              \
ready:                  \
	SHLXQ   R9, R10, DX \
	MOVQ    R8, CX      \
	SUBQ    DX, CX      \
	CMOVQCC CX, R8      \
	SBBL    CX, CX

// func positionsBMI2(d *Decoder, significant, last *uint8, offsets *uint8, length int, ends *uint8, to *uint8) int
TEXT ·positionsBMI2(SB), NOSPLIT, $0-64
	MOVQ d+0(FP), DI
	MOVQ to+48(FP), SI
	ENTER(entered)

entered:
	XORL R11, R11

next:
	MOVQ    offsets+24(FP), CX
	MOVBLZX (CX)(R11*1), R15
	ADDQ    significant+8(FP), R15
	READ(found)

found:
	TESTB $1, AX
	JEQ   continue
	MOVB  R11, (SI)
	INCQ  SI
	MOVQ    ends+40(FP), CX
	MOVBLZX (CX)(R11*1), R15
	ADDQ    last+16(FP), R15
	READ(final)

final:
	TESTB $1, AX
	JNE   end

continue:
	INCQ R11
	CMPQ R11, length+32(FP)
	JLT  next
	MOVB R11, (SI)
	INCQ SI

end:
	LEAVE
	SUBQ to+48(FP), SI
	MOVQ SI, ret+56(FP)
	RET

// func levelsBMI2(d *Decoder, states *uint8, tables *LevelTables, count int, to *int32)
TEXT ·levelsBMI2(SB), NOSPLIT, $0-40
	MOVQ d+0(FP), DI
	MOVQ to+32(FP), SI
	ENTER(entered)

entered:
	XORL R11, R11 // The index in the tables. It depends on the levels before this one.

next:
	MOVQ    tables+16(FP), CX
	MOVBLZX (CX)(R11*1), R15
	ADDQ    states+8(FP), R15
	READ(first)

first:
	MOVQ    tables+16(FP), CX
	TESTB   $1, AX
	JNE     large
	MOVBLZX 16(CX)(R11*1), R11
	MOVL    $1, R14
	JMP     sign

large:
	MOVBLZX 8(CX)(R11*1), R15
	ADDQ    states+8(FP), R15
	MOVBLZX 24(CX)(R11*1), R11
	MOVL    $2, R14

more:
	READ(check)

check:
	TESTB $1, AX
	JEQ   sign
	INCL  R14
	CMPL  R14, $15
	JLT   more

	// The other part of the level has R15 bits after its first bit.
	XORL R15, R15

prefix:
	DIRECT(prefixReady)
	TESTL CX, CX
	JNE   suffix
	CMPL  R15, $23
	JGE   suffix
	INCL  R15
	JMP   prefix

suffix:
	MOVL  $1, R14
	TESTL R15, R15
	JEQ   join

bit:
	DIRECT(bitReady)
	LEAL 1(CX)(R14*2), R14
	DECL R15
	JNE  bit

join:
	ADDL $14, R14

sign:
	DIRECT(signReady)
	NOTL CX
	XORL CX, R14
	SUBL CX, R14
	MOVL R14, (SI)
	ADDQ $4, SI
	DECQ count+24(FP)
	JNZ  next

	LEAVE
	RET

// func flagsBMI2(d *Decoder, states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int
TEXT ·flagsBMI2(SB), NOSPLIT, $0-56
	MOVQ d+0(FP), DI
	MOVQ start+24(FP), R11
	MOVQ count+32(FP), SI
	MOVQ contexts+16(FP), R14
	ENTER(next)

next:
	MOVBLZX (R14)(R11*1), R15
	ADDQ    states+8(FP), R15
	READ(ready)

ready:
	// The function writes each position, but the number increases only if the symbol is 1.
	MOVQ list+40(FP), CX
	MOVB R11, (CX)(SI*1)
	ANDL $1, AX
	ADDQ AX, SI
	DECQ R11
	JNE  next
	LEAVE
	MOVQ SI, ret+48(FP)
	RET

// func symbolAsm(d *Decoder, state *uint8) int
TEXT ·symbolAsm(SB), NOSPLIT, $0-24
	CMPB ·hasBMI2(SB), $0
	JEQ  plain
	MOVQ d+0(FP), DI
	MOVQ state+8(FP), R15

	// This is READ, but the refill is different, because it is possible that this is the end of the data.
	MOVQ    8(DI), R9
	MOVL    16(DI), R10
	LEAQ    ·stateEntries(SB), R12
	MOVQ    0(DI), R8
	MOVBLZX (R15), AX
	MOVQ    (R12)(AX*8), BX
	MOVL    R10, CX
	SHRL    $3, CX
	ANDL    $24, CX
	SHRXQ   CX, BX, DX
	SHRL    $23, DX
	ANDL    $0xFF, DX
	SUBL    DX, R10
	SHLXQ   R9, R10, CX
	MOVQ    R8, R13
	SUBQ    CX, R13
	CMOVQCC R13, R8
	CMOVLCC DX, R10
	SBBL    CX, CX
	NOTL    CX
	XORL    CX, AX
	ANDL    $8, CX
	SHRXL   CX, BX, BX
	MOVB    BX, (R15)
	LZCNTL  R10, CX
	SUBL    $23, CX
	SHLXL   CX, R10, R10
	ANDL    $1, AX
	MOVQ    AX, ret+16(FP)
	SUBQ    CX, R9
	JLT     refill

store:
	MOVQ R8, 0(DI)
	MOVQ R9, 8(DI)
	MOVL R10, 16(DI)
	RET

refill:
	MOVQ 48(DI), CX
	ADDQ $4, CX
	CMPQ CX, 32(DI)
	JGT  last
	REFILL
	JMP  store

last:
	MOVQ R8, 0(DI)
	MOVQ R9, 8(DI)
	MOVL R10, 16(DI)
	JMP  ·refillDecoder(SB)

plain:
	JMP ·symbolPlain(SB)
