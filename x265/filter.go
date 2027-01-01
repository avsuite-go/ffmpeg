// The filters for the rows of a frame in the x265 encoder
// Copyright (C) 2013-2020 MulticoreWare, Inc
//
// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or modify
// it under the terms of the GNU General Public License as published by
// the Free Software Foundation; either version 2 of the License, or
// (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU General Public License for more details.

// Ported to Go from encoder/framefilter.cpp, common/picyuv.cpp and encoder/frameencoder.cpp in x265 4.2, commit e444744c.

package x265

import (
	"crypto/md5"
	"hash"
)

// These are the methods for the check value of a decoded picture.
const (
	hashMD5 = iota + 1
	hashCRC
	hashSum
)

// crcTable has the remainder for each value of the high byte.
var crcTable = func() (table [256]uint16) {
	for i := range table {
		v := uint16(i) << 8
		for range 8 {
			v = v<<1 ^ v>>15*0x1021
		}
		table[i] = v
	}
	return table
}()

// pictureHash calculates the check values of the planes of a picture. A decoder compares them with its own picture.
type pictureHash[P sample] struct {
	kind   int
	md5    [3]hash.Hash
	values [3]uint32
	bytes  []byte // The bytes of one row.
}

// add continues the calculation with some rows of a picture.
//
// Parameters:
//   - pic: The picture.
//   - y, height: The range of rows in the plane of the brightness. The first call must start at 0.
//   - depth: The number of bits of a pixel.
func (h *pictureHash[P]) add(pic *picture[P], y, height, depth int) {
	for i := range pic.planeCount() {
		p, top, rows := &pic.planes[i], y, height
		if i != 0 {
			top, rows = top>>pic.shiftY, rows>>pic.shiftY
		}
		switch h.kind {
		case hashMD5:
			if y == 0 {
				h.md5[i] = md5.New()
			}
			for n := range rows {
				h.md5[i].Write(h.bytesOf(p.row(top+n), depth))
			}
		case hashCRC:
			// The original encoder starts again at each row of units for the color planes, and this is an error. The
			// streams must be equal, thus this code does the same.
			if y == 0 || i != 0 {
				h.values[i] = 0xffff
			}
			v := uint16(h.values[i])
			for n := range rows {
				for _, b := range h.bytesOf(p.row(top+n), depth) {
					v = (v<<8 | uint16(b)) ^ crcTable[v>>8]
				}
			}
			h.values[i] = uint32(v)
		case hashSum:
			if y == 0 {
				h.values[i] = 0
			}
			for n := range rows {
				h.values[i] += sumOfRow(p.row(top+n), top+n, depth)
			}
		}
	}
}

// bytesOf returns the pixels of a row as bytes. The low byte of a pixel is first.
//
// Parameters:
//   - row: The pixels.
//   - depth: The number of bits of a pixel.
func (h *pictureHash[P]) bytesOf(row []P, depth int) []byte {
	h.bytes = h.bytes[:0]
	for _, v := range row {
		h.bytes = append(h.bytes, byte(v))
		if depth > 8 {
			h.bytes = append(h.bytes, byte(uint16(v)>>8))
		}
	}
	return h.bytes
}

// sumOfRow returns the sum of the pixels of one row. A mask from the position changes each byte.
//
// Parameters:
//   - row: The pixels.
//   - y: The number of the row.
//   - depth: The number of bits of a pixel.
func sumOfRow[P sample](row []P, y, depth int) (sum uint32) {
	for x, v := range row {
		mask := uint8(x ^ y ^ x>>8 ^ y>>8)
		sum += uint32(uint8(v) ^ mask)
		if depth > 8 {
			sum += uint32(uint8(uint16(v)>>8) ^ mask)
		}
	}
	return sum
}

// digest returns the check value of a plane.
//
// Parameters:
//   - plane: The number of the plane.
func (h *pictureHash[P]) digest(plane int) []byte {
	v := h.values[plane]
	switch h.kind {
	case hashMD5:
		return h.md5[plane].Sum(nil)
	case hashCRC:
		crc := uint16(v)
		for range 2 {
			crc = crc<<8 ^ crcTable[crc>>8]
		}
		return []byte{byte(crc >> 8), byte(crc)}
	}
	return []byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
}

// pictureQuality has the differences between the source picture and the decoded picture.
type pictureQuality struct {
	errors     [3]uint64 // The sum of the squared errors of each plane.
	similarity float64
	blocks     int // The number of blocks in the similarity.
}

