// X-Face encoder
// Copyright (c) 1990 James Ashton - Sydney University
// Copyright (c) 2012 Stefano Sabatini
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

// Ported to Go from libavcodec/xfaceenc.c in FFmpeg 9.1.

package still

import (
	"math/big"
	"slices"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterWriter(avcodec.Descriptor{Name: "xface", LongName: "X-face image"}, picture.Formats(avutil.PixelFormatMONOWHITE),
		func(stream *avcodec.Parameters, _ *avutil.Options) (picture.Writer, error) {
			if stream.Width != faceSize || stream.Height != faceSize {
				return nil, picture.Unsupported("size of the picture")
			}
			return writeFace, nil
		})
}

// faceSymbols keeps the ranges of the symbols. The encoder adds them to the number in the opposite order.
type faceSymbols []faceRange

// writeFace writes a picture. Refer to [picture.Writer].
func writeFace(out []byte, f *avutil.Frame) ([]byte, error) {
	var bitmap faceBitmap
	for i := range bitmap {
		x := i % faceSize
		bitmap[i] = picture.Row(f, 0, i/faceSize)[x/8] >> (7 - x%8) & 1
	}
	bitmap.unpredict()
	var symbols faceSymbols
	for i := range 9 {
		symbols.addBlock(bitmap[i%3*faceBlock+i/3*faceBlock*faceSize:], faceBlock, 0)
	}
	var number faceNumber
	for _, s := range slices.Backward(symbols) {
		number.push(s)
	}
	start, base, digit := len(out), big.NewInt(faceLastDigit-faceFirstDigit+1), new(big.Int)
	for number.Sign() > 0 {
		number.DivMod(&number.Int, base, digit)
		out = append(out, byte(faceFirstDigit+digit.Int64()))
	}
	slices.Reverse(out[start:])
	return append(out, '\n', 0), nil
}

// push adds a symbol. It is the opposite of [faceNumber.symbol].
//
// Parameters:
//   - s: the range of the symbol.
func (n *faceNumber) push(s faceRange) {
	rest := new(big.Int)
	n.DivMod(&n.Int, big.NewInt(int64(s.count)), rest)
	n.Lsh(&n.Int, 8)
	n.Add(&n.Int, rest.Add(rest, big.NewInt(int64(s.first))))
}

// addBlock adds the symbols of a block. It is the opposite of [faceNumber.block].
//
// Parameters:
//   - bitmap: the picture, starting with the first pixel of the block.
//   - size: the number of rows and columns.
//   - level: the number of times that the encoder divided the block.
func (s *faceSymbols) addBlock(bitmap []byte, size, level int) {
	const black, mixed, white = 0, 1, 2
	isWhite, isBlack := faceKind(bitmap, size)
	switch {
	case isWhite:
		*s = append(*s, faceKinds[level][white])
	case isBlack:
		*s = append(*s, faceKinds[level][black])
		s.addSquares(bitmap, size)
	default:
		*s = append(*s, faceKinds[level][mixed])
		size /= 2
		for i := range 4 {
			s.addBlock(bitmap[i&1*size+i>>1*size*faceSize:], size, level+1)
		}
	}
}

// addSquares adds the pixels of a block that is not white. It is the opposite of [faceNumber.squares].
//
// Parameters: refer to [faceSymbols.addBlock].
func (s *faceSymbols) addSquares(bitmap []byte, size int) {
	if size > 2 {
		size /= 2
		for i := range 4 {
			s.addSquares(bitmap[i&1*size+i>>1*size*faceSize:], size)
		}
		return
	}
	*s = append(*s, faceSquares[facePixels(bitmap)])
}

// facePixels returns the four pixels of a square as bits.
//
// Parameters:
//   - bitmap: the picture, starting with the first pixel of the square.
func facePixels(bitmap []byte) (pixels byte) {
	for i := range 4 {
		pixels |= bitmap[i&1+i>>1*faceSize] << i
	}
	return pixels
}

// faceKind tells if all pixels of a block are white, and if each square of 2 rows and 2 columns has a black pixel.
//
// Parameters: refer to [faceSymbols.addBlock].
func faceKind(bitmap []byte, size int) (isWhite, isBlack bool) {
	isWhite, isBlack = true, true
	for y := 0; y < size; y += 2 {
		for x := 0; x < size; x += 2 {
			if facePixels(bitmap[y*faceSize+x:]) == 0 {
				isBlack = false
			} else {
				isWhite = false
			}
		}
	}
	return isWhite, isBlack
}
