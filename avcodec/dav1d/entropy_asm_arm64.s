// dav1d, entropy decoder: assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

// The method is from src/arm/64/msac.S in dav1d 1.4.1.

//go:build !purego

#include "textflag.h"

DATA words32768<>+0(SB)/8, $0x8000800080008000
GLOBL words32768<>(SB), RODATA|NOPTR, $8

// The registers in all functions:
// R0: the reader, R1: the list, R2: window, R3: size, R4: count.
// R6 gets the position of the symbol. The macros use R8, R9, R10 and R11 for other values.
// V16, V17 and V18 are the parts of the table for the parameter last, and V19 has the value 32768 in all elements.

// LIMITS4 calculates the limits of the parts of the interval for 4 elements, and M gets the mask of the elements from the symbol.
#define LIMITS4 \
	FMOVD  (R1), F0             \
	LSRW   $8, R3, R8           \
	VDUP   R8, V2.H4            \
	VUSHR  $6, V0.H4, V1.H4     \
	VUMULL V2.H4, V1.H4, V1.S4  \
	VSHRN  $1, V1.S4, V1.H4     \
	VADD   V16.H4, V1.H4, V1.H4 \
	LSR    $48, R2, R8          \
	VDUP   R8, V3.H4            \
	VCMHS  V1.H4, V3.H4, V3.H4

// FIND4 finds the symbol in a list with 4 elements. R6 gets the symbol multiplied by 16.
#define FIND4 \
	LIMITS4                 \
	FMOVD F3, R6            \
	RBIT  R6, R6            \
	CLZ   R6, R6            \
	FMOVD F1, R8            \
	ORR   R8<<16, R3, R9    \
	LSR   R6, R8, R8        \
	LSR   R6, R9, R9        \
	AND   $0xFFFF, R8       \
	AND   $0xFFFF, R9       \
	SUBW  R8, R9, R3        \
	SUB   R8<<48, R2, R2

// ADAPT changes the probabilities in A. R8 is the number of bits for the shift. M is the mask from the limits, and it gets the result. MB
// is the same register as M. The number of the symbols is too small for a change by the shift. The macro also uses V5, V6 and V7.
#define ADAPT(A, M, MB) \
	NEG   R8, R9                 \
	VDUP  R9, V5.H8              \
	VSUB  A, V19.H8, V6.H8       \
	VUSHL V5.H8, V6.H8, V6.H8    \
	VUSHL V5.H8, A, V7.H8        \
	VADD  V6.H8, A, V6.H8        \
	VSUB  V7.H8, A, V7.H8        \
	VBSL  V6.B16, V7.B16, MB     \
	VADD  V17.H8, M, M           \
	VUMIN V18.H8, M, M

// ADAPT4 changes the probabilities in a list with 4 elements. The count of the symbols is the last element.
#define ADAPT4 \
	MOVHU 6(R1), R8 \
	LSRW  $4, R8    \
	ADDW  $5, R8    \
	ADAPT(V0.H8, V3.H8, V3.B16) \
	FMOVD F3, (R1)

// NORMALIZE makes the size at least 32768. It goes to refill if the window needs more bytes.
#define NORMALIZE(refill) \
	CLZW R3, R8     \
	SUBW $16, R8    \
	LSLW R8, R3     \
	LSL  R8, R2     \
	MOVW R4, R9     \
	SUBW R8, R4     \
	CMPW R8, R9     \
	BLO  refill

// REFILL puts 6 or 7 bytes in the window. It goes to end if there are less than 8 bytes.
#define REFILL(end) \
	MOVD 40(R0), R9  \
	MOVD 8(R0), R10  \
	ADD  $8, R9, R8  \
	CMP  R10, R8     \
	BGT  end         \
	FILL

// FILL is the part of REFILL after the check of the end. R8 gets the position of the first byte in the window, and R11 gets the number
// of bytes. A shift uses only 6 bits of its count, thus -8*R11 is 64 minus the number of bits.
#define FILL \
	MOVD 40(R0), R9       \
	MOVD 0(R0), R8        \
	MOVD (R8)(R9), R10    \
	REV  R10, R10         \
	MVN  R10, R10         \
	MOVW $40, R8          \
	SUBW R4, R8           \
	LSRW $3, R8, R11      \
	ADDW $1, R11          \
	ADD  R11, R9          \
	MOVD R9, 40(R0)       \
	ADDW R11<<3, R4, R4   \
	LSLW $3, R11          \
	NEG  R11, R11         \
	LSR  R11, R10         \
	ANDW $7, R8           \
	LSL  R8, R10          \
	ORR  R10, R2

