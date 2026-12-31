// Sorenson Video 1 encoder
// Copyright (c) 2004 Mike Melanson <melanson@pcisys.net>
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

// Ported to Go from libavcodec/svq1enc.c in FFmpeg 9.1.

package svq1

import (
	"math"

	"github.com/avsuite-go/ffmpeg/internal/bitio"
	"github.com/avsuite-go/kernels/base/kernel"
)

// residual has the values that the vectors of a macroblock must describe.
type residual [macroblockSize * macroblockSize]int16

// load calculates the values.
//
// Parameters:
//   - pixels: the pixels of the macroblock.
//   - predicted: the prediction, or nil.
//   - stride: the distance between two rows in pixels and predicted.
func (r *residual) load(pixels, predicted []byte, stride int) {
	for y := range macroblockSize {
		row, src := r[y*macroblockSize:][:macroblockSize], pixels[y*stride:][:macroblockSize]
		for x, v := range src {
			row[x] = int16(v)
		}
		if predicted != nil {
			for x, v := range predicted[y*stride:][:macroblockSize] {
				row[x] -= int16(v)
			}
		}
	}
}

// node is the description of a block. A block is a macroblock or a part of it.
type node struct {
	isDivided bool // The two halves of the block have their own descriptions.
	stages    int8
	mean      int16
	entries   [mostStages]uint8 // The number of the vector for each stage.
}

// tree has the descriptions of all blocks in a macroblock. The two halves of the block i have the numbers 2i+1 and 2i+2. This is also
// the sequence in the bitstream.
type tree struct {
	nodes   [1<<levels - 1]node
	squares int // The sum of the squares of all values.
	score   int // The sum of the squared errors and the weighted number of bits.
}

// visit calls a function for each block that is not divided.
//
// Parameters:
//   - i: the number of the first block.
//   - level: its size. Refer to [vectorSize].
//   - x, y: its position.
//   - f: the function. Its parameters are the same.
func (t *tree) visit(i, level, x, y int, f func(i, level, x, y int)) {
	if !t.nodes[i].isDivided {
		f(i, level, x, y)
		return
	}
	right, down := halfStep(level)
	t.visit(2*i+1, level-1, x, y, f)
	t.visit(2*i+2, level-1, x+right, y+down, f)
}

// halfStep returns the position of the second half of a block.
//
// Parameters:
//   - level: the size of the block.
func halfStep(level int) (right, down int) {
	step := 1 << (level>>1 + 1)
	if level&1 != 0 {
		return 0, step
	}
	return step, 0
}

// compress finds the vectors for the values of a macroblock.
//
// Parameters:
//   - t: gets the vectors.
//   - values: the values.
//   - lambda: the weight of one bit.
//   - isIntra: the macroblock has no prediction.
func (v *vectorTables) compress(t *tree, values *residual, lambda int, isIntra bool) {
	const limit = 64 // A block with a smaller score stays complete. The limit becomes smaller for the parts.
	c := compressor{vectorTables: v, tree: t, values: values, lambda: lambda, lowest: -256}
	if isIntra {
		c.lowest = 0
	}
	t.score = c.divide(0, levels-1, 0, 0, limit)
}

// compressor has the parameters of [vectorTables.compress].
type compressor struct {
	*vectorTables
	tree   *tree
	values *residual
	lambda int
	lowest int // The smallest mean value.

	block  [1 << (bookLevels + 2)]int16 // The values of a block during the search.
	scores [bookSize]int32
}

// divide finds the best description of a block, and returns its score.
//
// Parameters: refer to [tree.visit].
//   - limit: the function does not divide a block with a smaller score.
func (c *compressor) divide(i, level, x, y, limit int) int {
	score := c.describe(i, level, x, y)
	if score <= limit || level == 0 {
		return score
	}
	right, down := halfStep(level)
	divided := c.divide(2*i+1, level-1, x, y, limit>>1) + c.divide(2*i+2, level-1, x+right, y+down, limit>>1) + c.lambda
	if divided < score {
		c.tree.nodes[i].isDivided = true
		return divided
	}
	return score
}

// describe finds the best number of stages for a complete block, and returns its score.
//
// Parameters: refer to [tree.visit].
func (c *compressor) describe(i, level, x, y int) int {
	width, height := vectorSize(level)
	n, shift := node{}, level+3 // The size of the block is 1<<shift.
	var sum, squares int32
	for row := range height {
		values := c.values[(y+row)*macroblockSize+x:][:width]
		for _, v := range values {
			sum += int32(v)
			squares += int32(v) * int32(v)
		}
		if level < bookLevels {
			copy(c.block[row*width:], values)
		}
	}
	if i == 0 {
		c.tree.squares = int(squares)
	}
	half := int32(1) << (shift - 1)
	best, mean := int(squares)-int(int64(sum)*int64(sum)>>shift), int(sum+half)>>shift
	if level < bookLevels {
		best, mean = c.search(&n, &c.vectors[level], c.block[:width*height], sum, squares, best, mean)
	}
	switch mean { // The first decoders exchanged these numbers.
	case -128:
		mean = -127
	case 128:
		mean = 127
	}
	n.mean = int16(mean)
	c.tree.nodes[i] = n
	return best
}

