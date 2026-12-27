// The compression format Snappy
// Copyright (c) 2015 Luca Barbato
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

// Ported to Go from libavcodec/snappy.c in FFmpeg 9.1.

// Package snappy decompresses data in the format Snappy.
package snappy

import (
	"fmt"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
)

var errData = fmt.Errorf("the Snappy data are not correct: %w", avutil.ErrInvalidData)

// Size returns the size of the data after the decompression.
//
// Parameters:
//   - src: the compressed data.
func Size(src []byte) (int, error) {
	r := bitio.NewBytes(src)
	return readSize(&r)
}

// readSize reads the size, which has 7 bits in each byte.
//
// Parameters:
//   - r: the compressed data.
func readSize(r *bitio.Bytes) (size int, err error) {
	for shift := 0; ; shift += 7 {
		v := int(r.Byte())
		if shift > 31 || v&127<<shift > math.MaxInt32 {
			return 0, errData
		}
		if size |= v & 127 << shift; v&128 == 0 {
			return size, nil
		}
	}
}

// Decode decompresses data. It accepts data that are not complete. Then it does not change the end of the destination.
//
// Parameters:
//   - dst: the destination. It must have sufficient space.
//   - src: the compressed data.
func Decode(dst, src []byte) error {
	r := bitio.NewBytes(src)
	size, err := readSize(&r)
	if err != nil {
		return err
	}
	if size > len(dst) {
		return errData
	}
	dst = dst[:size]
	position := 0
	for r.Left() > 0 {
		code := int(r.Byte())
		kind, value := code&3, code>>2
		var length, offset int
		switch kind {
		case 0:
			length = literalLength(&r, value)
			if length > len(dst)-position {
				return errData
			}
			r.Read(dst[position:][:length])
			position += length
			continue
		case 1:
			length, offset = 4+value&7, value&0x38<<5|int(r.Byte())
		case 2:
			length, offset = 1+value, int(r.Little16())
		case 3:
			length, offset = 1+value, int(r.Little32())
		}
		if offset > position || length > len(dst)-position {
			return errData
		}
		from, to := dst[position-offset:position+length-offset], dst[position:position+length]
		if offset >= length {
			copy(to, from)
		} else {
			for i := range to {
				to[i] = from[i] // The two areas overlap, which repeats the data.
			}
		}
		position += length
	}
	return nil
}

// literalLength reads the number of bytes without compression.
//
// Parameters:
//   - r: the compressed data.
//   - value: the number in the code. The largest values tell that the length is in the next bytes.
func literalLength(r *bitio.Bytes, value int) int {
	switch value {
	case 60:
		value = int(r.Byte())
	case 61:
		value = int(r.Little16())
	case 62:
		value = int(r.Little24())
	case 63:
		value = int(r.Little32())
	}
	return int(uint32(value + 1))
}