#define LOADREADER \
	MOVD  24(R0), R2 \
	MOVWU 32(R0), R3 \
	MOVW  36(R0), R4

#define STOREREADER \
	MOVD R2, 24(R0) \
	MOVW R3, 32(R0) \
	MOVW R4, 36(R0)

// TABLE reads the first 8 elements of the table at R5.
#define TABLE \
	VLD1 (R5), [V16.H8]    \
	ADD  $32, R5, R8       \
	VLD1 (R8), [V17.H8]    \
	ADD  $64, R5, R8       \
	VLD1 (R8), [V18.H8]    \
	MOVD $32768, R8        \
	VDUP R8, V19.H8

// LIMITS8 calculates the limits for 8 elements. V2 has the size and V3 has the highest bits of the window.
#define LIMITS8(A, AL, V, VL, VS, T, TL, TS, LEAST, M) \
	VUSHR   $6, A, V          \
	VUMULL  V2.H4, VL, TS     \
	VUMULL2 V2.H8, V, VS      \
	VSHRN   $1, TS, TL        \
	VSHRN2  $1, VS, T         \
	VADD    LEAST, T, T       \
	VCMHS   T, V3.H8, M

// func symbolAsm(r *symbolReader, list *uint16, last int) int
TEXT ·symbolAsm(SB), 0, $64-32
	MOVD r+0(FP), R0
	MOVD list+8(FP), R1
	MOVD last+16(FP), R7
	LOADREADER
	MOVD $·symbolTables(SB), R5
	ADD  R7<<6, R5
	ADD  R7<<5, R5
	TABLE
	MOVBU 48(R0), R13
	CMP  $3, R7
	BGT  more
	FIND4
	LSR  $4, R6
	CBZ  R13, normalize

	// Lists with more than 3 symbols have one more bit in the shift.
	MOVHU (R1)(R7<<1), R8
	LSRW  $4, R8
	ADDW  $4, R8
	CMP   $3, R7
	CINC  EQ, R8, R8
	ADAPT(V0.H8, V3.H8, V3.B16)
	FMOVD F3, (R1)

normalize:
	MOVD R6, ret+24(FP)
	NORMALIZE(refill)

done:
	STOREREADER
	RET

refill:
	REFILL(end)
	JMP done

end:
	STOREREADER
	MOVD R0, 8(RSP)
	CALL ·refillReader(SB)
	RET

more:
	LSRW $8, R3, R8
	VDUP R8, V2.H8
	LSR  $48, R2, R8
	VDUP R8, V3.H8
	MOVH R3, 30(RSP)
	ADD  $32, RSP, R12
	CMP  $7, R7
	BGT  many
	VLD1 (R1), [V0.H8]
	LIMITS8(V0.H8, V0.H4, V1.H8, V1.H4, V1.S4, V4.H8, V4.H4, V4.S4, V16.H8, V20.H8)
	VST1 [V4.H8], (R12)
	VXTN V20.H8, V21.B8
	FMOVD F21, R6
	RBIT R6, R6
	CLZ  R6, R6
	LSR  $3, R6
	CBZ  R13, part
	MOVHU (R1)(R7<<1), R8
	LSRW  $4, R8
	ADDW  $5, R8
	ADAPT(V0.H8, V20.H8, V20.B16)
	VST1 [V20.H8], (R1)

part:
	ADD   R6<<1, R12
	MOVHU (R12), R8
	MOVHU -2(R12), R9
	SUBW  R8, R9, R3
	SUB   R8<<48, R2, R2
	JMP   normalize

many:
	ADD   $16, R5, R8
	VLD1  (R8), [V22.H8]
	VLD1  (R1), [V0.H8]
	ADD   $16, R1, R8
	VLD1  (R8), [V23.H8]
	LIMITS8(V0.H8, V0.H4, V1.H8, V1.H4, V1.S4, V4.H8, V4.H4, V4.S4, V16.H8, V20.H8)
	LIMITS8(V23.H8, V23.H4, V1.H8, V1.H4, V1.S4, V5.H8, V5.H4, V5.S4, V22.H8, V24.H8)
	VST1  [V4.H8, V5.H8], (R12)
	VXTN  V20.H8, V21.B8
	VXTN2 V24.H8, V21.B16
	VSHRN $4, V21.H8, V21.B8 // Each element now has 4 bits.
	FMOVD F21, R6
	RBIT  R6, R6
	CLZ   R6, R6
	LSR   $2, R6
	CBZ   R13, part
	MOVHU (R1)(R7<<1), R8
	LSRW  $4, R8
	ADDW  $5, R8
	ADAPT(V0.H8, V20.H8, V20.B16)
	ADD   $48, R5, R9
	VLD1  (R9), [V17.H8]
	ADD   $80, R5, R9
	VLD1  (R9), [V18.H8]
	ADAPT(V23.H8, V24.H8, V24.B16)
	VORR  V24.B16, V24.B16, V21.B16
	VST1  [V20.H8, V21.H8], (R1)
	JMP   part

