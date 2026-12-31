// Cinepak encoder
// Copyright (c) 2011 Tomas Härdin
// Copyright (c) 2013, 2014 Rl, Aetey Global Technologies AB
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

// Ported to Go from libavcodec/cinepakenc.c in FFmpeg 9.1.

package cinepak

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/internal/elbg"
	"github.com/avsuite-go/ffmpeg/internal/lfg"
)

const (
	blockSize  = 4   // The number of rows and columns in a block.
	entries    = 256 // The largest number of groups in a codebook.
	mostValues = 6   // The number of values in a group: four times the brightness and two color differences.
	mostStrips = 32
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "cinepak", LongName: "Cinepak", Options: []string{
		"max_extra_cb_iterations", "skip_empty_cb", "max_strips", "min_strips", "strip_number_adaptivity", "g", "q", "global_quality",
	}}, picture.Formats(avutil.PixelFormatRGB24, avutil.PixelFormatGRAY8), openCoder)
}

// method is a method to store a block.
type method uint8

const (
	useCoarse   method = iota // The block is one group of the coarse codebook with four times the size.
	useDetailed               // The block has four groups of the detailed codebook.
	useSkip                   // The block does not change.
	methods
	anyMethod // This selects all blocks for a codebook.
)

// layout is the format of the data of a strip.
type layout uint8

const (
	onlyCoarse   layout = iota // All blocks use the coarse codebook.
	twoBooks                   // Each block has a bit that selects one of the codebooks.
	withoutEqual               // This is [twoBooks], and each block also has a bit that shows if the block changes.
	layouts
)

// planes has a picture. The color differences have half of the number of columns and rows. They are empty for gray pictures.
type planes struct {
	data   [3][]byte
	stride [3]int
}

// newPlanes makes an empty picture.
//
// Parameters:
//   - width, height: the size.
//   - hasColors: the picture has color differences.
func newPlanes(width, height int, hasColors bool) planes {
	p := planes{stride: [3]int{width, width / 2, width / 2}}
	p.data[0] = make([]byte, width*height)
	if hasColors {
		p.data[1], p.data[2] = make([]byte, width*height/4), make([]byte, width*height/4)
	}
	return p
}

// from returns the part of the picture that starts at a row.
//
// Parameters:
//   - y: the number of the row.
func (p planes) from(y int) planes {
	for i, stride := range p.stride {
		if i > 0 {
			stride /= 2
		}
		if len(p.data[i]) > 0 {
			p.data[i] = p.data[i][y*stride:]
		}
	}
	return p
}

// group has the values of four pixels in a square.
type group [mostValues]uint8

// book is a codebook of the encoder.
type book struct {
	groups [entries]group
	count  int
}

// block is a block of a strip.
type block struct {
	x, y     int
	method   method
	coarse   uint8
	detailed [4]uint8
	errors   [methods]int32 // The squared error for each method.
	// The error of the coarse codebook depends only on the sums of the pixels for each value, and on the sum of all squares.
	sums    [mostValues]int32
	squares int32
}

// coder makes Cinepak packets. It tries different numbers of strips, sizes of the codebooks, and layouts, and selects the result with
// the smallest sum of the error and the size.
type coder struct {
	width, height int
	values        int // The number of values in a group: 6, or 4 for gray pictures.
	lambda        int64
	keyDistance   int
	count         int // The number of packets after the last key picture.

	extraSteps            int  // The number of times that the encoder improves the codebooks.
	skipsEmpty            bool // The packet does not have the empty codebooks. Old decoders cannot read such a packet.
	leastStrips, mostUsed int  // The limits for the number of strips from the user.
	low, high             int  // The numbers of strips that the encoder tries for the next picture.
	adaptivity            int

	source                   planes // The current picture.
	last, best, scratch      planes // The last picture, the picture for the best packet, and the picture for the packet that is in work.
	blocks                   []block
	coarsePoints             []int32 // The values of the blocks for the coarse codebook.
	detailedPoints           []int32 // The values of the blocks for the detailed codebook.
	training                 []int32 // The values of the blocks that use a codebook.
	search                   *elbg.Codebook
	coarse, detailed         book
	strip, packet, bestStrip []byte
}

// openCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	width, height := frames.Width, frames.Height
	c := &coder{
		width: width, height: height, values: mostValues, lambda: avcodec.ReadLambda(options),
		keyDistance: options.Int("g", 12, math.MinInt32, math.MaxInt32),
		extraSteps:  options.Int("max_extra_cb_iterations", 2, 0, math.MaxInt32), skipsEmpty: options.Bool("skip_empty_cb", false),
		mostUsed: options.Int("max_strips", 3, 1, mostStrips), leastStrips: options.Int("min_strips", 1, 1, mostStrips),
		adaptivity: options.Int("strip_number_adaptivity", 0, 0, mostStrips-1),
	}
	if width%blockSize != 0 || height%blockSize != 0 {
		return picture.Encoding{}, picture.Unsupported("size that is not a multiple of 4")
	}
	if width > math.MaxUint16 || height > math.MaxUint16 {
		return picture.Encoding{}, picture.Unsupported("size larger than 65535")
	}
	if c.leastStrips > c.mostUsed {
		return picture.Encoding{}, picture.Unsupported("min_strips larger than max_strips")
	}
	// Each strip has a minimum of one row of blocks.
	c.mostUsed = min(c.mostUsed, height/blockSize)
	c.leastStrips = min(c.leastStrips, c.mostUsed)
	c.low, c.high = c.leastStrips, c.mostUsed
	hasColors := frames.PixelFormat == avutil.PixelFormatRGB24
	if hasColors {
		c.source = newPlanes(width, height, true)
	} else {
		c.values = 4
	}
	c.last, c.best, c.scratch = newPlanes(width, height, hasColors), newPlanes(width, height, hasColors), newPlanes(width, height, hasColors)
	count := width * height / (blockSize * blockSize)
	c.blocks = make([]block, count)
	c.coarsePoints, c.detailedPoints = make([]int32, count*c.values), make([]int32, 4*count*c.values)
	c.training = make([]int32, 0, len(c.detailedPoints))
	random := lfg.New(1)
	c.search = elbg.New(entries, c.values, &random)
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *coder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	if c.values == mostValues {
		c.convert(f)
	} else {
		c.source.data[0], c.source.stride[0] = f.Data[0], f.Linesize[0]
	}
	isKey, count := c.tryStrips(c.count == 0)
	out.Data = append(out.Data, c.packet...)
	out.Dependent = !isKey
	c.last, c.best = c.best, c.last
	if isKey {
		c.count = 0
	}
	if c.count++; c.count >= c.keyDistance {
		c.count = 0
	}

	// The number of strips changes slowly. Thus the encoder does not try all numbers for each picture.
	if c.adaptivity == 0 {
		if count == c.high {
			c.high = min(count+1, c.mostUsed)
		} else {
			c.high = count
		}
		c.low = max(c.high-1, c.leastStrips)
	} else {
		c.high, c.low = min(count+c.adaptivity, c.mostUsed), max(count-c.adaptivity, c.leastStrips)
	}
	return nil
}

// convert calculates the brightness and the color differences of a frame.
//
// Parameters:
//   - f: the frame.
func (c *coder) convert(f *avutil.Frame) {
	const shift, middle = 23, 128
	luma, stride := c.source.data[0], c.source.stride[0]
	for y := 0; y < c.height; y += 2 {
		for x := 0; x < c.width; x += 2 {
			var sums [3]int32
			for i := range 4 {
				row, column := y+i>>1, x+i&1
				pixel := f.Data[0][row*f.Linesize[0]+3*column:][:3]
				r, g, b := int32(pixel[0]), int32(pixel[1]), int32(pixel[2])
				sums[0], sums[1], sums[2] = sums[0]+r, sums[1]+g, sums[2]+b
				luma[row*stride+column] = byte(min((2396625*r+4793251*g+1198732*b)>>shift, math.MaxUint8))
			}
			r, g, b := sums[0], sums[1], sums[2]
			at := y/2*c.source.stride[1] + x/2
			c.source.data[1][at] = byte(min(max((-299683*r-599156*g+898839*b)>>shift, math.MinInt8), math.MaxInt8) + middle)
			c.source.data[2][at] = byte(min(max((748893*r-599156*g-149737*b)>>shift, math.MinInt8), math.MaxInt8) + middle)
		}
	}
}