// frameFilter filters the rows of a frame after the encoder codes them. Each row must wait for the row below it, because
// the filter for the edges changes pixels of the row above.
type frameFilter[P sample] struct {
	params     *Parameters
	geometries []*geometryList // The positions of the coding units in each coding tree unit.
	frame      *frame[P]
	contexts   *entropyCoder // The state of the entropy coder at the start of a slice.
	sao        *saoFilter[P]
	useSAO     bool
	columns    int
	rows       int
	quality    pictureQuality
	hash       pictureHash[P]
	sums       [2][]similaritySums
}

// newFrameFilter returns a filter with its buffers.
//
// Parameters:
//   - p: The settings.
//   - geometries: The positions of the coding units in each coding tree unit.
func newFrameFilter[P sample](p *Parameters, geometries []*geometryList) *frameFilter[P] {
	f := &frameFilter[P]{
		params: p, geometries: geometries, sao: newSAOFilter[P](p), hash: pictureHash[P]{kind: p.PictureHash},
		columns: roundUp(p.Width, p.MaxCUSize) / p.MaxCUSize, rows: roundUp(p.Height, p.MaxCUSize) / p.MaxCUSize,
	}
	if p.SSIM {
		f.sums = [2][]similaritySums{make([]similaritySums, p.Width/4+1), make([]similaritySums, p.Width/4+1)}
	}
	return f
}

// start prepares the filter for a frame.
//
// Parameters:
//   - fr: The frame.
//   - contexts: The state of the entropy coder at the start of a slice.
func (f *frameFilter[P]) start(fr *frame[P], contexts *entropyCoder) {
	f.frame, f.contexts, f.quality = fr, contexts, pictureQuality{}
	f.useSAO = f.params.SAO && fr.data.slice.sao
	if f.useSAO {
		f.sao.start(fr)
	}
}

// filterRow filters a row of coding tree units. It also completes the row above, or this row if it is the last row of
// the slice.
//
// Parameters:
//   - row: The number of the row. The row and the row below it must be coded.
func (f *frameFilter[P]) filterRow(row int) {
	if !f.params.Deblock && !f.useSAO {
		f.finishRow(row)
		return
	}
	ctus := f.frame.data.ctus[row*f.columns:][:f.columns]
	previous := !ctus[0].firstRow
	if f.useSAO {
		f.sao.startRow(f.contexts)
	}
	// Each step is some columns behind the step before it, because it changes pixels that the earlier step reads.
	for column := range f.columns + 1 {
		if f.params.Deblock {
			if column < f.columns {
				f.deblock(&ctus[column], edgeVertical)
			}
			if column > 0 {
				f.deblock(&ctus[column-1], edgeHorizontal)
			}
		}
		if f.useSAO && column > 0 {
			f.sao.saveAbove(&ctus[column-1])
			if column > 1 {
				f.sao.selectUnit(&ctus[column-2])
			}
			if column > 2 && previous {
				f.applySAO(row-1, column-3, &f.sao.above[0])
			}
		}
	}
	if f.useSAO {
		f.sao.selectUnit(&ctus[f.columns-1])
		for column := max(f.columns-2, 0); column < f.columns && previous; column++ {
			f.applySAO(row-1, column, &f.sao.above[0])
		}
	}
	if previous {
		f.finishRow(row - 1)
	}
	if ctus[0].lastRow {
		for column := 0; column < f.columns && f.useSAO; column++ {
			f.applySAO(row, column, &f.sao.above[1])
		}
		f.finishRow(row)
	}
}

// deblock filters the edges of one coding tree unit.
//
// Parameters:
//   - c: The coding tree unit.
//   - dir: The direction of the edges.
func (f *frameFilter[P]) deblock(c *cuData, dir int) {
	deblockCTU(c, f.geometries[c.address], f.frame.recon, dir)
}

// applySAO adds the offsets to one coding tree unit.
//
// Parameters:
//   - row, column: The position of the coding tree unit.
//   - above: The rows above the coding tree unit before the filter.
func (f *frameFilter[P]) applySAO(row, column int, above *[3][]P) {
	c := &f.frame.data.ctus[row*f.columns+column]
	f.sao.applyUnit(c, above)
	if c.slice.pps.bypass {
		list := f.geometries[c.address]
		f.restore(c, list, &list[0])
	}
}

