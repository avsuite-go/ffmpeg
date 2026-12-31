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

//go:build !purego

#include "textflag.h"

// The registers in all functions:
// R0: the decoder, R1: value, R2: spare bits, R3: width, R4: stateEntries, R5: the address of the context, R6: the symbol.
// The macros use R7, R8, R9 and R10 for other values.

// The functions keep the width in the highest 9 bits of a 32-bit register, thus the number of leading zeros is the shift that
// makes the width large again. R2 is the number of spare bits minus this shift of 23 bits.

// REFILL reads the subsequent 4 bytes.
#define REFILL \
	MOVD  48(R0), R8     \
	MOVD  24(R0), R9     \
	MOVWU (R9)(R8), R9   \
	REVW  R9, R9         \
	ORR   R1<<32, R9, R1 \
	ADD   $4, R8         \
	MOVD  R8, 48(R0)     \
	ADD   $32, R2

// ENTER loads the decoder.
#define ENTER(ready) \
	MOVD 0(R0), R1              \
	MOVD 8(R0), R2              \
	MOVWU 16(R0), R3            \
	LSLW $23, R3                \
	MOVD $·stateEntries(SB), R4 \
	SUBS $23, R2                \
	BGE  ready                  \
	REFILL

// LEAVE stores the decoder.
#define LEAVE \
	ADD  $23, R2    \
	LSRW $23, R3    \
	MOVD R1, 0(R0)  \
	MOVD R2, 8(R0)  \
	MOVW R3, 16(R0)

// READ reads one symbol. The lowest bit of R6 is the symbol.
#define READ(ready) \
	MOVBU (R5), R6          \
	MOVD  (R4)(R6<<3), R7   \
	LSRW  $26, R3, R8       \
	ANDW  $24, R8           \
	LSR   R8, R7, R9        \
	ANDW  $0x7F800000, R9   \
	SUBW  R9, R3            \
	LSL   R2, R3, R8        \
	SUBS  R8, R1, R10       \
	CSEL  HS, R10, R1, R1   \
	CSELW HS, R9, R3, R3    \
	CSETMW HS, R8           \
	EORW  R8, R6            \
	ANDW  $8, R8            \
	LSRW  R8, R7, R7        \
	MOVB  R7, (R5)          \
	CLZW  R3, R8            \
	LSLW  R8, R3            \
	SUBS  R8, R2            \
	BGE   ready             \
	REFILL

// DIRECT reads one symbol that has the same probability for both values. After it, the condition HS tells if the symbol is 1.
#define DIRECT(ready) \
	SUBS $1, R2           \
	BGE  ready            \
	REFILL                \
ready:                    \
	LSL  R2, R3, R8       \
	SUBS R8, R1, R9       \
	CSEL HS, R9, R1, R1

// func positionsAsm(d *Decoder, significant, last *uint8, offsets *uint8, length int, ends *uint8, to *uint8) int
TEXT ·positionsAsm(SB), NOSPLIT, $0-64
	MOVD d+0(FP), R0
	MOVD significant+8(FP), R11
	MOVD last+16(FP), R12
	MOVD offsets+24(FP), R13
	MOVD length+32(FP), R14
	MOVD ends+40(FP), R15
	MOVD to+48(FP), R16
	MOVD R16, R19
	ENTER(entered)

entered:
	MOVD ZR, R17

next:
	MOVBU (R13)(R17), R5
	ADD   R11, R5
	READ(found)

found:
	TBZ   $0, R6, continue
	MOVB  R17, (R16)
	ADD   $1, R16
	MOVBU (R15)(R17), R5
	ADD   R12, R5
	READ(final)

final:
	TBNZ $0, R6, end

continue:
	ADD  $1, R17
	CMP  R14, R17
	BLT  next
	MOVB R17, (R16)
	ADD  $1, R16

end:
	LEAVE
	SUB  R19, R16
	MOVD R16, ret+56(FP)
	RET

// func levelsAsm(d *Decoder, states *uint8, tables *LevelTables, count int, to *int32)
TEXT ·levelsAsm(SB), NOSPLIT, $0-40
	MOVD d+0(FP), R0
	MOVD states+8(FP), R11
	MOVD tables+16(FP), R12
	MOVD count+24(FP), R13
	MOVD to+32(FP), R14
	ENTER(entered)

entered:
	MOVD ZR, R15 // The index in the tables. It depends on the levels before this one.

next:
	ADD   R15, R12, R17
	MOVBU (R17), R5
	ADD   R11, R5
	READ(first)

first:
	MOVW  $1, R16
	TBNZ  $0, R6, large
	MOVBU 16(R17), R15
	JMP   sign

large:
	MOVBU 8(R17), R5
	ADD   R11, R5
	MOVBU 24(R17), R15
	MOVW  $2, R16

more:
	READ(check)

check:
	TBZ  $0, R6, sign
	ADDW $1, R16
	CMPW $15, R16
	BLT  more

	// The other part of the level has R17 bits after its first bit.
	MOVW ZR, R17

prefix:
	DIRECT(prefixReady)
	BLO  suffix
	CMPW $23, R17
	BGE  suffix
	ADDW $1, R17
	JMP  prefix

suffix:
	MOVW $1, R16
	CBZW R17, join

bit:
	DIRECT(bitReady)
	CSET HS, R8
	ADDW R16<<1, R8, R16
	SUBW $1, R17
	CBNZW R17, bit

join:
	ADDW $14, R16

sign:
	DIRECT(signReady)
	CNEGW HS, R16, R16
	MOVW.P R16, 4(R14)
	SUB  $1, R13
	CBNZ R13, next
	LEAVE
	RET

// func flagsAsm(d *Decoder, states *[9]uint8, contexts *[16]uint8, start, count int, list *[16]uint8) int
TEXT ·flagsAsm(SB), NOSPLIT, $0-56
	MOVD d+0(FP), R0
	MOVD states+8(FP), R11
	MOVD contexts+16(FP), R12
	MOVD start+24(FP), R13
	MOVD count+32(FP), R14
	MOVD list+40(FP), R15
	ENTER(next)

next:
	MOVBU (R12)(R13), R5
	ADD   R11, R5
	READ(ready)

ready:
	// The function writes each position, but the number increases only if the symbol is 1.
	MOVB R13, (R15)(R14)
	ANDW $1, R6
	ADD  R6, R14
	SUBS $1, R13
	BNE  next
	LEAVE
	MOVD R14, ret+48(FP)
	RET
