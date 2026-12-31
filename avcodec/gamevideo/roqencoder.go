// id RoQ video encoder
// Copyright (c) 2007 Vitor Sessak
// Copyright (c) 2004-2007 Eric Lasota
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

// Ported to Go from libavcodec/roqvideoenc.c in FFmpeg 9.1.

package gamevideo

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/elbg"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
	"github.com/avsuite-go/kernels/base/kernel"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

const (
	roqEntries     = 256 // The number of entries in a codebook.
	roqCellValues  = 6   // The number of values in a cell.
	roqLumaWeight  = 4   // An error of the brightness is more important than an error of a color.
	roqImpossible  = math.MaxInt32
	roqLargestMove = 7
)

// roqMethod is a method to store a block. Its number is the command.
type roqMethod uint8

const (
	roqKeep   roqMethod = iota // The block does not change.
	roqMove                    // The block is a copy from the last picture.
	roqGroup                   // The block is a group from the codebook.
	roqDivide                  // The four quarters of the block are separate.
	roqMethods
)

func init() {
	support := picture.Formats(avutil.PixelFormatYUVJ444P)
	support.Ranges = []avutil.ColorRange{avutil.RangeFull}
	picture.RegisterEncoder(avcodec.Descriptor{
		ID: "roq", Name: "roqvideo", LongName: "id RoQ video", Options: []string{"quake3_compat", "g", "q", "global_quality"},
	}, support, openRoqCoder)
}

// roqVector is a movement in pixels.
type roqVector struct{ x, y int8 }

// roqChoice is the best method for a block.
type roqChoice struct {
	method roqMethod
	vector roqVector
	group  uint8
	error  int32
	bits   int // The number of bits in the packet.
}

// roqBlock has the choices for a block of 8x8 pixels.
type roqBlock struct {
	x, y int
	roqChoice
	quarters [4]roqQuarter
}

// roqQuarter has the choices for a block of 4x4 pixels.
type roqQuarter struct {
	roqChoice
	cells [4]uint8
}

// roqCoder makes RoQ packets.
//
// For each picture, it finds 256 cells and 256 groups of four cells that are similar to the blocks. Then it selects for each block the
// method with the smallest sum of the error and the size.
type roqCoder struct {
	roqPictures
	source      []byte // The planes of the frame.
	isLimited   bool   // The packets are correct for the game "Quake III".
	keyDistance int
	lambda      int64 // Refer to [avcodec.ReadLambda].
	count       int   // The number of pictures after the last key picture.
	hasFirst    bool

	points               []int32 // The cells of the frame. Four cells that come together are a block of 4x4 pixels.
	cellBook, groupBook  *elbg.Codebook
	cells                [roqEntries]roqCell
	table                roqTable // The cells in a different sequence.
	groups               [roqEntries][roqSmall]uint8
	groupCount           int
	vectors, lastVectors [2][]roqVector // The vectors for blocks of 8x8 pixels, and those for blocks of 4x4 pixels.
	blocks               []roqBlock
	commands             roqCommandWriter
}

// openRoqCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openRoqCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const block, most = 16, math.MaxUint16
	width, height := frames.Width, frames.Height
	if width%block != 0 || height%block != 0 {
		return picture.Encoding{}, picture.Unsupported("size that is not a multiple of 16")
	}
	if width > most || height > most {
		return picture.Encoding{}, picture.Unsupported("size larger than 65535")
	}
	random := lfg.New(1)
	c := &roqCoder{
		roqPictures: newRoqPictures(width, height), source: make([]byte, 3*width*height),
		isLimited: options.Bool("quake3_compat", true), keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32),
		lambda: avcodec.ReadLambda(options), points: make([]int32, 0, width*height/4*roqCellValues), groupCount: roqEntries,
	}
	if c.isLimited {
		c.groupCount-- // The game does not accept 256 groups.
	}
	c.groupBook = elbg.New(c.groupCount, roqSmall*roqCellValues, &random)
	c.cellBook = elbg.New(roqEntries, roqCellValues, &random)
	for i, size := range [2]int{8, 4} {
		c.vectors[i], c.lastVectors[i] = make([]roqVector, width*height/(size*size)), make([]roqVector, width*height/(size*size))
	}
	for y := 0; y < height; y += block {
		for x := 0; x < width; x += block {
			for i := range 4 {
				c.blocks = append(c.blocks, roqBlock{x: x + i&1*8, y: y + i>>1*8})
			}
		}
	}
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *roqCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const information = 0x1001
	if c.count == c.keyDistance {
		c.count = 0
	}
	if !c.hasFirst {
		out.Data = appendRoqHeader(out.Data, information, 8, 0)
		for _, v := range [4]int{c.width, c.height, 8, 4} {
			out.Data = binary.LittleEndian.AppendUint16(out.Data, uint16(v))
		}
		c.hasFirst = true
	}
	size := c.width * c.height
	for plane := range 3 {
		for y := range c.height {
			copy(c.source[plane*size+y*c.width:][:c.width], picture.Row(f, plane, y))
		}
	}
	c.findCodebooks()
	if c.count > 0 {
		c.findVectors(0, 8)
		c.findVectors(1, 4)
	}
	if err := c.choose(); err != nil {
		return err
	}
	out.Data = c.writeBlocks(c.writeCodebooks(out.Data))
	out.Dependent = c.count > 0
	c.current, c.last = c.last, c.current
	c.vectors, c.lastVectors = c.lastVectors, c.vectors
	c.count++
	return nil
}

// appendRoqHeader adds the header of a chunk to a packet, and returns the packet.
//
// Parameters:
//   - data: the packet.
//   - kind: the type of the chunk.
//   - size: the size of its contents.
//   - argument: a number whose meaning depends on the type.
func appendRoqHeader(data []byte, kind uint16, size int, argument uint16) []byte {
	data = binary.LittleEndian.AppendUint16(data, kind)
	data = binary.LittleEndian.AppendUint32(data, uint32(size))
	return binary.LittleEndian.AppendUint16(data, argument)
}

// findCodebooks calculates the cells and the groups for the frame.
func (c *roqCoder) findCodebooks() {
	c.points = c.points[:0]
	for y := 0; y < c.height; y += 4 {
		for x := 0; x < c.width; x += 4 {
			for i := range 4 {
				sums := c.sum(x+i&1*2, y+i&2, 1)
				luma, chroma := sums.luma, sums.chroma
				c.points = append(c.points, luma[0], luma[1], luma[2], luma[3], (chroma[0]+2)/4, (chroma[1]+2)/4)
			}
		}
	}
	c.groupBook.Find(c.points, 1)
	c.cellBook.Find(c.points, 1)
	for i := range c.cells {
		cell := &c.cells[i]
		cell.set(c.cellBook.Entries[i*roqCellValues:])
		for j, v := range c.cellBook.Entries[i*roqCellValues:][:roqCellValues] {
			c.table[j][i] = v
		}
		c.table[roqCellValues][i] = cell.sum().squares
	}
	var distances [roqEntries]int32
	// Each cell of a group becomes the cell from the codebook that is nearest to it.
	for i := range c.groups[:c.groupCount] {
		for j := range roqSmall {
			var cell roqCell
			cell.set(c.groupBook.Entries[(i*roqSmall+j)*roqCellValues:])
			measureCells.Best(&distances, &c.table, cell.sum())
			best := 0
			for k, v := range distances {
				if v < distances[best] {
					best = k
				}
			}
			c.groups[i][j] = uint8(best)
		}
	}
}

// set copies the values of an entry to the cell.
//
// Parameters:
//   - values: the values.
func (c *roqCell) set(values []int32) {
	for i := range c.luma {
		c.luma[i] = byte(values[i])
	}
	c.chroma = [2]byte{byte(values[4]), byte(values[5])}
}

