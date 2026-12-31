// Iterative motion search of the Snow encoder
// Copyright (C) 2004 Michael Niedermayer <michaelni@gmx.at>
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

// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.
// Ported to Go from libavcodec/snowenc.c in FFmpeg 9.1.

package snow

import (
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
)

// finding is the result of the first search for a block.
type finding struct {
	x, y  int16
	score int
}

// cacheSize is the number of positions in [refiner.cache].
const cacheSize = 1024

// refiner improves the motion of the blocks one after the other. Each block overlaps with its neighbors. Thus, a change can make a
// different motion of a neighbor better, and the refiner examines the neighbors again.
type refiner struct {
	*coder
	diameter   int // The size of the search pattern.
	penalty    int // The score of a block without a reference increases by this number.
	found      [maxReferences][]finding
	cache      [cacheSize]uint32 // The vectors that the refiner compared for the current block.
	generation uint32            // Tells which positions in the cache are for the current block.
	tables     [3]weightTables
	f          *avutil.Frame

	// These fields are for the current block.
	base     [3][4 * blockSize * blockSize]int16 // The contribution of the neighbors to the pixels, plus one half.
	weights  []uint16                            // The weights of the block with its missing neighbors.
	area     area                                // The part of the block in the picture, relative to the block with its overlaps.
	column   int
	row      int
	corner   [2]int // The position of the block with its overlaps.
	size     int    // The size of the block with its overlaps.
	predicts [4 * blockSize * blockSize]int16
}

// newRefiner makes the memory for the search.
//
// Parameters:
//   - c: the encoder.
//   - options: the options of the encoder.
func newRefiner(c *coder, options *avutil.Options) *refiner {
	r := &refiner{coder: c, penalty: options.Int("intra_penalty", 0, 0, math.MaxInt32)}
	r.diameter = options.Int("iterative_dia_size", 0, 0, math.MaxInt32)
	if r.diameter == 0 {
		r.diameter = max(options.Int("dia_size", 0, math.MinInt32, math.MaxInt32), 1)
	}
	r.tables[lumaWeights] = newWeightTables(c.depth, true)
	r.tables[lumaColorWeights] = newWeightTables(c.depth, false)
	if c.planeCount > 1 {
		r.tables[chromaColorWeights] = newWeightTables(c.depth+c.chromaShift, false)
	}
	for i := range r.found[:c.maxReferences] {
		r.found[i] = make([]finding, len(c.blocks))
	}
	return r
}

