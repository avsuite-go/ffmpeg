// MPEG-1, MPEG-2 and MPEG-4 encoders: assembly code for the quantizer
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

// Ported from libavcodec/mpegvideo_enc.c in FFmpeg 9.1.

//go:build ffasm && goexperiment.simd

#include "textflag.h"

// QUANTIZE quantizes four coefficients. The parameter half is the instruction that reads their absolute values. The result is in level.
#define QUANTIZE(half, level) \
	VLD1.P 16(R1), [V6.S4]           \
	half, V3.S4                      \
	VUMULL V6.S2, V3.S2, V4.D2        \
	VUMULL2 V6.S4, V3.S4, V5.D2       \
	VADD V30.D2, V4.D2, V4.D2        \
	VADD V30.D2, V5.D2, V5.D2        \
	VSSHR $21, V4.D2, V4.D2          \
	VSSHR $21, V5.D2, V5.D2          \
	VSQXTUN V4.D2, level.S2          \
	VSQXTUN2 V5.D2, level.S4         \
	VORR level.B16, V28.B16, V28.B16

// func quantizeAllAsm(b *block, factors *[64]int32, bias int64, ranks *[64]uint8) (rank, all int)
TEXT ·quantizeAllAsm(SB), NOSPLIT, $0-48
	MOVD b+0(FP), R0
	MOVD factors+8(FP), R1
	MOVD bias+16(FP), R2
	MOVD ranks+24(FP), R3
	VDUP R2, V30.D2
	VMOVI $0, V28.B16 // All bits of the levels.
	VMOVI $0, V29.B16 // The largest ranks.
	MOVD $8, R4
loop:
	VLD1 (R0), [V0.H8]
	VSSHR $15, V0.H8, V1.H8
	VABS V0.H8, V2.H8
	QUANTIZE(VUXTL V2.H4, V16)
	QUANTIZE(VUXTL2 V2.H8, V17)
	VXTN V16.S4, V16.H4
	VXTN2 V17.S4, V16.H8
	VEOR V1.B16, V16.B16, V17.B16
	VSUB V1.H8, V17.H8, V17.H8
	VST1.P [V17.H8], 16(R0)
	VLD1.P 8(R3), [V18.B8]
	VUXTL V18.B8, V18.H8
	VCMTST V16.H8, V16.H8, V16.H8
	VAND V16.B16, V18.B16, V18.B16
	VUMAX V18.H8, V29.H8, V29.H8
	SUBS $1, R4
	BNE  loop
	VUMAXV V29.H8, V29
	FMOVS F29, R5
	MOVD R5, rank+32(FP)
	VMOV V28.D[0], R5
	VMOV V28.D[1], R6
	ORR  R6, R5
	ORR  R5>>32, R5
	MOVWU R5, R5
	MOVD R5, all+40(FP)
	RET