// square returns the square of a value.
//
// Parameters:
//   - v: the value.
func square(v byte) int32 { return int32(v) * int32(v) }

// roqSums has the sums that are sufficient to compare a block with cells.
type roqSums struct {
	luma    [4]int32
	chroma  [2]int32
	squares int32 // The sum of the squared values with their weights.
	scale   int32 // The number of pixels for each value of the brightness.
}

// sum returns the sums for a cell.
func (c *roqCell) sum() roqSums {
	s := roqSums{scale: 1, chroma: [2]int32{4 * int32(c.chroma[0]), 4 * int32(c.chroma[1])}}
	for i, v := range c.luma {
		s.luma[i] = int32(v)
		s.squares += roqLumaWeight * square(v)
	}
	s.squares += 4 * (square(c.chroma[0]) + square(c.chroma[1]))
	return s
}

// sum returns the sums for a block of the frame.
//
// Parameters:
//   - x, y: the position.
//   - scale: the number of rows and columns for each value of the brightness.
func (c *roqCoder) sum(x, y, scale int) roqSums {
	s := roqSums{scale: int32(scale * scale)}
	for plane := range 3 {
		squares := int32(0)
		for i := range 2 * scale {
			row := c.source[(plane*c.height+y+i)*c.width+x:][:2*scale]
			for half, part := range [2][]byte{row[:scale], row[scale:]} {
				sum := int32(0)
				for _, v := range part {
					sum += int32(v)
					squares += square(v)
				}
				if plane == 0 {
					s.luma[i/scale*2+half] += sum
				} else {
					s.chroma[plane-1] += sum
				}
			}
		}
		if plane == 0 {
			squares *= roqLumaWeight
		}
		s.squares += squares
	}
	return s
}

// roqTable has the values of all cells. Each row has one of the six values, and the last row has the sums of the squares.
type roqTable [roqCellValues + 1][roqEntries]int32

// factors returns the factor of each row of the table for the calculation of the squared distances.
func (s *roqSums) factors() [roqCellValues + 1]int32 {
	const luma = -2 * roqLumaWeight
	return [...]int32{luma * s.luma[0], luma * s.luma[1], luma * s.luma[2], luma * s.luma[3], -2 * s.chroma[0], -2 * s.chroma[1], s.scale}
}

// measureCells calculates the squared distances between a block and all cells. This operation uses most of the time of the encoder.
var measureCells = kernel.New(measureCellsPlain)

// measureCellsPlain is the portable version of [measureCells].
//
// Parameters:
//   - distances: gets the distances.
//   - table: the cells.
//   - s: the sums of the block.
func measureCellsPlain(distances *[roqEntries]int32, table *roqTable, s roqSums) {
	f := s.factors()
	for i := range distances {
		distances[i] = s.squares + f[0]*table[0][i] + f[1]*table[1][i] + f[2]*table[2][i] + f[3]*table[3][i] +
			f[4]*table[4][i] + f[5]*table[5][i] + f[6]*table[6][i]
	}
}

