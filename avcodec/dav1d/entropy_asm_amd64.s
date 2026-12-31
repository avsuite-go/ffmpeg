// dav1d, entropy decoder: assembly code
// Copyright © 2018, VideoLAN and dav1d authors
// Copyright © 2018, Two Orioles, LLC
// The file COPYING has the licence.

// The method is from src/x86/msac.asm in dav1d 1.4.1.

//go:build !purego

#include "funcdata.h"
#include "textflag.h"

DATA words32768<>+0(SB)/8, $0x8000800080008000
GLOBL words32768<>(SB), RODATA|NOPTR, $8

// The registers in all functions:
// DI: the reader, SI: the list, R8: window, R9: size, R10: count.

// FIND finds the symbol. AX gets the symbol multiplied by 2. M gets the mask of the elements from the symbol. The function has 16 bytes
// at 0(SP) and then the space for one vector. R12 is the address of the table for the parameter last.
#define FIND(load, A, V, S, SX, M, Z) \
	load         (SI), A \
	MOVL         R9, CX \
	ANDL         $0xFF00, CX \
	VMOVD        CX, SX \
	VPBROADCASTW SX, S \
	VPSRLW       $6, A, V \
	VPSLLW       $7, V, V \
	VPMULHUW     S, V, V \
	VPADDW       (R12), V, V \
	MOVW         R9, 14(SP) \
	VMOVDQU      V, 16(SP) \
	MOVQ         R8, CX \
	SHRQ         $48, CX \
	VMOVD        CX, SX \
	VPBROADCASTW SX, S \
	VPSUBUSW     S, V, M \
	VPXOR        Z, Z, Z \
	VPCMPEQW     Z, M, M \
	VPMOVMSKB    M, AX \
	TZCNTL       AX, AX \
	MOVWLZX      16(SP)(AX*1), CX \
	MOVWLZX      14(SP)(AX*1), R9 \
	SUBL         CX, R9 \
	SHLQ         $48, CX \
	SUBQ         CX, R8

// ADAPT changes the probabilities. DX is the number of bits for the shift. It needs A, M and Z from FIND. V gets the increase for
// the elements before the symbol, and S gets the decrease for the others. The number of the symbols does not decrease.
#define ADAPT(store, A, V, S, M, Z, K) \
	VMOVD        DX, X7 \
	VPBROADCASTQ words32768<>(SB), V \
	VPSUBW       A, V, V \
	VPSRLW       X7, V, V \
	VPANDN       V, M, V \
	VPSRLW       X7, A, S \
	VPAND        M, S, S \
	VMOVDQU      32(R12), K \
	VPCMPEQW     K, Z, Z \
	VPAND        Z, S, S \
	VPADDW       V, A, A \
	VPSUBW       S, A, A \
	VPADDW       K, A, A \
	VPMINUW      64(R12), A, A \
	store        A, (SI)

// NORMALIZE makes the size at least 32768. It goes to refill if the window needs more bytes.
#define NORMALIZE(refill) \
	LZCNTL R9, CX \
	SUBL   $16, CX \
	SHLXL  CX, R9, R9 \
	SHLXQ  CX, R8, R8 \
	MOVL   R10, DX \
	SUBL   CX, R10 \
	CMPL   DX, CX \
	JCS    refill

// REFILL puts 6 or 7 bytes in the window. It goes to end if there are less than 8 bytes. CX gets the position of the first byte in the
// window, and R11 gets the number of bytes. A shift uses only 6 bits of its count, thus -8*R11 is 64 minus the number of bits.
#define REFILL(end) \
	MOVQ   40(DI), DX \
	LEAQ   8(DX), CX \
	CMPQ   CX, 8(DI) \
	JGT    end \
	FILL

// FILL is the part of REFILL after the check of the end. DX is the position of the first byte.
#define FILL \
	MOVQ   0(DI), CX \
	MOVQ   (CX)(DX*1), R13 \
	BSWAPQ R13 \
	NOTQ   R13 \
	MOVL   $40, CX \
	SUBL   R10, CX \
	MOVL   CX, R11 \
	SHRL   $3, R11 \
	INCL   R11 \
	ADDQ   R11, DX \
	MOVQ   DX, 40(DI) \
	LEAL   (R10)(R11*8), R10 \
	SHLL   $3, R11 \
	NEGL   R11 \
	SHRXQ  R11, R13, R13 \
	ANDL   $7, CX \
	SHLXQ  CX, R13, R13 \
	ORQ    R13, R8

