// MLP encoder
// Copyright (c) 2008 Ramiro Polla
// Copyright (c) 2016-2019 Jai Luthra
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

// Ported to Go from libavcodec/mlpenc.c in FFmpeg 9.1.

package mlp

import "math"

// These are the limits of the offset of a residual.
const (
	leastOffset = -1 << 14
	mostOffset  = 1<<14 - 1
)

// codebookCount is the number of methods to write a residual. The first one has no variable-length codes.
const codebookCount = 4

// codeLengths has the number of bits for each code of residualCodeLists.
var codeLengths = func() (lengths [codebookCount - 1][18]uint8) {
	for i, list := range residualCodeLists {
		for symbol, code := range list {
			lengths[i][symbol] = uint8(code.Length)
		}
	}
	return lengths
}()

// coding is a method to write the residual of a block.
type coding struct {
	codebook int
	offset   int32
	low      int    // The number of bits after the code.
	bits     uint32 // The size of the residual.

	least, most int32 // The method is the same for all offsets between these limits.
}

// blockResidual is the residual of a block with the properties that are necessary to select a coding.
type blockResidual struct {
	values    []int32
	low, high int32 // The smallest and the largest value.
	mean      int32
}

// newBlockResidual calculates the properties of a block.
//
// Parameters:
//   - values: the residual.
func newBlockResidual(values []int32) blockResidual {
	b := blockResidual{values: values, low: math.MaxInt32, high: math.MinInt32}
	sum := int32(0)
	for _, v := range values {
		b.low, b.high = min(b.low, v), max(b.high, v)
		sum += v
	}
	b.mean = sum / int32(len(values))
	return b
}

// plain returns the coding without variable-length codes and without an offset.
func (b *blockResidual) plain() coding {
	low := max(signedBits(b.low), signedBits(b.high)) - 1
	if low > 0 {
		low++
	}
	return coding{low: low, bits: uint32(low * len(b.values))}
}

// plainWithOffset returns the coding without variable-length codes and with the best offset.
func (b *blockResidual) plainWithOffset() coding {
	low, high := b.low, b.high
	// Increase the range if this is necessary to have a possible offset in its center.
	if low < leastOffset {
		high = max(high, 2*leastOffset-low+1)
	}
	if high > mostOffset {
		low = min(low, 2*mostOffset-high-1)
	}
	size := max(signedBits(low), signedBits(high))
	return coding{offset: low + (high-low)/2 + 1, low: size, bits: uint32(size * len(b.values))}
}

// measure returns the coding with a codebook and an offset.
//
// Parameters:
//   - codebook: the codebook, from 1.
//   - offset: the offset.
//   - findLimits: calculate the fields least and most.
func (b *blockResidual) measure(codebook int, offset int32, findLimits bool) coding {
	// The codes have these smallest and largest values. The last codebook has one more bit of precision.
	limits := [codebookCount][2]int32{{}, {-9, 8}, {-8, 7}, {-15, 14}}[codebook]
	c := coding{codebook: codebook, offset: offset}
	low, high := b.low-offset, b.high-offset
	for low < limits[0] || high > limits[1] {
		c.low++
		low >>= 1
		high >>= 1
	}
	unit, base := int32(1)<<c.low, offset
	if codebook == codebookCount-1 {
		base -= unit
		c.low++
	}
	if findLimits {
		least, most := int32(math.MaxInt32), int32(math.MaxInt32)
		for _, v := range b.values {
			rest := (v - base) & (unit - 1)
			least, most = min(least, rest), min(most, unit-rest-1)
		}
		c.least, c.most = max(offset-least, leastOffset), min(offset+most, mostOffset)
	}
	center := int32(10 - codebook) // The symbol for zero.
	lengths, total, shift := &codeLengths[codebook-1], uint32(0), c.low&31
	for _, v := range b.values {
		total += uint32(lengths[(v-base)>>shift+center])
	}
	c.bits = total + uint32(c.low*len(b.values))
	return c
}

// search returns the best coding with a codebook. It starts at the mean value and tries offsets in the two directions.
//
// Parameters:
//   - codebook: the codebook, from 1.
//   - patience: the number of worse offsets after which the search stops.
func (b *blockResidual) search(codebook, patience int) coding {
	best := b.measure(codebook, min(max(b.mean, leastOffset), mostOffset), true)
	start := best
	for _, up := range []bool{false, true} {
		next := func(c *coding) int32 {
			if up {
				return c.most + 1
			}
			return c.least - 1
		}
		last, worse := uint32(math.MaxUint32), 0
		for offset := next(&start); offset >= max(b.low, leastOffset) && offset <= min(b.high, mostOffset); {
			c := b.measure(codebook, offset, true)
			if c.bits < last {
				if worse = 0; c.bits < best.bits {
					best = c
				}
			} else if worse++; worse >= patience {
				break
			}
			last, offset = c.bits, next(&c)
		}
	}
	return best
}

// selectCodings selects the coding for each block of a group.
//
// Parameters:
//   - e: the encoder.
func (c *encoderChannel) selectCodings(e *encoder) {
	blocks := e.count + 1
	for i := range blocks {
		start, end := e.block(i)
		b, choices := newBlockResidual(c.residual[start:end]), &c.choices[i]
		// The mean value of a block with a prediction is almost zero, thus only the first block needs an offset.
		if i == 0 {
			choices[0] = b.plainWithOffset()
			for codebook := 1; codebook < codebookCount; codebook++ {
				choices[codebook] = b.search(codebook, e.codebookSearch)
			}
			continue
		}
		choices[0] = b.plain()
		for codebook := 1; codebook < codebookCount; codebook++ {
			choices[codebook] = b.measure(codebook, 0, false)
		}
	}
	selectPath(c.choices[:blocks], c.codings[:blocks])
}

// selectPath finds the codings that have the smallest total size. A change of the codebook or of the number of low bits uses more
// bits, thus the best coding of a block is not always the smallest one.
//
// Parameters:
//   - choices: the possible codings of each block.
//   - result: the function writes the selected codings here.
func selectPath(choices [][codebookCount]coding, result []coding) {
	const changeBits = 21 // The estimated size of new parameters.
	var (
		before [mostInterval + 1][codebookCount]uint8 // The best codebook of the block before, for each codebook.
		totals [codebookCount]uint32
		last   [codebookCount]coding // The codings of the block before.
		best   int                   // The best codebook of the block before.
	)
	for i := range choices {
		total, next := totals, 0
		for codebook := range choices[i] {
			c := &choices[i][codebook]
			least, from := uint32(math.MaxUint32), best
			// First keep the parameters. Then try the best codings up to the block before.
			if last[codebook].low == c.low {
				least, from = totals[codebook]+c.bits, codebook
				if i == 0 && codebook != 0 {
					least, from = least+changeBits, 0 // A header at the start of the group selects no codebook.
				}
			}
			size := totals[best] + c.bits
			if codebook != best || last[best].low != c.low {
				size += changeBits
			}
			if size < least {
				least, from = size, best
			}
			total[codebook], before[i][codebook] = least, uint8(from)
			if least < total[next] {
				next = codebook
			}
		}
		totals, last, best = total, choices[i], next
	}
	for i := len(choices) - 1; i >= 0; i-- {
		result[i] = choices[i][best]
		best = int(before[i][best])
	}
}