// findVectors finds a movement for each block.
//
// Parameters:
//   - list: the index of the list of vectors.
//   - size: the number of rows and columns in a block.
func (c *roqCoder) findVectors(list, size int) {
	offsets := [8]roqVector{{0, -1}, {0, 1}, {-1, 0}, {1, 0}, {-1, 1}, {1, -1}, {-1, -1}, {1, 1}}
	columns := c.width / size
	vectors, last := c.vectors[list], c.lastVectors[list]
	for i := range vectors {
		x, y := i%columns*size, i/columns*size
		best := roqVector{}
		lowest := c.measureMove(x, y, best, size)
		try := func(v roqVector) {
			if v == best {
				return
			}
			if sum := c.measureMove(x, y, v, size); sum < lowest {
				lowest, best = sum, v
			}
		}
		if list == 1 {
			try(c.vectors[0][y/8*(c.width/8)+x/8])
		}
		for _, neighbor := range [3]int{i, i + 1, i + columns} {
			if neighbor < len(last) {
				try(last[neighbor])
			}
		}
		if y > 0 {
			left, top, right := vectors[i-1], vectors[i-columns], vectors[i-columns+1]
			try(roqVector{int8(blocks.Median(int32(left.x), int32(top.x), int32(right.x))),
				int8(blocks.Median(int32(left.y), int32(top.y), int32(right.y)))})
			try(left)
			try(top)
			try(right)
		} else if x > 0 {
			try(vectors[i-1])
		}
		for isBetter := true; isBetter; {
			before, center := lowest, best
			for _, offset := range offsets {
				try(roqVector{center.x + offset.x, center.y + offset.y})
			}
			isBetter = lowest != before
		}
		vectors[i] = best
	}
}

// measureMove returns the error of a movement.
//
// Parameters:
//   - x, y: the position of the block.
//   - v: the movement.
//   - size: the number of rows and columns.
func (c *roqCoder) measureMove(x, y int, v roqVector, size int) int32 {
	fromX, fromY := x+int(v.x), y+int(v.y)
	if max(v.x, -v.x, v.y, -v.y) > roqLargestMove || fromX < 0 || fromX > c.width-size || fromY < 0 || fromY > c.height-size {
		return roqImpossible
	}
	return c.compare(c.last, x, y, fromX, fromY, size)
}

// compare returns the squared distance between a block of the frame and a block of a different picture.
//
// Parameters:
//   - other: the planes of the different picture.
//   - x, y: the position in the frame.
//   - fromX, fromY: the position in the different picture.
//   - size: the number of rows and columns.
func (c *roqCoder) compare(other []byte, x, y, fromX, fromY, size int) (sum int32) {
	for plane := range 3 {
		for i := range size {
			row := (plane*c.height + i) * c.width
			a, b := c.source[row+y*c.width+x:][:size], other[row+fromY*c.width+fromX:][:size]
			for j, v := range a {
				d := int32(v) - int32(b[j])
				sum += d * d
			}
		}
		if plane == 0 {
			sum *= roqLumaWeight
		}
	}
	return sum
}

// choose selects the method for each block.
func (c *roqCoder) choose() error {
	const mostBytes, largest = math.MaxUint16, 100000
	for lambda := c.lambda; ; lambda += lambda / 2 {
		total := 0
		for i := range c.blocks {
			c.chooseBlock(&c.blocks[i], lambda)
			total += c.blocks[i].bits
		}
		if !c.isLimited || total/8 <= mostBytes {
			return nil
		}
		if lambda > largest {
			return picture.Unsupported("picture that is too large for the game Quake III")
		}
	}
}

// chooseBlock selects the method for a block of 8x8 pixels.
//
// Parameters:
//   - b: the block.
//   - lambda: the weight of one bit.
func (c *roqCoder) chooseBlock(b *roqBlock, lambda int64) {
	errors, bits := [roqMethods]int32{}, [roqMethods]int{2, 10, 10, 2}
	var distances [4][roqEntries]int32
	for i := range b.quarters {
		q := &b.quarters[i]
		c.chooseQuarter(q, b.x+i&1*4, b.y+i>>1*4, lambda)
		errors[roqDivide] += q.error
		bits[roqDivide] += q.bits
		measureCells.Best(&distances[i], &c.table, c.sum(b.x+i&1*4, b.y+i>>1*4, 2))
	}
	c.compareAll(&b.roqChoice, &errors, &distances, b.x, b.y, 0, 8)
	b.pick(&errors, &bits, lambda)
}