#define LOADREADER \
	MOVQ 24(DI), R8 \
	MOVL 32(DI), R9 \
	MOVL 36(DI), R10

#define STOREREADER \
	MOVQ R8, 24(DI) \
	MOVL R9, 32(DI) \
	MOVL R10, 36(DI)

// RATE sets DX to the shift for the change of the probabilities. BX is the parameter last.
#define RATE \
	MOVWLZX (SI)(BX*2), DX \
	SHRL    $4, DX \
	CMPL    BX, $3 \
	SBBL    $-5, DX

// func symbolAsm(r *symbolReader, list *uint16, last int) int
TEXT ·symbolAsm(SB), 0, $56-32
	NO_LOCAL_POINTERS // The garbage collector needs this mark, because the function calls Go.
	MOVQ  r+0(FP), DI
	MOVQ  list+8(FP), SI
	MOVQ  last+16(FP), BX
	LOADREADER
	LEAQ  (BX)(BX*2), R12
	SHLQ  $5, R12
	LEAQ  ·symbolTables(SB), CX
	ADDQ  CX, R12
	CMPL  BX, $3
	JGT   more
	FIND(VMOVQ, X0, X1, X2, X2, X3, X4)
	CMPB  48(DI), $0
	JEQ   normalize
	RATE
	ADAPT(VMOVQ, X0, X1, X2, X3, X4, X5)
	JMP   normalize

more:
	CMPL BX, $7
	JGT  many
	FIND(VMOVDQU, X0, X1, X2, X2, X3, X4)
	CMPB 48(DI), $0
	JEQ  normalize
	RATE
	ADAPT(VMOVDQU, X0, X1, X2, X3, X4, X5)
	JMP  normalize

many:
	FIND(VMOVDQU, Y0, Y1, Y2, X2, Y3, Y4)
	CMPB 48(DI), $0
	JEQ  clear
	RATE
	ADAPT(VMOVDQU, Y0, Y1, Y2, Y3, Y4, Y5)

clear:
	VZEROUPPER

normalize:
	SHRL $1, AX
	MOVQ AX, ret+24(FP)
	NORMALIZE(refill)

done:
	STOREREADER
	RET

refill:
	REFILL(end)
	JMP done

end:
	STOREREADER
	MOVQ DI, 0(SP)
	CALL ·refillReader(SB)
	RET

// func largeTokenAsm(r *symbolReader, list *[4]uint16) int
TEXT ·largeTokenAsm(SB), 0, $56-24
	NO_LOCAL_POINTERS // The garbage collector needs this mark, because the function calls Go.
	MOVQ r+0(FP), DI
	MOVQ list+8(FP), SI
	LOADREADER
	LEAQ ·symbolTables+288(SB), R12 // The table for the last symbol 3.
	MOVL $6, BX                     // It is two times the result.

next:
	FIND(VMOVQ, X0, X1, X2, X2, X3, X4)
	CMPB    48(DI), $0
	JEQ     normalize
	MOVWLZX 6(SI), DX
	SHRL    $4, DX
	ADDL    $5, DX
	ADAPT(VMOVQ, X0, X1, X2, X3, X4, X5)

normalize:
	ADDL AX, BX
	NORMALIZE(refill)

continue:
	CMPL AX, $6
	JNE  done
	CMPL BX, $30
	JNE  next

done:
	SHRL $1, BX
	MOVQ BX, ret+16(FP)
	STOREREADER
	RET

refill:
	REFILL(end)
	JMP continue

end: // Go puts the last bytes in the window.
	STOREREADER
	MOVQ AX, 16(SP)
	MOVQ BX, 24(SP)
	MOVQ DI, 0(SP)
	CALL ·refillReader(SB)
	MOVQ r+0(FP), DI
	MOVQ list+8(FP), SI
	MOVQ 16(SP), AX
	MOVQ 24(SP), BX
	LEAQ ·symbolTables+288(SB), R12
	LOADREADER
	JMP  continue