// restore copies the source pixels to the coding units without a loss.
//
// Parameters:
//   - c: The coding tree unit.
//   - list: The positions of the coding units.
//   - g: The position of the coding unit.
func (f *frameFilter[P]) restore(c *cuData, list *geometryList, g *geometry) {
	if int(c.depth[g.part]) > g.depth {
		for i := range 4 {
			if child := list.part(g, i); child.flags&geometryPresent != 0 {
				f.restore(c, list, child)
			}
		}
		return
	}
	if c.bypass[g.part] == 0 {
		return
	}
	to, from := f.frame.recon, f.frame.source
	x, y := c.x+int(zscanToX[g.part]), c.y+int(zscanToY[g.part])
	for i := range to.planeCount() {
		width, height := 1<<g.log2Size, 1<<g.log2Size
		if i != 0 {
			width, height = width>>to.shiftX, height>>to.shiftY
		}
		at := to.at(i, x, y)
		copyBlock(to.planes[i].pix[at:], to.planes[i].stride, from.planes[i].pix[at:], from.planes[i].stride, width, height)
	}
}

// finishRow makes the margins of a row and tells the other frame encoders that they can use the row. It also measures
// the quality.
//
// Parameters:
//   - row: The number of the row.
func (f *frameFilter[P]) finishRow(row int) {
	p, recon := f.params, f.frame.recon
	y := row * p.MaxCUSize
	height := min(p.MaxCUSize, p.Height-y)
	for i := range recon.planeCount() {
		to, top, rows := &recon.planes[i], y, height
		if i != 0 {
			top, rows = top>>recon.shiftY, rows>>recon.shiftY
		}
		to.extendRows(top, top+rows)
		if row == 0 {
			to.extendTop()
		}
		if row == f.rows-1 {
			to.extendBottom()
		}
	}
	f.frame.data.rows[row].set(1)
	if p.PSNR {
		f.addErrors(y, height)
	}
	if p.SSIM {
		f.addSimilarity(row)
	}
	if p.Slices == 1 {
		f.hash.add(recon, y, height, p.BitDepth)
	} else if f.hash.kind != 0 && f.isComplete() {
		f.hash.add(recon, 0, p.Height, p.BitDepth)
	}
}

// isComplete returns true if all rows of the frame are complete.
func (f *frameFilter[P]) isComplete() bool {
	for i := range f.frame.data.rows {
		if f.frame.data.rows[i].get() == 0 {
			return false
		}
	}
	return true
}

// addErrors adds the squared errors of some rows to the quality.
//
// Parameters:
//   - y, height: The range of rows.
func (f *frameFilter[P]) addErrors(y, height int) {
	recon, source := f.frame.recon, f.frame.source
	width := f.params.Width - f.params.conformance.right
	for i := range recon.planeCount() {
		w, h := width, height
		if i != 0 {
			w, h = w>>recon.shiftX, h>>recon.shiftY
		}
		a, b, at := &source.planes[i], &recon.planes[i], recon.at(i, 0, y)
		f.quality.errors[i] += fastest[P]().sse(a.pix[at:], a.stride, b.pix[at:], b.stride, w, h)
	}
}

// addSimilarity adds the similarity of a row of coding tree units to the quality. The blocks start 2 pixels after the
// left side, so that they are not equal to the blocks of the transform.
//
// Parameters:
//   - row: The number of the row.
func (f *frameFilter[P]) addSimilarity(row int) {
	size := f.params.MaxCUSize
	first, last := row*size+2, min((row+1)*size, f.params.Height)
	if row != 0 {
		first -= 4 + 8
	}
	if row != f.rows-1 {
		last = min((row+1)*size-4, f.params.Height)
	}
	width, height := (f.params.Width-2)>>2, (last-first)>>2
	a, b := &f.frame.recon.planes[0], &f.frame.source.planes[0]
	sum := float32(0)
	for y := range height {
		f.sums[0], f.sums[1] = f.sums[1], f.sums[0]
		at := a.at(2, first+4*y)
		for x := range width {
			f.sums[0][x] = sumSimilarity(a.pix[at+4*x:], a.stride, b.pix[at+4*x:], b.stride)
		}
		if y == 0 {
			continue
		}
		// The original encoder adds the values in groups of 4. The result has less precision than the sum of all.
		for x := 0; x < width-1; x += 4 {
			group := float32(0)
			for i := x; i < min(x+4, width-1); i++ {
				s := f.sums[0][i].add(f.sums[0][i+1]).add(f.sums[1][i]).add(f.sums[1][i+1])
				group += similarity(s, f.params.BitDepth)
			}
			sum += group
		}
	}
	f.quality.similarity += float64(sum)
	f.quality.blocks += (height - 1) * (width - 1)
}