// chooseQuarter selects the method for a block of 4x4 pixels.
//
// Parameters:
//   - q: the block.
//   - x, y: its position.
//   - lambda: the weight of one bit.
func (c *roqCoder) chooseQuarter(q *roqQuarter, x, y int, lambda int64) {
	errors := [roqMethods]int32{}
	var distances [4][roqEntries]int32
	nearest := c.cellBook.Nearest[(y/4*(c.width/4)+x/4)*4:]
	for i := range distances {
		measureCells.Best(&distances[i], &c.table, c.sum(x+i&1*2, y+i&2, 1))
		q.cells[i] = uint8(nearest[i])
		errors[roqDivide] += distances[i][q.cells[i]]
	}
	c.compareAll(&q.roqChoice, &errors, &distances, x, y, 1, 4)
	q.pick(&errors, &[roqMethods]int{2, 10, 10, 34}, lambda)
}

// compareAll calculates the errors of the methods that do not divide the block.
//
// Parameters:
//   - choice: gets the vector and the best group.
//   - errors: gets the errors.
//   - distances: the squared distances between the four quarters of the block and all cells.
//   - x, y: the position of the block.
//   - list: the index of the list of vectors.
//   - size: the number of rows and columns.
func (c *roqCoder) compareAll(choice *roqChoice, errors *[roqMethods]int32, distances *[4][roqEntries]int32, x, y, list, size int) {
	errors[roqKeep], errors[roqMove], errors[roqGroup] = roqImpossible, roqImpossible, roqImpossible
	if c.count >= 1 {
		choice.vector = c.vectors[list][y/size*(c.width/size)+x/size]
		errors[roqMove] = c.measureMove(x, y, choice.vector, size)
	}
	if c.count >= 2 {
		errors[roqKeep] = c.compare(c.current, x, y, x, y, size)
	}
	// A group has only four cells. Thus the sum of four known distances replaces a comparison of all pixels.
	for i, g := range c.groups[:c.groupCount] {
		if sum := distances[0][g[0]] + distances[1][g[1]] + distances[2][g[2]] + distances[3][g[3]]; sum < errors[roqGroup] {
			errors[roqGroup], choice.group = sum, uint8(i)
		}
	}
}

// pick selects the method with the smallest sum of the error and the size.
//
// Parameters:
//   - errors: the errors.
//   - bits: the sizes.
//   - lambda: the weight of one bit.
func (c *roqChoice) pick(errors *[roqMethods]int32, bits *[roqMethods]int, lambda int64) {
	lowest := int64(math.MaxInt64)
	for i, v := range errors {
		if v == roqImpossible {
			continue
		}
		if cost := avcodec.LambdaScale*int64(v) + lambda*int64(bits[i]); cost < lowest {
			lowest = cost
			c.method, c.error, c.bits = roqMethod(i), v, bits[i]
		}
	}
}

// roqRemap gives new numbers to the entries of a codebook that the picture uses.
type roqRemap struct {
	isUsed  [roqEntries]bool
	numbers [roqEntries]uint8
	count   int
}

// assign calculates the new numbers. The used entries stay in the same order.
func (r *roqRemap) assign() {
	for i, isUsed := range r.isUsed {
		if isUsed {
			r.numbers[i] = uint8(r.count)
			r.count++
		}
	}
}