// func adaptiveBitAsm(r *symbolReader, list *[2]uint16) bool
TEXT ·adaptiveBitAsm(SB), 0, $8-17
	NO_LOCAL_POINTERS // The garbage collector needs this mark, because the function calls Go.
	MOVQ    r+0(FP), DI
	MOVQ    list+8(FP), SI
	LOADREADER
	MOVWLZX (SI), AX
	MOVL    AX, BX
	SHRL    $6, BX
	MOVL    R9, CX
	SHRL    $8, CX
	IMULL   CX, BX
	SHRL    $1, BX
	ADDL    $4, BX               // The size of the part for the value 1.
	SUBL    BX, R9
	MOVQ    BX, CX
	SHLQ    $48, CX
	MOVQ    R8, DX
	SUBQ    CX, DX
	CMOVQCC DX, R8
	CMOVLCS BX, R9
	SETCS   ret+16(FP)
	SBBL    R11, R11             // All bits are 1 for the value 1.
	CMPB    48(DI), $0
	JEQ     normalize
	MOVWLZX 2(SI), CX
	MOVL    CX, DX
	SHRL    $4, DX
	ADDL    $4, DX
	CMPL    CX, $32
	ADCL    $0, CX
	MOVW    CX, 2(SI)

	// For the value 1, the change is the shifted difference to 32768. For the value 0, it is the negative shifted probability.
	MOVL  R11, BX
	ANDL  $0x8000, BX
	MOVL  AX, CX
	SUBL  BX, CX
	XORL  R11, CX
	SUBL  R11, CX                // The distance to the limit.
	SHRXL DX, CX, CX
	XORL  R11, CX
	SUBL  R11, CX
	SUBL  CX, AX
	MOVW  AX, (SI)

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
	MOVQ DI, 0(SP)
	CALL ·refillReader(SB)
	RET

// These macros give the fields of squareTokens. R14 is the address of the structure.
#define squareIndex 8(R14)
#define squareNext 16(R14)
#define squareStride 24(R14)
#define squareCoefficients 32(R14)
#define squareLevels 56(R14)
#define squareSteps 80(R14)
#define squareSmall 104(R14)
#define squareLarge 112(R14)

// func readSquareAsm(s *squareTokens)
//
// BX has the parts of the contexts from the position, and R15 is the address of the level.
TEXT ·readSquareAsm(SB), 0, $32-8
	MOVQ s+0(FP), R14
	MOVQ 0(R14), DI
	LOADREADER
	LEAQ ·symbolTables+288(SB), R12 // The table for the last symbol 3.

token:
	MOVQ    40(DI), CX
	ADDQ    $64, CX            // This is tokenReserve.
	CMPQ    CX, 8(DI)
	JGT     done
	MOVQ    squareIndex, CX
	MOVQ    squareSteps, DX
	MOVL    (DX)(CX*4), BX
	MOVWLZX BX, R15
	SHRL    $16, BX
	ADDQ    squareLevels, R15
	MOVQ    squareStride, R13

	// The context comes from the sum of five levels.
	MOVBLZX 1(R15), AX
	MOVBLZX (R15)(R13*1), CX
	ADDL    CX, AX
	MOVBLZX 1(R15)(R13*1), CX
	ADDL    CX, AX
	MOVBLZX 2(R15), CX
	ADDL    CX, AX
	MOVBLZX (R15)(R13*2), CX
	LEAL    64(AX)(CX*1), AX
	SHRL    $7, AX
	MOVL    $4, CX
	CMPL    AX, CX
	CMOVLHI CX, AX
	MOVBLZX BX, CX
	ADDL    CX, AX
	MOVQ    squareSmall, SI
	LEAQ    (SI)(AX*8), SI
	FIND(VMOVQ, X0, X1, X2, X2, X3, X4)
	CMPB    48(DI), $0
	JEQ     normalize
	MOVWLZX 6(SI), DX
	SHRL    $4, DX
	ADDL    $5, DX
	ADAPT(VMOVQ, X0, X1, X2, X3, X4, X5)

normalize:
	NORMALIZE(refill)

continue:
	CMPL AX, $6
	JEQ  large
	SHRL $1, AX
	MOVL AX, CX
	SHLL $6, CX
	ADDL AX, CX // The level is 0x41 multiplied by the token.

	// If the token is zero, the code writes zeros where there are zeros. This is faster than a jump that is difficult to predict.