// tryStrips compresses the picture with different numbers of strips, and keeps the best packet. It returns the type of the packet and its
// number of strips.
//
// Parameters:
//   - isKey: the picture must not depend on the last one.
func (c *coder) tryStrips(isKey bool) (hasOnlyNew bool, bestCount int) {
	const mostWorse = 4
	bestScore := int64(0)
	for count := c.low; count <= c.high; count++ {
		data := make([]byte, headerSize, headerSize+c.width*c.height/2)
		score, isNew := int64(0), true
		for i, y := 1, 0; y < c.height; i++ {
			next := (i*c.height/count + blockSize - 1) &^ (blockSize - 1)
			partScore, isPartNew := c.findStrip(y, next-y, isKey)
			score += partScore
			isNew = isNew && isPartNew
			data = append(data, c.bestStrip...)
			y = next
		}
		if bestScore == 0 || score < bestScore {
			bestScore, bestCount, hasOnlyNew = score, count, isNew
			c.packet = data
			c.best, c.scratch = c.scratch, c.best
		}
		if count-bestCount > mostWorse {
			break
		}
	}
	c.writeHeaders(hasOnlyNew, bestCount)
	return hasOnlyNew, bestCount
}

// writeHeaders writes the header of the packet and the types of the strips.
//
// Parameters:
//   - isKey: the picture does not depend on the last one.
//   - count: the number of strips.
func (c *coder) writeHeaders(isKey bool, count int) {
	flags, kind := byte(1), byte(0x11)
	if isKey {
		flags, kind = 0, 0x10
	}
	binary.BigEndian.PutUint32(c.packet, uint32(len(c.packet)))
	c.packet[0] = flags
	for i, v := range [3]int{c.width, c.height, count} {
		binary.BigEndian.PutUint16(c.packet[4+2*i:], uint16(v))
	}
	for rest := c.packet[headerSize:]; len(rest) > 0; {
		size := binary.BigEndian.Uint32(rest) & 0xFFFFFF
		rest[0] = kind
		rest = rest[size:]
	}
}

// findStrip compresses a strip with different codebooks and layouts. The best result is in the field bestStrip. The function returns the
// score, and tells if the strip does not depend on the last picture.
//
// Parameters:
//   - y, height: the first row, and the number of rows.
//   - isKey: the strip must not depend on the last picture.
func (c *coder) findStrip(y, height int, isKey bool) (best int64, isNew bool) {
	count := c.width * height / (blockSize * blockSize)
	list, source, last, scratch := c.blocks[:count], c.source.from(y), c.last.from(y), c.scratch.from(y)
	c.load(list, &source)
	if !isKey {
		for i := range list {
			list[i].errors[useSkip] = c.compare(&source, &last, list[i].x, list[i].y)
		}
	}
	kinds := layouts
	if isKey {
		kinds = withoutEqual
	}
	c.bestStrip = c.bestStrip[:0]
	// The detailed codebook is not larger than the coarse one, because its groups need more space.
	hasAllCoarse := false
	for size := 1; size <= entries && !hasAllCoarse; size *= 4 {
		hasAllDetailed := false
		for detailedSize := 0; detailedSize <= size && !hasAllDetailed; {
			for kind := range kinds {
				if kind != onlyCoarse && detailedSize == 0 {
					break
				}
				var score int64
				switch kind {
				case onlyCoarse:
					c.coarse.count = c.train(list, &c.coarse, size, anyMethod)
					hasAllCoarse = hasAllCoarse || c.coarse.count < size
					c.detailed.count = 0
				case twoBooks:
					c.detailed.count = c.train(list, &c.detailed, detailedSize, anyMethod)
					hasAllDetailed = hasAllDetailed || c.detailed.count < detailedSize
				}
				score = c.choose(list, kind)
				if kind != onlyCoarse {
					score = c.improve(list, kind, size, detailedSize)
				}
				if len(c.bestStrip) == 0 || score < best {
					best, isNew = score, kind != withoutEqual
					c.writeStrip(list, kind, height)
					c.draw(list, kind, &scratch, &last)
					c.bestStrip, c.strip = c.strip, c.bestStrip
				}
			}
			if detailedSize == 0 {
				detailedSize = max(size/4, 1)
			} else {
				detailedSize *= 4
			}
		}
	}
	return best, isNew
}