// writeCodebooks adds the used entries of the codebooks to a packet, and returns the packet.
//
// Parameters:
//   - data: the packet.
func (c *roqCoder) writeCodebooks(data []byte) []byte {
	const codebook = 0x1002
	var cells, groups roqRemap
	for i := range c.blocks {
		b := &c.blocks[i]
		if b.method == roqGroup {
			groups.isUsed[b.group] = true
		}
		if b.method != roqDivide {
			continue
		}
		for j := range b.quarters {
			switch q := &b.quarters[j]; q.method {
			case roqGroup:
				groups.isUsed[q.group] = true
			case roqDivide:
				for _, cell := range q.cells {
					cells.isUsed[cell] = true
				}
			}
		}
	}
	for i, isUsed := range groups.isUsed {
		if isUsed {
			for _, cell := range c.groups[i] {
				cells.isUsed[cell] = true
			}
		}
	}
	cells.assign()
	groups.assign()
	c.commands.cells, c.commands.groups = cells.numbers, groups.numbers
	if cells.count == 0 {
		return data
	}
	data = appendRoqHeader(data, codebook, cells.count*roqCellValues+groups.count*roqSmall, uint16(cells.count<<8|groups.count&0xFF))
	for i, isUsed := range cells.isUsed {
		if isUsed {
			data = append(append(data, c.cells[i].luma[:]...), c.cells[i].chroma[:]...)
		}
	}
	for i, isUsed := range groups.isUsed {
		if isUsed {
			for _, cell := range c.groups[i] {
				data = append(data, cells.numbers[cell])
			}
		}
	}
	return data
}

// roqCommandWriter writes the commands. Eight commands come together, and then their arguments.
type roqCommandWriter struct {
	data          []byte
	arguments     []byte
	bits          uint16
	count         int
	cells, groups [roqEntries]uint8 // The new numbers of the entries.
}

// add writes a command.
//
// Parameters:
//   - method: the command.
//   - arguments: its arguments.
func (w *roqCommandWriter) add(method roqMethod, arguments ...byte) {
	const most = 8
	w.bits = w.bits<<2 | uint16(method)
	w.arguments = append(w.arguments, arguments...)
	if w.count++; w.count == most {
		w.data = append(binary.LittleEndian.AppendUint16(w.data, w.bits), w.arguments...)
		w.arguments, w.bits, w.count = w.arguments[:0], 0, 0
	}
}

// writeBlocks adds the blocks to a packet, and returns the packet. It also makes the picture that the decoder will have.
//
// Parameters:
//   - data: the packet.
func (c *roqCoder) writeBlocks(data []byte) []byte {
	const picture, headerSize = 0x1011, 8
	start := len(data) + headerSize
	w := &c.commands
	w.data = appendRoqHeader(data, picture, 0, 0)
	for i := range c.blocks {
		b := &c.blocks[i]
		if b.method != roqDivide {
			c.writeChoice(&b.roqChoice, b.x, b.y, 8)
			continue
		}
		w.add(roqDivide)
		for j := range b.quarters {
			q, x, y := &b.quarters[j], b.x+j&1*4, b.y+j>>1*4
			if q.method != roqDivide {
				c.writeChoice(&q.roqChoice, x, y, 4)
				continue
			}
			w.add(roqDivide, w.cells[q.cells[0]], w.cells[q.cells[1]], w.cells[q.cells[2]], w.cells[q.cells[3]])
			for k, cell := range q.cells {
				c.paint(x+k&1*2, y+k&2, 1, &c.cells[cell])
			}
		}
	}
	for w.count > 0 {
		w.add(roqKeep)
	}
	binary.LittleEndian.PutUint32(w.data[start-headerSize+2:], uint32(len(w.data)-start))
	return w.data
}

// writeChoice writes a block that is not divided.
//
// Parameters:
//   - b: the choice.
//   - x, y: the position of the block.
//   - size: the number of rows and columns.
func (c *roqCoder) writeChoice(b *roqChoice, x, y, size int) {
	const bias = 8
	switch b.method {
	case roqMove:
		c.commands.add(roqMove, byte(bias-b.vector.x)<<4|byte(bias-b.vector.y))
		c.copyBlock(x, y, int(b.vector.x), int(b.vector.y), size)
	case roqGroup:
		c.commands.add(roqGroup, c.commands.groups[b.group])
		for i, cell := range c.groups[b.group] {
			c.paint(x+i&1*(size/2), y+i>>1*(size/2), size/4, &c.cells[cell])
		}
	default:
		c.commands.add(roqKeep)
	}
}
