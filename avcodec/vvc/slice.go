// Slices of VVC pictures
// Copyright (C) 2023 Nuo Mi
// Copyright (C) 2022 Xu Mu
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

// Ported to Go from libavcodec/vvc/ps.c in FFmpeg 9.1.

package vvc

import "slices"

// mostListed is the largest number of reference pictures in a list. It is a limit of the format.
const mostListed = 29

// weight has the factors and the offsets of the weighted prediction for a reference picture.
type weight struct {
	factors, offsets           [3]int32 // For each plane.
	changesLuma, changesChroma bool
}

// weightTable has the weights of all reference pictures of a slice. The zero value has no weights.
type weightTable struct {
	shifts [3]int // The logarithm of the factor 1 for each plane.
	lists  [2][mostListed]weight
}

// newWeightTable calculates the weights.
//
// Parameters:
//   - h: the elements of the stream.
func newWeightTable(h *RawPredWeightTable) *weightTable {
	t := new(weightTable)
	chroma := h.LumaLog2WeightDenom + h.DeltaChromaLog2WeightDenom
	t.shifts = [3]int{h.LumaLog2WeightDenom, chroma, chroma}
	for i, list := range h.Lists {
		for j := range t.lists[i] {
			w := &t.lists[i][j]
			w.factors = [3]int32{1 << uint(t.shifts[0]), 1 << uint(chroma), 1 << uint(chroma)}
			if j >= len(list) {
				continue
			}
			from := &list[j]
			w.changesLuma, w.changesChroma = from.LumaFlag, from.ChromaFlag
			w.factors[0] += int32(from.DeltaLumaWeight)
			w.offsets[0] = int32(from.LumaOffset)
			for k := range from.DeltaChromaWeight {
				w.factors[k+1] += int32(from.DeltaChromaWeight[k])
				offset := 128 + int32(from.DeltaChromaOffset[k]) - 128*w.factors[k+1]>>uint(chroma)
				w.offsets[k+1] = min(max(offset, -128), 127)
			}
		}
	}
	return t
}

// partitionLimits tells how the encoder can divide the blocks of a slice.
type partitionLimits struct {
	leastQuad               int // The size of the smallest block after a division into four parts.
	mostBinary, mostTernary int // The largest sizes of blocks for a division into two or three parts.
	mostDepth               int // The largest number of divisions into two or three parts.
}

// newPartitionLimits calculates the limits.
//
// Parameters:
//   - h: the elements of the stream.
//   - cellBits: the logarithm of the size of the smallest coding blocks.
func newPartitionLimits(h *RawPartition, cellBits uint) partitionLimits {
	least := cellBits + uint(h.MinQT)
	return partitionLimits{1 << least, 1 << (least + uint(h.MaxBT)), 1 << (least + uint(h.MaxTT)), h.MaxDepth}
}

// header has the values that the decoder calculates from the header of a picture.
type header struct {
	*RawPictureHeader
	order         int32 // The position in the output sequence.
	mostSubMerge  int   // The number of candidates for the motion of the merged blocks with more than one motion vector.
	columns, rows []int // The filters do not use samples across these positions.
	weights       *weightTable
	curves        *curves         // The brightness curves, or nil.
	scaling       *scalingFactors // Nil if all factors are equal.
}

// newHeader calculates the values for a picture.
//
// Parameters:
//   - h: the elements of the stream.
//   - l: the layout of the picture.
//   - order: the position in the output sequence.
func newHeader(h *RawPictureHeader, l *layout, order int32) (*header, error) {
	p := &header{RawPictureHeader: h, order: order}
	switch {
	case l.AffineEnabledFlag:
		p.mostSubMerge = 5 - l.FiveMinusMaxNumSubblockMergeCand
	case l.SbTMVPEnabledFlag && h.TemporalMVPEnabledFlag:
		p.mostSubMerge = 1
	}
	if l.pps.WPInfoInPHFlag {
		p.weights = newWeightTable(&h.PredWeightTable)
	}
	if !l.VirtualBoundariesEnabledFlag {
		return p, nil
	}
	from := &h.Boundaries
	if l.VirtualBoundariesPresentFlag {
		from = &l.Boundaries
	}
	var err error
	if p.columns, err = l.boundaries(from.PosXMinus1, l.width); err == nil {
		p.rows, err = l.boundaries(from.PosYMinus1, l.height)
	}
	return p, err
}