// load reads the blocks of a strip.
//
// Parameters:
//   - list: gets the blocks.
//   - source: the pixels of the strip.
func (c *coder) load(list []block, source *planes) {
	columns := c.width / blockSize
	for i := range list {
		b := &list[i]
		*b = block{x: i % columns * blockSize, y: i / columns * blockSize}
		points := c.detailedPoints[4*i*c.values:][:4*c.values]
		for j := range 4 {
			x, y := b.x+j&1*2, b.y+j&2
			point := points[j*c.values:][:c.values]
			at := y*source.stride[0] + x
			first, second := source.data[0][at:][:2], source.data[0][at+source.stride[0]:][:2]
			point[0], point[1], point[2], point[3] = int32(first[0]), int32(first[1]), int32(second[0]), int32(second[1])
			for k, v := range point {
				if k >= 4 {
					v = int32(source.data[k-3][y/2*source.stride[k-3]+x/2])
					point[k] = v
					b.sums[k] += v
				} else {
					b.sums[j] += v
				}
				b.squares += v * v
			}
		}
		for j := range c.values {
			c.coarsePoints[i*c.values+j] = b.sums[j] >> 2
		}
	}
}

// compare returns the squared error between the blocks of two pictures at the same position.
//
// Parameters:
//   - a, b: the pictures.
//   - x, y: the position.
func (c *coder) compare(a, b *planes, x, y int) (sum int32) {
	size := blockSize
	for i := range c.values - 3 {
		for row := y; row < y+size; row++ {
			p, q := a.data[i][row*a.stride[i]+x:][:size], b.data[i][row*b.stride[i]+x:][:size]
			for j, v := range p {
				d := int32(v) - int32(q[j])
				sum += d * d
			}
		}
		if i == 0 {
			size, x, y = blockSize/2, x/2, y/2
		}
	}
	return sum
}

// train calculates a codebook, and finds the nearest groups for the blocks that use it. It returns the number of groups in the codebook.
//
// Parameters:
//   - list: the blocks.
//   - b: the codebook.
//   - size: the largest number of groups.
//   - user: the method of the blocks that use the codebook, or anyMethod.
func (c *coder) train(list []block, b *book, size int, user method) int {
	points, step := c.coarsePoints, c.values
	if b == &c.detailed {
		points, step = c.detailedPoints, 4*c.values
	}
	training := c.training[:0]
	for i := range list {
		if user == anyMethod || list[i].method == user {
			training = append(training, points[i*step:][:step]...)
		}
	}
	if len(training) == 0 {
		return 0
	}
	size = min(size, len(training)/c.values)
	c.search.Resize(size)
	c.search.Find(training, 1)
	var norms [entries]int32
	for i := range size {
		for j, v := range c.search.Entries[i*c.values:][:c.values] {
			b.groups[i][j] = uint8(v)
			norms[i] += v * v
		}
	}
	nearest := c.search.Nearest
	for i := range list {
		e := &list[i]
		if user != anyMethod && e.method != user {
			continue
		}
		if b == &c.coarse {
			e.coarse = uint8(nearest[0])
			nearest = nearest[1:]
			product := int32(0)
			for j, v := range b.groups[e.coarse] {
				product += int32(v) * e.sums[j]
			}
			e.errors[useCoarse] = e.squares + 4*norms[e.coarse] - 2*product
			continue
		}
		sum := int32(0)
		for j := range e.detailed {
			e.detailed[j] = uint8(nearest[j])
			point := points[i*step+j*c.values:][:c.values]
			for k, v := range point {
				d := v - int32(b.groups[e.detailed[j]][k])
				sum += d * d
			}
		}
		e.errors[useDetailed] = sum
		nearest = nearest[4:]
	}
	return size
}

