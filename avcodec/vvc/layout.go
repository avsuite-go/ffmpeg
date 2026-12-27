// Sizes and tables of VVC pictures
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

import (
	"fmt"
	"math/bits"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// invalid returns the error for data that is not correct.
//
// Parameters:
//   - what: the name of the incorrect part.
func invalid(what string) error { return fmt.Errorf("vvc: %w: %s", avutil.ErrInvalidData, what) }

// unsupported returns the error for a feature that the decoder does not have.
//
// Parameters:
//   - what: the name of the feature.
func unsupported(what string) error { return fmt.Errorf("vvc: %w: %s", avutil.ErrUnsupported, what) }

// These are the numbers of the planes. The last one is the common residual of the two chroma planes.
const (
	planeY = iota
	planeCb
	planeCr
	planeJoint
)

// These are limits of the format.
const (
	unitBits      = 2 // The logarithm of the size of the smallest transform blocks and motion blocks.
	mostBlockBits = 7 // The logarithm of the largest size of a coding tree block.
	mostBlock     = 1 << mostBlockBits
	mostUnits     = mostBlock >> unitBits
	mostQuantizer = 63
)

// sequence has the values that the decoder calculates from a sequence parameter set.
type sequence struct {
	*RawSPS
	format         avutil.PixelFormat
	planes         int
	shiftX, shiftY [3]uint // The logarithm of the number of luma samples for a sample of each plane.
	depth          int     // The number of bits in a sample.
	depthOffset    int     // The quantizers can be negative down to this offset.
	blockBits      uint    // The logarithm of the size of the coding tree blocks.
	blockSize      int
	cellBits       uint // The logarithm of the size of the smallest coding blocks.
	cellSize       int
	mostTransform  int // The largest size of a transform for luma.
	mostSkip       int // The largest size of a block with a residual without a transform.
	mostMerge      int // The number of candidates for the motion of a merged block.
	mostCopyMerge  int // The same for the blocks that copy a part of the current picture.
	mostSplitMerge int // The same for the blocks with a geometric division.
	mergeBits      uint
	rangeBits      int              // The logarithm of the range of the coefficients.
	brightness     []int            // The lower limit of each interval of brightness for the deblocking filter.
	chroma         [3][64 + 48]int8 // The quantizer of each chroma plane for the quantizer of luma.
}

// newSequence calculates the values for a parameter set.
//
// Parameters:
//   - h: the parameter set.
func newSequence(h *RawSPS) (*sequence, error) {
	s := &sequence{RawSPS: h, format: h.pixelFormat(), planes: 1, depth: h.BitdepthMinus8 + 8, depthOffset: 6 * h.BitdepthMinus8}
	if s.format == avutil.PixelNone {
		return nil, invalid("number of bits in a sample")
	}
	if s.blockBits = uint(h.ctbLog2()); s.blockBits > mostBlockBits {
		return nil, unsupported("coding tree blocks with a size of more than 128")
	}
	if h.hasChroma() {
		s.planes = 3
		stepX, stepY := h.chromaStep()
		s.shiftX = [3]uint{planeCb: uint(stepX - 1), planeCr: uint(stepX - 1)}
		s.shiftY = [3]uint{planeCb: uint(stepY - 1), planeCr: uint(stepY - 1)}
	}
	s.rangeBits = 15
	if h.ExtendedPrecisionFlag {
		s.rangeBits = max(15, min(20, s.depth+6))
	}
	s.cellBits = uint(h.minCbLog2())
	s.blockSize, s.cellSize = 1<<s.blockBits, 1<<s.cellBits
	s.mostTransform = 32
	if h.MaxLumaTransformSize64Flag {
		s.mostTransform = 64
	}
	s.mostSkip = 4 << uint(h.Log2TransformSkipMaxSizeMinus2)
	s.mostMerge, s.mostCopyMerge = 6-h.SixMinusMaxNumMergeCand, 6-h.SixMinusMaxNumIBCMergeCand
	if h.GPMEnabledFlag {
		s.mostSplitMerge = 2
		if s.mostMerge >= 3 {
			s.mostSplitMerge = s.mostMerge - h.MaxNumMergeCandMinusMaxNumGPMCand
		}
	}
	s.mergeBits = uint(h.Log2ParallelMergeLevelMinus2) + 2
	if h.LADFEnabledFlag {
		s.brightness = []int{0}
		for i, v := range h.LADFIntervals {
			s.brightness = append(s.brightness, s.brightness[i]+v.DeltaThresholdMinus1+1)
		}
	}
	if h.hasChroma() {
		return s, s.makeChromaTables()
	}
	return s, nil
}

// makeChromaTables calculates the quantizers for the chroma planes.
func (s *sequence) makeChromaTables() error {
	for i := range s.chroma {
		if i >= len(s.QPTables) {
			if s.SameQPTableForChromaFlag {
				s.chroma[i] = s.chroma[0]
			}
			continue
		}
		q, list := &s.QPTables[i], &s.chroma[i]
		offset := s.depthOffset
		in := q.StartMinus26 + 26
		out := in
		list[in+offset] = int8(out)
		for k := in - 1 + offset; k >= 0; k-- {
			list[k] = int8(min(max(int(list[k+1])-1, -offset), mostQuantizer))
		}
		for _, p := range q.Points {
			width, height := p.DeltaInValMinus1+1, p.DeltaInValMinus1^p.DeltaDiffVal
			if in+width > mostQuantizer || out+height > mostQuantizer {
				return invalid("table of the quantizers for chroma")
			}
			for m := 1; m <= width; m++ {
				list[in+offset+m] = int8(out + (height*m+width>>1)/width)
			}
			in, out = in+width, out+height
		}
		for k := in + 1 + offset; k <= mostQuantizer+offset; k++ {
			list[k] = int8(min(max(int(list[k-1])+1, -offset), mostQuantizer))
		}
	}
	return nil
}

// rectangle is a part of a picture in luma samples.
type rectangle struct{ x, y, width, height int }

// layout has the values that the decoder calculates from a picture parameter set.
type layout struct {
	*sequence
	pps           *RawPPS
	width, height int

	// These are the numbers of blocks of each type. The size of a unit is 4, and the size of a cell is sequence.cellSize.
	columns, rows           int // Coding tree blocks.
	cellColumns, cellRows   int
	unitColumns, unitRows   int
	columns32, rows32       int // Blocks with a size of 32.
	columns64, rows64       int
	tileColumns, tileRows   []int // The first column and the first row of each tile, and the end.
	tileLeft, tileTop       []int // For each column or row of coding tree blocks: the first column or row of its tile.
	addresses               []int // The coding tree blocks of all slices, in the sequence of the data.
	sliceStarts, sliceSizes []int // For slices with a rectangular shape: the first element of addresses, and the number of elements.
	subpictures             []rectangle
	chromaOffset            [3]int
	wraparound              int // The width after which the picture repeats, in cells, or 0.
	visible                 avutil.Crop
}

// newLayout calculates the values for a parameter set.
//
// Parameters:
//   - s: the sequence.
//   - h: the parameter set.
func newLayout(s *sequence, h *RawPPS) (*layout, error) {
	l := &layout{sequence: s, pps: h, width: h.PicWidthInLumaSamples, height: h.PicHeightInLumaSamples}
	l.columns, l.rows = ceilShift(l.width, int(s.blockBits)), ceilShift(l.height, int(s.blockBits))
	l.cellColumns, l.cellRows = l.width>>s.cellBits, l.height>>s.cellBits
	l.unitColumns, l.unitRows = l.width>>unitBits, l.height>>unitBits
	l.columns32, l.rows32 = ceilShift(l.width, 5), ceilShift(l.height, 5)
	l.columns64, l.rows64 = ceilShift(l.width, 6), ceilShift(l.height, 6)
	l.chromaOffset = h.QPOffsets.list()
	if h.RefWraparoundEnabledFlag {
		l.wraparound = l.width/s.cellSize - h.PicWidthMinusWraparoundOffset
	}
	l.tileColumns, l.tileLeft = tileEdges(h.columnWidths)
	l.tileRows, l.tileTop = tileEdges(h.rowHeights)
	if len(l.tileLeft) != l.columns+1 || len(l.tileTop) != l.rows+1 {
		return nil, invalid("size of the tiles")
	}
	for _, p := range s.Subpics {
		r := rectangle{0, 0, l.width, l.height}
		if p.TreatedAsPicFlag {
			r.x, r.y = p.CTUTopLeftX<<s.blockBits, p.CTUTopLeftY<<s.blockBits
			r.width = min(l.width-r.x, (p.WidthMinus1+1)<<s.blockBits)
			r.height = min(l.height-r.y, (p.HeightMinus1+1)<<s.blockBits)
		}
		l.subpictures = append(l.subpictures, r)
	}
	w := &h.ConformanceWindow
	stepX, stepY := s.chromaStep()
	l.visible = avutil.Crop{Left: w.LeftOffset * stepX, Right: w.RightOffset * stepX, Top: w.TopOffset * stepY, Bottom: w.BottomOffset * stepY}
	return l, l.addSlices()
}

// list returns the offsets for each chroma plane and for the common residual.
func (h *RawChromaOffset) list() [3]int { return [3]int{h.Cb, h.Cr, h.JointCbCr} }

// tileEdges calculates the position of the tiles in one direction.
//
// Parameters:
//   - sizes: the size of each tile.
func tileEdges(sizes []int) (starts, startOfBlock []int) {
	next := 0
	for _, size := range sizes {
		starts = append(starts, next)
		for range size {
			startOfBlock = append(startOfBlock, next)
		}
		next += size
	}
	return append(starts, next), append(startOfBlock, next)
}

// addBlocks adds a rectangle to the coding tree blocks of the current slice.
//
// Parameters:
//   - x, y, width, height: the rectangle in coding tree blocks.
func (l *layout) addBlocks(x, y, width, height int) error {
	if len(l.addresses)+width*height > l.columns*l.rows || x+width > l.columns || y+height > l.rows {
		return invalid("position of a slice")
	}
	for row := y; row < y+height; row++ {
		for column := x; column < x+width; column++ {
			l.addresses = append(l.addresses, row*l.columns+column)
		}
	}
	return nil
}

// addTiles adds tiles to the coding tree blocks of the current slice.
//
// Parameters:
//   - x, y: the first tile.
//   - endX, endY: the tile after the last one.
func (l *layout) addTiles(x, y, endX, endY int) error {
	for row := y; row < endY; row++ {
		for column := x; column < endX; column++ {
			if err := l.addBlocks(l.tileColumns[column], l.tileRows[row], l.pps.columnWidths[column], l.pps.rowHeights[row]); err != nil {
				return err
			}
		}
	}
	return nil
}

// addSlice adds a slice.
//
// Parameters:
//   - add: the function that adds the coding tree blocks of the slice.
func (l *layout) addSlice(add func() error) error {
	start := len(l.addresses)
	err := add()
	l.sliceStarts, l.sliceSizes = append(l.sliceStarts, start), append(l.sliceSizes, len(l.addresses)-start)
	return err
}

// addSlices finds the coding tree blocks of all slices.
func (l *layout) addSlices() error {
	h := l.pps
	all := func() error { return l.addTiles(0, 0, len(h.columnWidths), len(h.rowHeights)) }
	switch {
	case !h.RectSliceFlag:
		return all()
	case !h.SingleSlicePerSubpicFlag:
		return l.addShapes()
	case !l.SubpicInfoPresentFlag:
		return l.addSlice(all)
	}
	for i := range l.Subpics {
		if err := l.addSlice(func() error { return l.addSubpicture(&l.Subpics[i]) }); err != nil {
			return err
		}
	}
	return nil
}

// addSubpicture adds the coding tree blocks of a subpicture.
//
// Parameters:
//   - p: the subpicture.
func (l *layout) addSubpicture(p *RawSubpicture) error {
	tileAt := func(starts []int, position int) (tile int) {
		for tile < len(starts)-1 && starts[tile] < position {
			tile++
		}
		return tile
	}
	x, endX := tileAt(l.tileColumns, p.CTUTopLeftX), tileAt(l.tileColumns, p.CTUTopLeftX+p.WidthMinus1+1)
	y, endY := tileAt(l.tileRows, p.CTUTopLeftY), tileAt(l.tileRows, p.CTUTopLeftY+p.HeightMinus1+1)
	if y+1 == endY && p.HeightMinus1+1 < l.pps.rowHeights[y] {
		return l.addBlocks(p.CTUTopLeftX, p.CTUTopLeftY, p.WidthMinus1+1, p.HeightMinus1+1)
	}
	return l.addTiles(x, y, endX, endY)
}

// addShapes adds the slices that have a shape in the parameter set.
func (l *layout) addShapes() error {
	h := l.pps
	columns := len(h.columnWidths)
	isUsed := make([]bool, h.tiles())
	tile := 0
	for i := 0; i < len(h.Slices); i++ {
		s := &h.Slices[i]
		x, y := tile%columns, tile/columns
		endX, endY := x+s.WidthInTilesMinus1+1, y+s.HeightInTilesMinus1+1
		if tile >= len(isUsed) || endX > columns || endY > len(h.rowHeights) {
			return invalid("position of a slice")
		}
		for row := y; row < endY; row++ {
			for column := x; column < endX; column++ {
				if isUsed[row*columns+column] {
					return invalid("tile in more than one slice")
				}
				isUsed[row*columns+column] = true
			}
		}
		if s.WidthInTilesMinus1 > 0 || s.HeightInTilesMinus1 > 0 {
			if err := l.addSlice(func() error { return l.addTiles(x, y, endX, endY) }); err != nil {
				return err
			}
		} else {
			// The tile can have more than one slice. The next shape is that of its last slice.
			for top := l.tileRows[y]; ; i++ {
				if i >= len(h.Slices) || h.Slices[i].height <= 0 {
					return invalid("height of a slice")
				}
				height := h.Slices[i].height
				if err := l.addSlice(func() error { return l.addBlocks(l.tileColumns[x], top, h.columnWidths[x], height) }); err != nil {
					return err
				}
				if top += height; top >= l.tileRows[y+1] {
					break
				}
			}
			s = &h.Slices[i]
		}
		if h.TileIdxDeltaPresentFlag {
			tile += s.TileIdxDelta
		} else if tile += s.WidthInTilesMinus1 + 1; tile%columns == 0 {
			tile += s.HeightInTilesMinus1 * columns
		}
	}
	for _, used := range isUsed {
		if !used {
			return invalid("tile without a slice")
		}
	}
	return nil
}

// planeSize returns the size of a plane in samples.
//
// Parameters:
//   - plane: the number of the plane.
func (l *layout) planeSize(plane int) (width, height int) {
	return ceilShift(l.width, int(l.shiftX[plane])), ceilShift(l.height, int(l.shiftY[plane]))
}

// logarithm returns the number of bits after the first one in a number.
//
// Parameters:
//   - v: the number. It must be larger than 0.
func logarithm(v int) int { return bits.Len(uint(v)) - 1 }