// boundaries calculates the positions of the virtual boundaries in one direction.
//
// Parameters:
//   - from: the elements of the stream.
//   - size: the size of the picture.
func (l *layout) boundaries(from []int, size int) (list []int, err error) {
	for i, v := range from {
		position := (v + 1) << 3
		if v > ceilShift(size, 3)-2 || i > 0 && position < list[i-1]+l.blockSize {
			return nil, invalid("position of a virtual boundary")
		}
		list = append(list, position)
	}
	return list, nil
}

// segment is a part of a slice that has its own arithmetic coding.
type segment struct {
	data       []byte
	start, end int // The numbers of the first coding tree block in the slice, and of the block after the last one.
}

// slice has the values that the decoder calculates from the header of a slice.
type slice struct {
	*RawSliceHeader
	picture       *header
	index         int // The number of the slice in the picture.
	subpicture    int
	addresses     []int // The coding tree blocks in the sequence of the data.
	segments      []segment
	quantizer     int
	chromaOffsets [3]int             // The offsets of the quantizers for the chroma planes and for the common residual.
	limits        [2]partitionLimits // For luma and chroma.
	groupDepth    int                // The largest number of divisions for the blocks that have their own quantizer.
	offsetDepth   int                // The largest number of divisions for the blocks that have their own offsets for the quantizer of chroma.
	strength      [3]int             // The offset for the strength of the deblocking filter, for each plane.
	threshold     [3]int             // The offset for the threshold of the deblocking filter, for each plane.
	weights       *weightTable
	symmetric     [2]int // The references for blocks with opposite differences of the motion vectors, or -1.
	references    *referenceLists

	// These are the sets for the adaptive filter.
	lumaFilters   []*adaptiveFilters
	chromaFilters *adaptiveFilters
	crossFilters  [2]*adaptiveFilters
}

// noWeights is the table for slices without weights.
var noWeights = new(weightTable)

// newSlice calculates the values for a slice.
//
// Parameters:
//   - h: the elements of the stream.
//   - l: the layout of the picture.
//   - picture: the header of the picture.
//   - filters: the sets for the adaptive filter.
func newSlice(h *RawSlice, l *layout, picture *header, filters *[8]*adaptiveFilters) (*slice, error) {
	pps := l.pps
	s := &slice{RawSliceHeader: &h.RawSliceHeader, picture: picture, quantizer: 26 + pps.InitQPMinus26, symmetric: [2]int{-1, -1}}
	if l.SubpicInfoPresentFlag {
		s.subpicture = max(slices.Index(pps.subpicIDs, h.SubpicID), 0)
	}
	if err := s.findBlocks(l); err != nil {
		return nil, err
	}
	if err := s.findFilters(l, filters); err != nil {
		return nil, err
	}
	switch {
	case pps.WPInfoInPHFlag:
		s.weights = picture.weights
	case pps.WeightedPredFlag && h.SliceType == sliceP, pps.WeightedBipredFlag && h.SliceType == sliceB:
		s.weights = newWeightTable(&h.PredWeightTable)
	default:
		s.weights = noWeights
	}
	if pps.QPDeltaInfoInPHFlag {
		s.quantizer += picture.QPDelta
	} else {
		s.quantizer += h.QPDelta
	}
	for i, v := range h.QPOffsets.list() {
		s.chromaOffsets[i] = l.chromaOffset[i] + v
	}
	if f := &h.Deblocking; !h.DeblockingFilterDisabledFlag {
		s.strength = [3]int{f.LumaBetaOffsetDiv2 * 2, f.CbBetaOffsetDiv2 * 2, f.CrBetaOffsetDiv2 * 2}
		s.threshold = [3]int{f.LumaTcOffsetDiv2 * 2, f.CbTcOffsetDiv2 * 2, f.CrTcOffsetDiv2 * 2}
	}
	luma, chroma, subdivisions := &picture.Inter, &picture.Inter, &picture.Other
	if h.SliceType == sliceI {
		luma, chroma, subdivisions = &picture.IntraLuma, &picture.IntraChroma, &picture.Intra
	}
	s.limits = [2]partitionLimits{newPartitionLimits(luma, l.cellBits), newPartitionLimits(chroma, l.cellBits)}
	s.groupDepth, s.offsetDepth = subdivisions.CUQPDeltaSubdiv, subdivisions.CUChromaQPOffsetSubdiv
	return s, s.findSegments(l, h.Data, h.BitStart)
}

