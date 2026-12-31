// Predictions and Huffman codes for the encoders of lossless video
// Copyright (c) 2002-2014 Michael Niedermayer <michaelni@gmx.at>
// Copyright (c) 2006 Konstantin Shishkov
// Copyright (c) 2007 Loren Merritt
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

// Ported to Go from libavcodec/lossless_videoencdsp.c, libavcodec/huffyuvencdsp.c and libavcodec/huffman.c in FFmpeg 9.1.

package losslessvideo

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/base/kernel"
)

// SubtractLeft writes the difference between each sample and the sample before it. It is the opposite of [AddLeft], and returns
// the last sample.
//
// Parameters:
//   - dst: gets the differences. It must not be the same memory as src.
//   - src: the samples.
//   - left: the sample before the first one.
//   - mask: the bits that a difference can have.
func SubtractLeft[T Sample](dst, src []T, left, mask T) T {
	if len(src) == 0 {
		return left
	}
	dst = dst[:len(src)]
	dst[0] = (src[0] - left) & mask
	SubtractRow(dst[1:], src[1:], src, mask)
	return src[len(src)-1]
}

// SubtractRow writes the difference between the samples of two rows. It processes as many samples as fit in 8 bytes at a time.
//
// Parameters:
//   - dst: gets the differences. It must not be the same memory as other.
//   - src: the row.
//   - other: the row that the function subtracts. It has at least as many samples.
//   - mask: the bits that a difference can have.
func SubtractRow[T Sample](dst, src, other []T, mask T) {
	dst, other = dst[:len(src)], other[:len(src)]
	const step = 8
	out, a, b := avutil.Bytes(dst), avutil.Bytes(src), avutil.Bytes(other)
	low, high := packedMasks(mask)
	for i := 0; i+step <= len(a); i += step {
		difference := subtractPacked(binary.LittleEndian.Uint64(a[i:]), binary.LittleEndian.Uint64(b[i:]), low, high)
		binary.LittleEndian.PutUint64(out[i:], difference)
	}
	for i := packedCount(src); i < len(src); i++ {
		dst[i] = (src[i] - other[i]) & mask
	}
}

// SubtractGradient writes the difference between each sample and the sum of the left sample and the sample above, without the sample to
// the left above. It is the opposite of [AddGradient].
//
// Parameters:
//   - dst: gets the differences.
//   - above: the row above.
//   - src: the samples.
//   - left: the sample to the left of the row minus the sample above it. Zero for a row without samples to the left.
//   - mask: the bits that a difference can have.
//
// The result is the last sample minus the sample above it.
func SubtractGradient[T Sample](dst, above, src []T, left, mask T) T {
	var part [256]T // A small part of a row stays in the fastest memory.
	for len(src) > 0 {
		n := min(len(part), len(src))
		SubtractRow(part[:n], src[:n], above, mask)
		left = SubtractLeft(dst, part[:n], left, mask)
		dst, above, src = dst[n:], above[n:], src[n:]
	}
	return left
}

// SubtractMedian writes the difference between each sample and its median prediction. It is the opposite of [AddMedian] for a gradient
// that has only the bits of a sample.
//
// Parameters:
//   - dst: gets the differences.
//   - above: the row above.
//   - src: the samples.
//   - n: the samples to the left of the row. The function changes them to the last ones of the row.
//   - mask: the bits that a difference can have.
func SubtractMedian[T Sample](dst, above, src []T, n *Neighbors[T], mask T) {
	if len(src) == 0 {
		return
	}
	last := len(src) - 1
	dst, above = dst[:last+1], above[:last+1]
	subtractMedianPlain(dst[:1], []T{n.Corner, above[0]}, []T{n.Left, src[0]}, mask)
	switch dst := any(dst).(type) {
	case []uint8:
		medianBytes.Best(dst[1:], any(above).([]uint8), any(src).([]uint8), uint8(mask))
	case []uint16:
		medianNumbers.Best(dst[1:], any(above).([]uint16), any(src).([]uint16), uint16(mask))
	}
	n.Left, n.Corner = src[last], above[last]
}

// These tables have the versions of [subtractMedianPlain] for the two types of samples.
var (
	medianBytes   = kernel.New[func(dst, above, src []uint8, mask uint8)](subtractMedianPlain[uint8])
	medianNumbers = kernel.New[func(dst, above, src []uint16, mask uint16)](subtractMedianPlain[uint16])
)

// subtractMedianPlain subtracts the median predictions from all samples that have a sample to their left.
//
// Parameters:
//   - dst: gets the differences. It has one sample less than the rows.
//   - above, src: the rows. The first sample has no result.
//   - mask: the bits that a difference can have.
func subtractMedianPlain[T Sample](dst, above, src []T, mask T) {
	above, src = above[:len(dst)+1], src[:len(dst)+1]
	left, corner := src[0], above[0]
	for i := range dst {
		v, top := src[i+1], above[i+1]
		gradient := (left + top - corner) & mask
		dst[i] = (v - max(min(left, top), min(max(left, top), gradient))) & mask
		left, corner = v, top
	}
}

