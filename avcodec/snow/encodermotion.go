// Motion of the Snow encoder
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

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/mpegenc"
	"github.com/avsuite-go/ffmpeg/avcodec/rangecoder"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/kernels/ffmpeg/blocks"
)

// trial has the data of a block for one method. The encoder uses the method with the best result.
type trial struct {
	r      rangecoder.Encoder
	motion motionStates
}

// start makes a trial for the subsequent block.
//
// Parameters:
//   - c: the encoder.
func (t *trial) start(c *coder) {
	t.r.Fork(&c.r)
	t.motion = c.motion
}

// writeMotion writes the motion data of a picture. Pictures without references have none.
//
// Parameters:
//   - f: the picture of the user, or nil if the encoder knows the motion.
func (c *coder) writeMotion(f *avutil.Frame) {
	if c.isKey {
		still := middle
		still.isIntra = true
		for i := range c.blocks {
			c.blocks[i] = still
		}
		return
	}
	if c.refiner != nil && f != nil {
		c.refiner.findMotion(f)
		f = nil
	}
	c.eachBlock(func(x, y int) {
		if f != nil {
			c.searchBlock(f, 0, x, y)
		} else {
			c.writeBlock(0, x, y)
		}
	})
}

// eachBlock calls a function for each large block.
//
// Parameters:
//   - do: gets the position in blocks.
func (c *coder) eachBlock(do func(x, y int)) {
	for y := range c.rows >> c.depth {
		for x := range c.columns >> c.depth {
			do(x, y)
		}
	}
}

// squareRoot returns the square root without the fraction.
//
// Parameters:
//   - v: the number.
func squareRoot(v int) int { return int(math.Sqrt(float64(v))) }

// meanColor returns the mean value of the pixels of a block and the sum of the squared differences from it.
//
// Parameters:
//   - p: the plane.
//   - x, y: the position. The block can be out of the plane.
//   - size: the number of columns and rows.
func (c *coder) meanColor(p *blocks.Plane, x, y, size int) (mean, variance int) {
	pix, stride := p.Block(x, y, size, size, c.edges[:], lineSize)
	sum, squares := 0, 0
	for y := range size {
		for _, v := range pix[y*stride:][:size] {
			sum += int(v)
			squares += int(v) * int(v)
		}
	}
	count := size * size
	mean = (sum + count/2) / count
	return mean, squares - 2*mean*sum + mean*mean*count
}

// searchBlock finds the motion of a block, and writes its data. It returns the sum of the errors and of the cost of the data.
//
// Parameters:
//   - f: the picture of the user.
//   - level, x, y: refer to [decoder.readBlock].
func (c *coder) searchBlock(f *avutil.Frame, level, x, y int) int {
	n, start := c.findNeighbors(level, x, y), c.r.Len()
	inter, best := c.tryInter(&n, level, x, y)
	intra, bestIntra := c.tryIntra(f, &n, level, x, y)
	if level == 0 {
		// Find out if the picture is very different from the last one.
		changed, own := best>>8, bestIntra>>8
		if changed <= 64 || changed < own {
			c.sceneChange += squareRoot(changed) - squareRoot(own)
		} else {
			c.sceneChange += c.search.Quantizer()
		}
	}
	if level != c.depth {
		c.r.Bit(c.motion.splitState(&n), false)
		score := c.search.Weight() / avcodec.LambdaScale
		for i := range 4 {
			score += c.searchBlock(f, level+1, 2*x+i&1, 2*y+i>>1)
		}
		if score < best && score < bestIntra {
			return score
		}
	}
	used, b := &c.trials[level][0], inter
	if bestIntra < best {
		used, b, best = &c.trials[level][1], intra, bestIntra
	}
	c.r.Join(start, &used.r)
	c.motion = used.motion
	c.setBlock(&n, b)
	return best
}

// tryInter finds the best vector of a block and writes it to a [trial].
//
// Parameters:
//   - n: the neighbors.
//   - level, x, y: refer to [decoder.readBlock].
func (c *coder) tryInter(n *around, level, x, y int) (b block, score int) {
	vector := func(b *block) mpegenc.Vector { return mpegenc.Vector{X: int(b.x), Y: int(b.y)} }
	last, right := &c.blocks[n.at], &middle
	if (x+1)<<n.unused < c.columns {
		right = &c.blocks[n.at+1]
	}
	around := mpegenc.Neighbors{
		Left: vector(n.left), Top: vector(n.top), TopRight: vector(n.topRight), Last: vector(last), LastRight: vector(right), IsFirstRow: y == 0,
	}
	size := blockSize >> level
	b, score = block{color: n.left.color, level: uint8(level)}, math.MaxInt32
	for i := range c.referenceCount {
		v, result := c.search.Find(x*size, y*size, size, i, &around)
		result += 2 * logarithm(2*i) * c.search.Penalty()
		if c.refiner != nil {
			c.refiner.found[i][n.at] = finding{int16(v.X), int16(v.Y), result}
		}
		if result < score {
			score, b.reference, b.x, b.y = result, uint8(i), int16(v.X), int16(v.Y)
		}
	}
	t := &c.trials[level][0]
	t.start(c)
	c.writeInter(&t.r, &t.motion, n, &b, level)
	return b, score + c.cost(t)
}

