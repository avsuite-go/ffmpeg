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
	MOVD at+0(FP), R0
	MOVD stride+8(FP), R1
	MOVD count+16(FP), R2

next:
	PRFM (R0), PLDL1KEEP
	ADD  R1, R0
	SUBS $1, R2
	BNE  next
	RET