// func largeTokenAsm(r *symbolReader, list *[4]uint16) int
TEXT ·largeTokenAsm(SB), 0, $32-24
	MOVD  r+0(FP), R0
	MOVD  list+8(FP), R1
	LOADREADER
	MOVD  $·symbolTables+288(SB), R5 // The table for the last symbol 3.
	TABLE
	MOVBU 48(R0), R13
	MOVD  $3, R7 // The result.

next:
	FIND4
	CBZ R13, normalize
	ADAPT4

normalize:
	ADD R6>>4, R7
	NORMALIZE(refill)

continue:
	CMP $48, R6
	BNE done
	CMP $15, R7
	BNE next

done:
	MOVD R7, ret+16(FP)
	STOREREADER
	RET

refill:
	REFILL(end)
	JMP continue

end: // Go puts the last bytes in the window.
	STOREREADER
	MOVD  R6, 16(RSP)
	MOVD  R7, 24(RSP)
	MOVD  R0, 8(RSP)
	CALL  ·refillReader(SB)
	MOVD  r+0(FP), R0
	MOVD  list+8(FP), R1
	MOVD  16(RSP), R6
	MOVD  24(RSP), R7
	MOVD  $·symbolTables+288(SB), R5
	TABLE
	MOVBU 48(R0), R13
	LOADREADER
	JMP   continue

// func adaptiveBitAsm(r *symbolReader, list *[2]uint16) bool
TEXT ·adaptiveBitAsm(SB), 0, $16-17
	MOVD  r+0(FP), R0
	MOVD  list+8(FP), R1
	LOADREADER
	MOVHU (R1), R6
	LSRW  $6, R6, R7
	LSRW  $8, R3, R8
	MULW  R8, R7, R7
	LSRW  $1, R7
	ADDW  $4, R7 // The size of the part for the value 1.
	SUBW  R7, R3
	SUBS  R7<<48, R2, R9
	CSEL  HS, R9, R2, R2
	CSELW LO, R7, R3, R3
	CSET  LO, R8
	MOVB  R8, ret+16(FP)
	CSETM LO, R11 // All bits are 1 for the value 1.
	MOVBU 48(R0), R8
	CBZ   R8, normalize
	MOVHU 2(R1), R8
	LSRW  $4, R8, R9
	ADDW  $4, R9
	CMPW  $32, R8
	CINCW LO, R8, R8
	MOVH  R8, 2(R1)

	// For the value 1, the change is the shifted difference to 32768. For the value 0, it is the negative shifted probability.
	ANDW $0x8000, R11, R7
	SUBW R7, R6, R8
	EORW R11, R8
	SUBW R11, R8 // The distance to the limit.
	LSRW R9, R8
	EORW R11, R8
	SUBW R11, R8
	SUBW R8, R6
	MOVH R6, (R1)

normalize:
	NORMALIZE(refill)

done:
	STOREREADER
	RET

refill:
	REFILL(end)
	JMP done

end:
	STOREREADER
	MOVD R0, 8(RSP)
	CALL ·refillReader(SB)
	RET

// func readSquareAsm(s *squareTokens)
//
// These registers have the fields of the structure at R19: index is in R20, next is in R21, stride is in R22, coefficients is in R23,
// levels is in R24, steps is in R25, small is in R26, and large is in R17. R16 is the last position in the stream with sufficient bytes.
// R7 has the step, R12 has the position, R14 has the sum of the three nearest levels, and R15 is the address of the level.
TEXT ·readSquareAsm(SB), NOSPLIT, $0-8
	MOVD  s+0(FP), R19
	MOVD  0(R19), R0
	LOADREADER
	MOVD  $·symbolTables+288(SB), R5 // The table for the last symbol 3.
	TABLE
	MOVBU 48(R0), R13
	MOVD  8(R0), R16
	SUB   $64, R16 // This is tokenReserve.
	MOVD  8(R19), R20
	MOVD  16(R19), R21
	MOVD  24(R19), R22
	MOVD  32(R19), R23
	MOVD  56(R19), R24
	MOVD  80(R19), R25
	MOVD  104(R19), R26
	MOVD  112(R19), R17