// tryIntra finds the color of a block without a reference and writes it to a [trial].
//
// Parameters:
//   - f: the picture of the user.
//   - n: the neighbors.
//   - level, x, y: refer to [decoder.readBlock].
func (c *coder) tryIntra(f *avutil.Frame, n *around, level, x, y int) (b block, score int) {
	size := blockSize >> level
	b = block{isIntra: true, level: uint8(level)}
	for i := range c.planes[:c.planeCount] {
		shift := 0
		if i > 0 {
			shift = c.chromaShift
		}
		p := planeOf(f, i, &c.planes[i])
		color, variance := c.meanColor(&p, x*size>>shift, y*size>>shift, size>>shift)
		if b.color[i] = uint8(color); i == 0 {
			score = variance
		}
	}
	t := &c.trials[level][1]
	t.start(c)
	c.writeIntra(&t.r, &t.motion, n, &b, level)
	return b, score + c.cost(t)
}

// cost returns the cost of the data in a trial.
//
// Parameters:
//   - t: the trial.
func (c *coder) cost(t *trial) int {
	size := t.r.Bits() - (c.r.Bits() - 8*c.r.Len())
	return c.search.Weight() * size / avcodec.LambdaScale
}

// writeKind writes that a block has no small blocks, and tells if it has a reference.
//
// Parameters:
//   - r: the range encoder.
//   - s: the states.
//   - n: the neighbors.
//   - b: the block.
//   - level: refer to [decoder.readBlock].
func (c *coder) writeKind(r *rangecoder.Encoder, s *motionStates, n *around, b *block, level int) {
	if level != c.depth {
		r.Bit(s.splitState(n), true)
	}
	r.Bit(s.kindState(n), b.isIntra)
}

// writeInter writes the vector of a block.
//
// Parameters: refer to [coder.writeKind].
func (c *coder) writeInter(r *rangecoder.Encoder, s *motionStates, n *around, b *block, level int) {
	c.writeKind(r, s, n, b, level)
	if c.referenceCount > 1 {
		r.Number(s.referenceStates(n), int32(b.reference), false)
	}
	x, y := c.predictVector(b.reference, n)
	r.Number(s.vectorStates(b.reference, n.left.x, n.top.x), int32(b.x)-int32(x), true)
	r.Number(s.vectorStates(b.reference, n.left.y, n.top.y), int32(b.y)-int32(y), true)
}

// writeIntra writes the color of a block. The block gets the vector that its neighbors use for their predictions.
//
// Parameters: refer to [coder.writeKind].
func (c *coder) writeIntra(r *rangecoder.Encoder, s *motionStates, n *around, b *block, level int) {
	c.writeKind(r, s, n, b, level)
	for i := range c.planes[:c.planeCount] {
		r.Number(&s.colors[i], int32(b.color[i])-int32(n.left.color[i]), true)
	}
	b.x, b.y = c.predictVector(0, n)
	b.reference = 0
}

// writeBlock writes the data of a block whose motion is known.
//
// Parameters:
//   - level, x, y: refer to [decoder.readBlock].
func (c *coder) writeBlock(level, x, y int) {
	n := c.findNeighbors(level, x, y)
	if level != c.depth && !c.isUniform(n.at) {
		c.r.Bit(c.motion.splitState(&n), false)
		for i := range 4 {
			c.writeBlock(level+1, 2*x+i&1, 2*y+i>>1)
		}
		return
	}
	b := c.blocks[n.at]
	if b.level, b.isDone = uint8(level), false; b.isIntra {
		c.writeIntra(&c.r, &c.motion, &n, &b, level)
	} else {
		b.color = n.left.color
		c.writeInter(&c.r, &c.motion, &n, &b, level)
	}
	c.setBlock(&n, b)
}

// isUniform tells if four small blocks have the same prediction.
//
// Parameters:
//   - at: the index of the first block.
func (c *coder) isUniform(at int) bool {
	b := &c.blocks[at]
	return b.isEqual(&c.blocks[at+1]) && b.isEqual(&c.blocks[at+c.columns]) && b.isEqual(&c.blocks[at+c.columns+1])
}