write:
	MOVB    CX, (R15)
	SUBQ    squareLevels, R15
	MOVQ    squareNext, CX
	MOVL    AX, DX
	SHLL    $11, DX
	ORL     CX, DX
	XORL    R13, R13
	TESTL   AX, AX
	CMOVLEQ R13, DX
	CMOVQNE R15, CX
	MOVQ    CX, squareNext
	MOVQ    squareCoefficients, R13
	MOVL    DX, (R13)(R15*4)
	DECQ    squareIndex
	JNE     token

done:
	STOREREADER
	RET

refill:
	MOVQ 40(DI), DX
	FILL
	JMP  continue

large:
	MOVQ    squareStride, R13
	MOVBLZX 1(R15), AX
	MOVBLZX (R15)(R13*1), CX
	ADDL    CX, AX
	MOVBLZX 1(R15)(R13*1), CX
	ADDL    CX, AX
	ANDL    $63, AX
	INCL    AX
	SHRL    $1, AX
	MOVL    $6, CX
	CMPL    AX, CX
	CMOVLHI CX, AX
	SHRL    $8, BX
	ADDL    BX, AX
	MOVQ    squareLarge, SI
	LEAQ    (SI)(AX*8), SI
	MOVL    $6, BX             // It is two times the token.

more:
	FIND(VMOVQ, X0, X1, X2, X2, X3, X4)
	CMPB    48(DI), $0
	JEQ     normalizeLarge
	MOVWLZX 6(SI), DX
	SHRL    $4, DX
	ADDL    $5, DX
	ADAPT(VMOVQ, X0, X1, X2, X3, X4, X5)

normalizeLarge:
	ADDL AX, BX
	NORMALIZE(refillLarge)

continueLarge:
	CMPL AX, $6
	JNE  end
	CMPL BX, $30
	JNE  more

end:
	SHRL $1, BX
	MOVL BX, AX
	LEAL 0xC0(BX), CX // This is largeToken.
	JMP  write

refillLarge:
	MOVQ 40(DI), DX
	FILL
	JMP  continueLarge

// These macros give the fields of signedTokens. R14 is the address of the structure.
#define signedCoefficients 8(R14)
#define signedNext 32(R14)
#define signedQuantizer 40(R14)
#define signedShift 44(R14)
#define signedMost 48(R14)
#define signedSum 52(R14)

// func readSignsAsm(s *signedTokens)
//
// BX is the position of the token, SI is the list, and R12 is the sum. All bits of R13 are 1 for a negative coefficient.
TEXT ·readSignsAsm(SB), NOSPLIT, $0-8
	MOVQ s+0(FP), R14
	MOVQ 0(R14), DI
	LOADREADER
	MOVQ signedCoefficients, SI
	MOVQ signedNext, BX
	MOVL signedSum, R12

token:
	MOVQ    40(DI), CX
	ADDQ    $64, CX           // This is tokenReserve.
	CMPQ    CX, 8(DI)
	JGT     done
	MOVL    (SI)(BX*4), R15
	MOVL    R15, AX
	SHRL    $11, AX
	CMPL    AX, $15           // This is longToken.
	JEQ     done
	MOVL    R9, CX
	SHRL    $8, CX
	SHLL    $7, CX
	ADDL    $4, CX            // The size of the part for a negative coefficient.
	MOVQ    CX, DX
	SHLQ    $48, DX
	SUBL    CX, R9
	MOVQ    R8, R11
	SUBQ    DX, R11
	CMOVQCC R11, R8
	CMOVLCS CX, R9
	SBBL    R13, R13
	ADDL    AX, R12
	IMULL   signedQuantizer, AX
	ANDL    $0xFFFFFF, AX
	MOVL    signedShift, CX
	SHRXL   CX, AX, AX
	MOVL    signedMost, DX
	SUBL    R13, DX           // The limit is larger by one for a negative coefficient.
	CMPL    AX, DX
	CMOVLHI DX, AX
	XORL    R13, AX
	SUBL    R13, AX
	MOVL    AX, (SI)(BX*4)
	ANDL    $0x7FF, R15
	MOVL    R15, BX
	NORMALIZE(refill)

continue:
	TESTL BX, BX
	JNE   token

done:
	STOREREADER
	MOVQ BX, signedNext
	MOVL R12, signedSum
	RET

refill:
	MOVQ 40(DI), DX
	FILL
	JMP  continue