// search finds a vector for each stage, and the best number of stages. It returns the best score and the mean value for it.
//
// Parameters:
//   - n: gets the vectors.
//   - book: the codebook.
//   - block: the values. The function changes them.
//   - sum, squares: the sum of the values, and the sum of their squares.
//   - best, mean: the score and the mean value without a stage.
func (c *compressor) search(n *node, book *searchBook, block []int16, sum, squares int32, best, mean int) (int, int) {
	size := int32(len(block))
	for i := range book.stages {
		stage := &book.stages[i]
		measure.Best(&c.scores, stage, block, sum, squares, book.shift)
		entry := 0
		for j, score := range c.scores {
			if score < c.scores[entry] {
				entry = j
			}
		}
		lowest := c.scores[entry]
		for j, v := range book.vector(i, entry) {
			block[j] -= v
		}
		sum -= stage.sums[entry]
		squares = lowest + sum*sum>>book.shift
		n.entries[i] = uint8(entry)
		stageMean := min(max(int(sum+size/2)>>book.shift, c.lowest), math.MaxUint8)
		const entryBits = 4
		bits := 1 + entryBits*(i+1) + book.stageCodes[i+2].Length + c.meanCodes[stageMean-c.lowest].Length
		if score := int(lowest) + c.lambda*bits; score < best {
			best, mean, n.stages = score, stageMean, int8(i+1)
		}
	}
	return best, mean
}

// write writes the vectors of a macroblock.
//
// Parameters:
//   - w: the output.
//   - t: the vectors.
func (v *vectorTables) write(w *bitio.Writer, t *tree) {
	lowest := math.MaxUint8 + 1 - len(v.meanCodes)
	exists := [len(t.nodes)]bool{true}
	for level, i := levels-1, 0; level >= 0; level-- {
		for range 1 << (levels - 1 - level) {
			n := &t.nodes[i]
			i++
			if !exists[i-1] {
				continue
			}
			if level > 0 {
				w.Flag(n.isDivided)
			}
			if n.isDivided {
				exists[2*i-1], exists[2*i] = true, true
				continue
			}
			for _, code := range [2]bitio.Code{v.stageCodes[level][n.stages+1], v.meanCodes[int(n.mean)-lowest]} {
				w.Bits(code.Length, code.Bits)
			}
			for _, entry := range n.entries[:n.stages] {
				w.Bits(4, uint32(entry))
			}
		}
	}
}

// draw adds the vectors to the prediction, or makes pixels without a prediction.
//
// Parameters:
//   - dst: the pixels of the macroblock.
//   - stride: the distance between two rows.
//   - t: the vectors.
//   - isIntra: there is no prediction.
func (v *vectorTables) draw(dst []byte, stride int, t *tree, isIntra bool) {
	t.visit(0, levels-1, 0, 0, func(i, level, x, y int) {
		var storage residual
		n := &t.nodes[i]
		width, height := vectorSize(level)
		values := storage[:width*height]
		for i := range values {
			values[i] = n.mean
		}
		for stage, entry := range n.entries[:n.stages] {
			for i, value := range v.vectors[level].vector(stage, int(entry)) {
				values[i] += value
			}
		}
		if at := y*stride + x; isIntra {
			store(dst[at:], stride, values, width)
		} else {
			add(dst[at:], stride, values, width)
		}
	})
}

// searchBook is a codebook in the format for the search.
type searchBook struct {
	values     []int16
	stages     [mostStages]searchStage
	shift      int // The size of a vector is 1<<shift.
	stageCodes []bitio.Code
}

// searchStage has the vectors of a stage.
type searchStage struct {
	pairs         []pairs         // The values. The list has one item for two positions in the vectors.
	sums, squares [bookSize]int32 // The sum of the values of each vector, and the sum of their squares.
}

// pairs has two values of each vector in a stage. This sequence permits the calculation of all vectors at the same time.
type pairs [2 * bookSize]int16

// vector returns the values of a vector.
//
// Parameters:
//   - stage, entry: the number of the stage and the number of the vector in the stage.
func (b *searchBook) vector(stage, entry int) []int16 {
	return b.values[(stage*bookSize+entry)<<b.shift:][:1<<b.shift]
}

// newSearchBook converts a codebook.
//
// Parameters:
//   - data: the codebook.
//   - codes: the codes for the number of stages plus one.
func newSearchBook(data []byte, codes []bitio.Code) searchBook {
	b := searchBook{values: make([]int16, len(data)), stageCodes: codes}
	size := len(data) / (mostStages * bookSize)
	for 1<<b.shift < size {
		b.shift++
	}
	for i := range b.stages {
		stage := &b.stages[i]
		stage.pairs = make([]pairs, size/2)
		for j, v := range data[i*bookSize*size:][:bookSize*size] {
			value, entry, at := int32(int8(v)), j/size, j%size
			b.values[i*bookSize*size+j] = int16(value)
			stage.pairs[at/2][2*entry+at%2] = int16(value)
			stage.sums[entry] += value
			stage.squares[entry] += value * value
		}
	}
	return b
}

// measure calculates the score of each vector in a stage without the number of bits. This operation uses most of the time of the encoder.
var measure = kernel.New(measurePlain)

// measurePlain is the portable version of [measure]. A score is the sum of the squared errors after the change of the mean value.
//
// Parameters:
//   - scores: gets the scores.
//   - stage: the vectors.
//   - block: the values. Their number is 8, 16, 32 or 64.
//   - sum, squares: the sum of the values, and the sum of their squares.
//   - shift: the number of values is 1<<shift.
func measurePlain(scores *[bookSize]int32, stage *searchStage, block []int16, sum, squares int32, shift int) {
	var products [bookSize]int32
	for i := range len(block) / 2 {
		a, b, p := int32(block[2*i]), int32(block[2*i+1]), &stage.pairs[i]
		for j := range products {
			products[j] += a*int32(p[2*j]) + b*int32(p[2*j+1])
		}
	}
	for i, product := range products {
		rest := sum - stage.sums[i]
		scores[i] = squares + stage.squares[i] - 2*product - rest*rest>>shift
	}
}