// heapNode is a group of symbols for [CodeLengths].
type heapNode struct {
	weight uint64
	index  int
}

// sink moves a node down until no smaller node is below it.
//
// Parameters:
//   - heap: the nodes. The node with the smallest weight is the first one.
//   - i: the position of the node.
func sink(heap []heapNode, i int) {
	for 2*i+1 < len(heap) {
		child := 2*i + 1
		if child+1 < len(heap) && heap[child].weight > heap[child+1].weight {
			child++
		}
		if heap[i].weight <= heap[child].weight {
			return
		}
		heap[i], heap[child] = heap[child], heap[i]
		i = child
	}
}

// CodeLengths returns the lengths of the best Huffman codes. A code has at most 31 bits.
//
// Parameters:
//   - counts: tells how frequent each symbol is.
//   - all: true if a symbol that does not occur also gets a code. If it is false, the length for such a symbol is zero.
func CodeLengths(counts []uint64, all bool) []uint8 {
	const longest = 31
	lengths := make([]uint8, len(counts))
	var symbols []int
	for i, count := range counts {
		if count > 0 || all {
			symbols = append(symbols, i)
		}
	}
	if len(symbols) < 2 {
		for _, symbol := range symbols {
			lengths[symbol] = 1
		}
		return lengths
	}
	size := len(symbols)
	heap, parents, depths := make([]heapNode, size), make([]int, 2*size), make([]int, 2*size)
	// If a code is too long, a larger offset makes the counts more equal.
	for offset := uint64(1); ; offset *= 2 {
		for i, symbol := range symbols {
			heap[i] = heapNode{counts[symbol]<<14 + offset, i}
		}
		for i := size/2 - 1; i >= 0; i-- {
			sink(heap, i)
		}
		for next := size; next < 2*size-1; next++ {
			// Join the two smallest nodes.
			first := heap[0]
			parents[first.index] = next
			heap[0].weight = math.MaxInt64
			sink(heap, 0)
			parents[heap[0].index] = next
			heap[0] = heapNode{heap[0].weight + first.weight, next}
			sink(heap, 0)
		}
		most := 0
		for i := 2*size - 3; i >= 0; i-- { // The depth of the last node is zero.
			depths[i] = depths[parents[i]] + 1
			most = max(most, depths[i])
		}
		if most <= longest {
			break
		}
	}
	for i, symbol := range symbols {
		lengths[symbol] = uint8(depths[i])
	}
	return lengths
}

// Word is the code of a symbol for an encoder.
type Word struct {
	Bits   uint32
	Length uint32
}

// Words has the code for each symbol.
type Words []Word

// NewWords makes the codes for an encoder. The parameters are the same as for [NewCodes].
func NewWords(lengths []uint8, descending bool) (Words, error) {
	codes, err := assignCodes(lengths, descending)
	if err != nil {
		return nil, err
	}
	words := make(Words, len(lengths))
	for _, c := range codes {
		words[c.Symbol] = Word{c.Bits, uint32(c.Length)}
	}
	return words, nil
}

// WritePair writes two codes. This is faster than two writes, because the two usually have less than 32 bits.
//
// Parameters:
//   - w: gets the codes.
//   - a, b: the codes.
func WritePair(w *bitio.Writer, a, b Word) {
	if length := a.Length + b.Length; length <= 32 {
		w.Bits(int(length), a.Bits<<(b.Length&31)|b.Bits)
		return
	}
	w.Bits(int(a.Length), a.Bits)
	w.Bits(int(b.Length), b.Bits)
}

// WriteRow writes the codes for the samples of a row.
//
// Parameters:
//   - w: gets the codes.
//   - words: the codes. There must be one for each possible sample.
//   - row: the samples.
func WriteRow[T Sample](w *bitio.Writer, words Words, row []T) {
	for ; len(row) >= 2; row = row[2:] {
		WritePair(w, words[row[0]], words[row[1]])
	}
	for _, v := range row {
		w.Bits(int(words[v].Length), words[v].Bits)
	}
}

// Size returns the number of bits of all codes.
//
// Parameters:
//   - counts: tells how frequent each symbol is.
func (w Words) Size(counts []uint64) (size uint64) {
	for i, count := range counts {
		size += count * uint64(w[i].Length)
	}
	return size
}

// Count counts the samples of a row.
//
// Parameters:
//   - counts: the function adds the numbers to it. There must be one for each possible sample.
//   - row: the samples.
func Count[T Sample](counts []uint64, row []T) {
	for _, v := range row {
		counts[v]++
	}
}
