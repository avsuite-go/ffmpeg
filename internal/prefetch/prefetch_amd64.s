// Requests to load samples: assembly code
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

// func load(at unsafe.Pointer, stride, count int)
TEXT ·load(SB), NOSPLIT, $0-24
	MOVQ at+0(FP), AX
	MOVQ stride+8(FP), BX
	MOVQ count+16(FP), CX

next:
	PREFETCHT0 (AX)
	ADDQ       BX, AX
	DECQ       CX
	JNZ        next
	RET