// findMotion finds the motion of all blocks.
//
// Parameters:
//   - f: the picture of the user.
func (r *refiner) findMotion(f *avutil.Frame) {
	// The first search also writes the blocks, but the packet does not need these data.
	var start rangecoder.Encoder
	motion := r.motion
	start.Fork(&r.coder.r)
	position := r.coder.r.Len()
	r.eachBlock(func(x, y int) { r.searchBlock(f, 0, x, y) })
	r.coder.r.Join(position, &start)
	r.motion = motion

	r.f = f
	for i := range r.planes[:r.planeCount] {
		r.setReferences(i)
	}
	const mostPasses = 25
	for pass := range mostPasses {
		changed := false
		for y := range r.rows {
			for x := range r.columns {
				if b := &r.blocks[y*r.columns+x]; pass == 0 || !b.isDone {
					b.isDone = true
					if r.refineBlock(x, y, pass == 0) {
						r.wakeNeighbors(x, y)
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
	}
	if r.depth == 1 {
		r.joinSmall()
	}
}

// wakeNeighbors tells that the neighbors of a block can become better.
//
// Parameters:
//   - column, row: the position of the block.
func (r *refiner) wakeNeighbors(column, row int) {
	for y := max(row-1, 0); y <= min(row+1, r.rows-1); y++ {
		for x := max(column-1, 0); x <= min(column+1, r.columns-1); x++ {
			if x != column || y != row {
				r.blocks[y*r.columns+x].isDone = false
			}
		}
	}
}

// startCache makes the cache empty.
func (r *refiner) startCache() {
	if r.generation == 0 {
		r.cache = [cacheSize]uint32{}
	}
	r.generation += 1 << 22
}

// isKnown tells if the refiner compared a vector for the current block, and puts it into the cache.
//
// Parameters:
//   - x, y: the vector.
//   - reference: the reference.
func (r *refiner) isKnown(x, y int, reference uint8) bool {
	index := (x + 31*y) & (cacheSize - 1)
	value := r.generation + uint32(x>>10) + uint32(y<<6) + uint32(reference)<<12
	if r.cache[index] == value {
		return true
	}
	r.cache[index] = value
	return false
}

// setPosition prepares the search for a block.
//
// Parameters:
//   - column, row: the position of the block.
func (r *refiner) setPosition(column, row int) {
	r.startCache()
	step := blockSize >> r.depth
	r.column, r.row, r.size = column, row, 2*step
	r.corner = [2]int{column*step - step/2, row*step - step/2}
	p := &r.planes[0]
	r.area = area{x: max(0, -r.corner[0]), y: max(0, -r.corner[1])}
	r.area.width = min(r.size, p.width-r.corner[0]) - r.area.x
	r.area.height = min(r.size, p.height-r.corner[1]) - r.area.y

	r.weights = r.tables[lumaWeights].at(column == 0, column == r.columns-1, row == 0, row == r.rows-1)
	r.copyEdges(r.corner[0], r.corner[1], r.size)
}

// weightTables has the weights of a block for each combination of the edges of the picture. At the edges, a block also has the weights of
// its missing neighbors.
type weightTables [16][]uint16

// These are the indexes in [refiner.tables]. The function that finds the color omits the neighbors at the corners of the picture.
const (
	lumaWeights = iota
	lumaColorWeights
	chromaColorWeights
)

// newWeightTables calculates the tables for a size.
//
// Parameters:
//   - shift: the size of a block with its overlaps is 2 * [blockSize] >> shift.
//   - hasCorners: true if a block in a corner has the weights of three missing neighbors, or false if it has only two of them.
func newWeightTables(shift int, hasCorners bool) (t weightTables) {
	size := 2 * blockSize >> shift
	step := size / 2
	// These are the distances to the missing neighbor and its existence.
	neighbor := func(at int, isFirst, isLast bool) (int, bool) {
		if at < step {
			return step, isFirst
		}
		return -step, isLast
	}
	weights := overlaps()[shift]
	for edges := range t {
		table := make([]uint16, size*size)
		for y := range size {
			down, hasRow := neighbor(y, edges&4 != 0, edges&8 != 0)
			for x := range size {
				right, hasColumn := neighbor(x, edges&1 != 0, edges&2 != 0)
				at := y*size + x
				sum := uint16(weights[at])
				if hasColumn {
					sum += uint16(weights[at+right])
				}
				if hasRow {
					sum += uint16(weights[at+down*size])
				}
				if hasColumn && hasRow && hasCorners {
					sum += uint16(weights[at+down*size+right])
				}
				table[at] = 4 * sum
			}
		}
		t[edges] = table
	}
	return t
}

// at returns a table.
//
// Parameters:
//   - isFirstColumn, isLastColumn, isFirstRow, isLastRow: true if the block has no neighbor in this direction.
func (t *weightTables) at(isFirstColumn, isLastColumn, isFirstRow, isLastRow bool) []uint16 {
	index := 0
	for i, isEdge := range [4]bool{isFirstColumn, isLastColumn, isFirstRow, isLastRow} {
		if isEdge {
			index |= 1 << i
		}
	}
	return t[index]
}

// copyEdges copies the pixels of the user that are not in the picture to the draft. Thus the score does not contain them.
//
// Parameters:
//   - x, y: the position of the area.
//   - size: the number of columns and rows.
func (r *refiner) copyEdges(x, y, size int) {
	p := &r.planes[0]
	if x >= 0 && y >= 0 && x+size <= p.width && y+size <= p.height {
		return
	}
	for row := y; row < y+size; row++ {
		dst, src := r.search.Draft(x, row)[:size], r.search.Source(x, row)[:size]
		if row < 0 || row >= p.height {
			copy(dst, src)
			continue
		}
		if x < 0 {
			copy(dst[:-x], src)
		}
		if end := max(p.width-x, 0); end < size {
			copy(dst[end:], src[end:])
		}
	}
}

// findColor returns the best color of the current block. It also calculates [refiner.base].
//
// Parameters:
//   - i: the index of the plane.
func (r *refiner) findColor(i int) uint8 {
	b := &r.blocks[r.row*r.columns+r.column]
	backup := *b
	defer func() { *b = backup }()
	b.isIntra, b.color[i] = true, 0

	shift, table := r.depth, lumaColorWeights
	if i > 0 {
		shift, table = shift+r.chromaShift, chromaColorWeights
	}
	p, base, f := &r.planes[i], r.base[i][:], planeOf(r.f, i, &r.planes[i])
	size := 2 * blockSize >> shift
	step := size / 2
	left, top := r.column*step-step/2, r.row*step-step/2
	// This is not always the last column or row, because the last blocks can have few pixels in the picture.
	weights := r.tables[table].at(r.column == 0, left+size > p.width, r.row == 0, top+size > p.height)
	errors, squares := 0, 0
	for part := range 4 {
		a := p.predictor.predictPart(&r.decoder, i, r.column+part&1, r.row+part>>1)
		if a.width <= 0 || a.height <= 0 {
			continue
		}
		x0, y0 := a.x-left, a.y-top
		mixBlocks.Best(base[y0*size+x0:], size, &p.predictor.parts, a.stride, a.width, a.height)
		for y := range a.height {
			at := (y0+y)*size + x0
			row, factors := base[at:][:a.width], weights[at:][:a.width]
			for x, pixel := range f.Pix[(a.y+y)*f.Stride+a.x:][:a.width] {
				row[x] += 1 << (fractionBits - 1)
				weight := int(factors[x])
				errors += (int(pixel) - int(row[x]>>fractionBits)) * weight
				squares += weight * weight
			}
		}
	}
	if squares == 0 {
		return 0
	}
	const one = 256 // The sum of the weights.
	round := squares / 2
	if errors < 0 {
		round = -round
	}
	return uint8(min(max((errors*one+round)/squares, 0), 255))
}

// measure returns the score of the current block with its motion data.
func (r *refiner) measure() int {
	b, step := &r.blocks[r.row*r.columns+r.column], r.size/2
	// The predictor makes blocks with 16 or fewer columns.
	for part := range 4 {
		left, top := part&1*step, part>>1*step
		pix, stride := r.predictor().predict(b, 0, r.corner[0]+left, r.corner[1]+top, step, step, part)
		for y := max(top, r.area.y); y < min(top+step, r.area.y+r.area.height); y++ {
			x0, x1 := max(left, r.area.x), min(left+step, r.area.x+r.area.width)
			if x0 >= x1 {
				break
			}
			at := y*r.size + x0
			blend.Best(r.search.Draft(r.corner[0]+x0, r.corner[1]+y)[:x1-x0], pix[(y-top)*stride+x0-left:], r.weights[at:], r.base[0][at:])
		}
	}
	score := 0
	if step == blockSize {
		for part := range 4 {
			score += r.compare(r.corner[0]+part&1*step, r.corner[1]+part>>1*step, step)
		}
	} else {
		score = r.compare(r.corner[0], r.corner[1], r.size)
	}
	size := 0
	for i := range 4 {
		size += r.dataSize(r.column+i&1-i>>1, r.row+i>>1, 1)
	}
	if r.column == r.columns-2 {
		size += r.dataSize(r.column+1, r.row+1, 1)
	}
	return score + size*r.search.Penalty()
}

// predictor returns the predictor for the luma.
func (r *refiner) predictor() *predictor { return &r.planes[0].predictor }

// compare returns the difference between the draft and the picture of the user.
//
// Parameters:
//   - x, y: the position.
//   - size: the number of columns and rows.
func (r *refiner) compare(x, y, size int) int {
	return r.search.Compare(r.search.Source(x, y), r.search.Draft(x, y), size)
}

// dataSize returns an estimate of the number of bits for the motion data of a block.
//
// Parameters:
//   - x, y: the position of the block. It can be out of the picture.
//   - width: the number of small blocks in a row of the block.
func (r *refiner) dataSize(x, y, width int) int {
	if x < 0 || x >= r.columns || y >= r.rows {
		return 0
	}
	at := y*r.columns + x
	b := &r.blocks[at]
	n := around{left: &middle, top: &middle, at: at}
	if x > 0 {
		n.left = &r.blocks[at-1]
	}
	if y > 0 {
		n.top = &r.blocks[at-r.columns]
	}
	n.topLeft = n.left
	if x > 0 && y > 0 {
		n.topLeft = &r.blocks[at-r.columns-1]
	}
	if n.topRight = n.topLeft; y > 0 && x+width < r.columns {
		n.topRight = &r.blocks[at-r.columns+width]
	}
	length := func(v int) int { return logarithm(2 * max(v, -v)) }
	if b.isIntra {
		sum := 0
		for i := range b.color {
			sum += length(int(n.left.color[i]) - int(b.color[i]))
		}
		return 3 + 2*sum
	}
	px, py := r.predictVector(b.reference, &n)
	return 2 * (1 + length(int(px)-int(b.x)) + length(int(py)-int(b.y)) + length(int(b.reference)))
}

// tryColor uses a color for the current block if the score is better.
//
// Parameters:
//   - color: the color.
//   - best: the best score. The function changes it.
func (r *refiner) tryColor(color [3]uint8, best *int) {
	b := &r.blocks[r.row*r.columns+r.column]
	backup := *b
	b.color, b.isIntra = color, true
	if score := r.measure() + r.penalty; score < *best {
		*best = score
		return
	}
	*b = backup
}

// tryVector uses a vector for the current block if the score is better.
//
// Parameters:
//   - x, y: the vector.
//   - best: the best score. The function changes it.
func (r *refiner) tryVector(x, y int, best *int) bool {
	b := &r.blocks[r.row*r.columns+r.column]
	if r.isKnown(x, y, b.reference) {
		return false
	}
	backup := *b
	b.x, b.y, b.isIntra = int16(x), int16(y), false
	if score := r.measure(); score < *best {
		*best = score
		return true
	}
	*b = backup
	return false
}

// refineBlock finds the best motion data of a block. It returns true if they changed.
//
// Parameters:
//   - column, row: the position of the block.
//   - isFirst: true if the refiner did not examine the block before.
func (r *refiner) refineBlock(column, row int, isFirst bool) bool {
	r.setPosition(column, row)
	at := row*r.columns + column
	b := &r.blocks[at]
	backup := *b
	color := b.color
	for i := range r.planes[:r.planeCount] {
		color[i] = r.findColor(i)
	}

	best := math.MaxInt32
	if !isFirst && b.isIntra {
		r.tryColor(b.color, &best)
	} else {
		r.tryVector(int(b.x), int(b.y), &best)
	}
	chosen, chosenScore := *b, best
	for i := range r.referenceCount {
		found := r.found[i]
		if found[at].score > r.found[chosen.reference][at].score*3/2 {
			continue
		}
		b.reference, best = uint8(i), math.MaxInt32
		r.searchAround(found, at, &best)
		found[at].x, found[at].y = b.x, b.y
		if best < chosenScore {
			chosen, chosenScore = *b, best
		}
	}
	*b, best = chosen, chosenScore
	r.tryColor(color, &best)
	return !b.isEqual(&backup)
}

// searchAround finds the best vector for the reference of the current block.
//
// Parameters:
//   - found: the vectors of all blocks for the reference.
//   - at: the index of the block.
//   - best: the best score. The function changes it.
func (r *refiner) searchAround(found []finding, at int, best *int) {
	b := &r.blocks[at]
	r.tryVector(int(found[at].x), int(found[at].y), best)
	r.tryVector(0, 0, best)
	for _, neighbor := range [4]struct {
		offset int
		exists bool
	}{{-r.columns, r.row > 0}, {-1, r.column > 0}, {1, r.column+1 < r.columns}, {r.columns, r.row+1 < r.rows}} {
		if neighbor.exists {
			v := &found[at+neighbor.offset]
			r.tryVector(int(v.x), int(v.y), best)
		}
	}
	const unit = 4 // The distance between two positions.
	for changed := true; changed; {
		changed = false
		x, y := int(b.x), int(b.y)
		for i := range r.diameter {
			for j := range i {
				a, c := unit*(i-j), unit*j
				for _, step := range [4][2]int{{a, c}, {-a, -c}, {-c, a}, {c, -a}} {
					changed = r.tryVector(x+step[0], y+step[1], best) || changed
				}
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, step := range [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {-1, -1}, {1, -1}, {-1, 1}} {
			changed = r.tryVector(int(b.x)+step[0], int(b.y)+step[1], best) || changed
		}
	}
}

// joinSmall uses the same motion for four small blocks if the score is then better.
func (r *refiner) joinSmall() {
	for row := 0; row < r.rows; row += 2 {
		for column := 0; column < r.columns; column += 2 {
			at := row*r.columns + column
			if r.isUniform(at) {
				continue
			}
			r.startCache()
			r.column, r.row = column, row
			small := [4]*block{&r.blocks[at], &r.blocks[at+1], &r.blocks[at+r.columns], &r.blocks[at+r.columns+1]}
			best := r.measureLarge()
			x, y := 2, 2 // This rounds the mean values.
			for _, b := range small {
				x, y = x+int(b.x), y+int(b.y)
			}
			r.tryLarge(small, x>>2, y>>2, 0, &best)
			for _, b := range small {
				if !b.isIntra {
					r.tryLarge(small, int(b.x), int(b.y), b.reference, &best)
				}
			}
		}
	}
}

// tryLarge uses one vector for four small blocks if the score is better.
//
// Parameters:
//   - small: the blocks.
//   - x, y: the vector.
//   - reference: the reference.
//   - best: the best score. The function changes it.
func (r *refiner) tryLarge(small [4]*block, x, y int, reference uint8, best *int) {
	if r.isKnown(x, y, small[0].reference) {
		return
	}
	var backup [4]block
	for i, b := range small {
		backup[i] = *b
	}
	joined := backup[0]
	joined.x, joined.y, joined.reference, joined.isIntra = int16(x), int16(y), reference, false
	for _, b := range small {
		*b = joined
	}
	if score := r.measureLarge(); score < *best {
		*best = score
		return
	}
	for i, b := range small {
		*b = backup[i]
	}
}

// measureLarge returns the score of four small blocks.
func (r *refiner) measureLarge() int {
	step, p := blockSize>>r.depth, r.predictor()
	stride := r.search.Stride()
	score := 0
	for part := range 9 {
		column, row := r.column+part%3, r.row+part/3
		x, y := column*step-step/2, row*step-step/2
		if a := p.predictPart(&r.decoder, 0, column, row); a.width > 0 && a.height > 0 {
			mixBlocks.Best(r.predicts[:], step, &p.parts, a.stride, a.width, a.height)
			for i := range a.height {
				out := r.search.Draft(a.x, a.y)[i*stride:][:a.width]
				for x, v := range r.predicts[i*step:][:a.width] {
					out[x] = clip((int32(v) + 1<<(fractionBits-1)) >> fractionBits)
				}
			}
		}
		r.copyEdges(x, y, step)
		score += r.compare(x, y, step)
	}
	size, others := 0, [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}, {2, 0}, {2, 1}, {-1, 2}, {0, 2}, {1, 2}}
	if r.isUniform(r.row*r.columns + r.column) {
		size, others = r.dataSize(r.column, r.row, 2), others[4:]
	}
	for _, offset := range others {
		size += r.dataSize(r.column+offset[0], r.row+offset[1], 1)
	}
	return score + size*r.search.Penalty()
}