// score returns the score of a block.
//
// Parameters:
//   - b: the block.
//   - m: the method.
//   - bits: the number of bits.
func (c *coder) score(b *block, m method, bits int64) int64 {
	return c.lambda*bits + avcodec.LambdaScale*int64(b.errors[m])
}

// bitCounts has the number of bits of a block for each layout and method.
var bitCounts = [layouts][methods]int64{{useCoarse: 8}, {useCoarse: 9, useDetailed: 33}, {useCoarse: 10, useDetailed: 34, useSkip: 1}}

// headerScore returns the score of the parts of a strip that do not depend on the blocks.
func (c *coder) headerScore() int64 {
	const chunkHeader = 4
	size := chunkHeader
	for _, count := range [2]int{c.coarse.count, c.detailed.count} {
		if count > 0 {
			size += chunkHeader + count*c.values
		}
	}
	return c.lambda * int64(size) * 8
}

// choose selects the best method for each block, and returns the score of the strip.
//
// Parameters:
//   - list: the blocks.
//   - kind: the layout.
func (c *coder) choose(list []block, kind layout) int64 {
	bits, sum := &bitCounts[kind], c.headerScore()
	for i := range list {
		b := &list[i]
		best := c.score(b, useCoarse, bits[useCoarse])
		b.method = useCoarse
		if kind != onlyCoarse {
			if score := c.score(b, useDetailed, bits[useDetailed]); score < best {
				best, b.method = score, useDetailed
			}
		}
		if kind == withoutEqual {
			if score := c.score(b, useSkip, bits[useSkip]); score <= best {
				best, b.method = score, useSkip
			}
		}
		sum += best
	}
	return sum
}

// improve calculates the codebooks again for only the blocks that use them, and returns the score of the strip. Then some blocks do not
// need a codebook, and the function can do the same work again.
//
// Parameters:
//   - list: the blocks.
//   - kind: the layout.
//   - size, detailedSize: the largest numbers of groups in the codebooks.
func (c *coder) improve(list []block, kind layout, size, detailedSize int) int64 {
	hasLess := [2]bool{true, true}
	for step := 0; ; step++ {
		if hasLess[useCoarse] {
			c.coarse.count = c.train(list, &c.coarse, size, useCoarse)
		}
		if hasLess[useDetailed] {
			c.detailed.count = c.train(list, &c.detailed, detailedSize, useDetailed)
		}
		hasLess = [2]bool{}
		bits, sum := &bitCounts[kind], c.headerScore()
		for i := range list {
			b := &list[i]
			best := c.score(b, b.method, bits[b.method])
			if kind == withoutEqual && b.method != useSkip {
				if score := c.score(b, useSkip, bits[useSkip]); score <= best {
					hasLess[b.method] = true
					best, b.method = score, useSkip
				}
			}
			sum += best
		}
		if hasLess == [2]bool{} || step == c.extraSteps {
			return sum
		}
	}
}

// draw makes the picture that the decoder will have.
//
// Parameters:
//   - list: the blocks.
//   - kind: the layout.
//   - dst: the picture.
//   - last: the last picture.
func (c *coder) draw(list []block, kind layout, dst, last *planes) {
	for i := range list {
		b := &list[i]
		if b.method == useSkip {
			for plane, stride := range dst.stride[:c.values-3] {
				size, x, y := blockSize, b.x, b.y
				if plane > 0 {
					size, x, y = size/2, x/2, y/2
				}
				for row := y; row < y+size; row++ {
					copy(dst.data[plane][row*stride+x:][:size], last.data[plane][row*stride+x:])
				}
			}
			continue
		}
		for j := range 4 {
			x, y := b.x+j&1*2, b.y+j&2
			g := c.detailed.groups[b.detailed[j]]
			if b.method == useCoarse {
				g = c.coarse.groups[b.coarse]
				g[0], g[1], g[2], g[3] = g[j], g[j], g[j], g[j]
			}
			at, stride := y*dst.stride[0]+x, dst.stride[0]
			copy(dst.data[0][at:], g[:2])
			copy(dst.data[0][at+stride:], g[2:4])
			for k := 4; k < c.values; k++ {
				dst.data[k-3][y/2*dst.stride[k-3]+x/2] = g[k]
			}
		}
	}
}