// findBlocks finds the coding tree blocks of the slice.
//
// Parameters:
//   - l: the layout of the picture.
func (s *slice) findBlocks(l *layout) error {
	pps, start, size := l.pps, 0, 0
	if pps.RectSliceFlag {
		index := s.SliceAddress
		for _, count := range pps.subpicSlices[:min(s.subpicture, len(pps.subpicSlices))] {
			index += count
		}
		if index >= len(l.sliceStarts) {
			return invalid("address of a slice")
		}
		start, size = l.sliceStarts[index], l.sliceSizes[index]
	} else {
		columns := len(pps.columnWidths)
		first, end := s.SliceAddress, s.SliceAddress+s.NumTilesInSliceMinus1+1
		if end > columns*len(pps.rowHeights) {
			return invalid("address of a slice")
		}
		x, y := first%columns, first/columns
		start = l.tileRows[y]*l.columns + l.tileColumns[x]*pps.rowHeights[y]
		for i := first; i < end; i++ {
			size += pps.columnWidths[i%columns] * pps.rowHeights[i/columns]
		}
	}
	if size == 0 || start+size > len(l.addresses) {
		return invalid("address of a slice")
	}
	s.addresses = l.addresses[start : start+size]
	return nil
}

// findFilters finds the sets for the adaptive filter.
//
// Parameters:
//   - l: the layout of the picture.
//   - all: the sets of the stream.
func (s *slice) findFilters(l *layout, all *[8]*adaptiveFilters) error {
	h := &s.ALF
	if !h.EnabledFlag {
		return nil
	}
	isMissing := false
	find := func(id int, isUsed bool) *adaptiveFilters {
		if !isUsed {
			return nil
		}
		isMissing = isMissing || all[id] == nil
		return all[id]
	}
	for _, id := range h.APSIDLuma[:h.NumAPSIDsLuma] {
		s.lumaFilters = append(s.lumaFilters, find(id, true))
	}
	s.chromaFilters = find(h.APSIDChroma, h.CbEnabledFlag || h.CrEnabledFlag)
	s.crossFilters[0] = find(h.CCCbAPSID, l.CCALFEnabledFlag && h.CCCbEnabledFlag)
	s.crossFilters[1] = find(h.CCCrAPSID, l.CCALFEnabledFlag && h.CCCrEnabledFlag)
	if isMissing {
		return invalid("number of a set for the adaptive filter")
	}
	return nil
}

// findSegments divides the data of the slice.
//
// Parameters:
//   - l: the layout of the picture.
//   - data: the unit of the slice.
//   - bitStart: the number of bits in the header.
func (s *slice) findSegments(l *layout, data []byte, bitStart int) error {
	var starts []int
	if l.EntryPointOffsetsPresentFlag {
		for i := 1; i < len(s.addresses); i++ {
			lastX, lastY := s.addresses[i-1]%l.columns, s.addresses[i-1]/l.columns
			x, y := s.addresses[i]%l.columns, s.addresses[i]/l.columns
			if l.tileTop[y] != l.tileTop[lastY] || l.tileLeft[x] != l.tileLeft[lastX] || y != lastY && l.EntropyCodingSyncEnabledFlag {
				starts = append(starts, i)
			}
		}
	}
	if len(starts) != len(s.EntryPointOffsetMinus1) {
		return invalid("number of the segments of a slice")
	}
	start := (bitStart + 7) >> 3
	removed := removedBytes(data)
	first := 0
	for i := range len(starts) + 1 {
		end, next := len(s.addresses), len(data)
		if i < len(starts) {
			end = starts[i]
			next = start + s.EntryPointOffsetMinus1[i] + 1
			// The size in the stream includes the bytes that prevent an incorrect start code.
			for len(removed) > 0 && removed[0] <= start {
				removed = removed[1:]
			}
			for len(removed) > 0 && removed[0] <= next {
				removed = removed[1:]
				next--
			}
			next = min(max(next, start), len(data))
		}
		s.segments = append(s.segments, segment{data[start:next], first, end})
		start, first = next, end
	}
	return nil
}

// removedBytes finds the positions at which a unit had bytes that prevent an incorrect start code. Each position is that of the
// last byte before such a byte.
//
// Parameters:
//   - data: the unit without these bytes.
func removedBytes(data []byte) (positions []int) {
	zeros := 0
	for i, b := range data {
		if zeros >= 2 && b <= 3 {
			positions = append(positions, i-1)
			zeros = 0
		}
		if b != 0 {
			zeros = 0
		} else {
			zeros++
		}
	}
	return positions
}