token:
	MOVD  40(R0), R8
	CMP   R16, R8
	BGT   done
	MOVWU (R25)(R20<<2), R7
	AND   $0xFFFF, R7, R12
	ADD   R24, R12, R15
	ADD   R22, R15, R8
	ADD   R22, R8, R9

	// The context comes from the sum of five levels.
	MOVBU 1(R15), R14
	MOVBU (R8), R10
	MOVBU 1(R8), R11
	ADD   R10, R14
	ADD   R11, R14
	MOVBU 2(R15), R10
	MOVBU (R9), R11
	ADD   R14, R10
	ADD   $64, R11
	ADD   R11, R10
	LSR   $7, R10
	MOVD  $4, R11
	CMP   R11, R10
	CSEL  HI, R11, R10, R10
	UBFX  $16, R7, $8, R11
	ADD   R11, R10
	ADD   R10<<3, R26, R1
	FIND4
	CBZ   R13, normalize
	ADAPT4

normalize:
	NORMALIZE(refill)

continue:
	CMP $48, R6
	BEQ large
	LSR $4, R6, R5
	ADD R5<<6, R5, R6 // The level is 0x41 multiplied by the token.

	// If the token is zero, the code writes zeros where there are zeros. This is faster than a jump that is difficult to predict.
write:
	MOVB R6, (R15)
	ORR  R5<<11, R21, R8
	CMP  $0, R5
	CSEL EQ, ZR, R8, R8
	CSEL NE, R12, R21, R21
	MOVW R8, (R23)(R12<<2)
	SUBS $1, R20
	BNE  token

done:
	MOVD R20, 8(R19)
	MOVD R21, 16(R19)
	STOREREADER
	RET

refill:
	FILL
	JMP continue

large:
	AND  $63, R14
	ADD  $1, R14
	LSR  $1, R14
	MOVD $6, R8
	CMP  R8, R14
	CSEL HI, R8, R14, R14
	ADD  R7>>24, R14
	ADD  R14<<3, R17, R1
	MOVD $3, R5 // The token.

more:
	FIND4
	CBZ R13, normalizeLarge
	ADAPT4

normalizeLarge:
	ADD R6>>4, R5
	NORMALIZE(refillLarge)

continueLarge:
	CMP $48, R6
	BNE end
	CMP $15, R5
	BNE more

end:
	ADD $0xC0, R5, R6 // This is largeToken.
	JMP write

refillLarge:
	FILL
	JMP continueLarge

// func readSignsAsm(s *signedTokens)
//
// R19 is the structure, R1 has the coefficients, R5 is the position of the token, R12 is the sum, R13 is the quantizer, R14 is the shift
// and R15 is the largest value. R16 is the last position in the stream with sufficient bytes.
TEXT ·readSignsAsm(SB), NOSPLIT, $0-8
	MOVD  s+0(FP), R19
	MOVD  0(R19), R0
	LOADREADER
	MOVD  8(R0), R16
	SUB   $64, R16 // This is tokenReserve.
	MOVD  8(R19), R1
	MOVD  32(R19), R5
	MOVWU 40(R19), R13
	MOVWU 44(R19), R14
	MOVWU 48(R19), R15
	MOVWU 52(R19), R12

token:
	MOVD  40(R0), R8
	CMP   R16, R8
	BGT   done
	MOVWU (R1)(R5<<2), R7
	LSRW  $11, R7, R6
	CMPW  $15, R6 // This is longToken.
	BEQ   done
	LSRW  $8, R3, R8
	LSLW  $7, R8
	ADDW  $4, R8 // The size of the part for a negative coefficient.
	SUBW  R8, R3
	SUBS  R8<<48, R2, R9
	CSEL  HS, R9, R2, R2
	CSELW LO, R8, R3, R3
	CSETMW LO, R17
	ADDW  R6, R12
	MULW  R13, R6, R6
	ANDW  $0xFFFFFF, R6
	LSRW  R14, R6
	SUBW  R17, R15, R8 // The limit is larger by one for a negative coefficient.
	CMPW  R8, R6
	CSELW HI, R8, R6, R6
	EORW  R17, R6
	SUBW  R17, R6
	MOVW  R6, (R1)(R5<<2)
	AND   $0x7FF, R7, R5
	NORMALIZE(refill)

continue:
	CBNZ R5, token

done:
	STOREREADER
	MOVD R5, 32(R19)
	MOVW R12, 52(R19)
	RET

refill:
	FILL
	JMP continue
