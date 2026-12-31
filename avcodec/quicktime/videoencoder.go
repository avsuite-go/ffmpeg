// QuickTime Video (RPZA) encoder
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

// Ported to Go from libavcodec/rpzaenc.c in FFmpeg 9.1.

package quicktime

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avcodec"
	"github.com/avsuite-go/ffmpeg/avcodec/picture"
	"github.com/avsuite-go/ffmpeg/avutil"
)

func init() {
	picture.RegisterEncoder(avcodec.Descriptor{Name: "rpza", LongName: "QuickTime video (RPZA)", Options: []string{
		"skip_frame_thresh", "start_one_color_thresh", "continue_one_color_thresh", "sixteen_color_thresh",
	}}, picture.Formats(avutil.PixelFormatRGB555LE), openVideoCoder)
}

// videoBlock is a block with 15-bit colors.
type videoBlock = smallBlock[uint16]

// videoCoder makes QuickTime Video packets.
type videoCoder struct {
	// Each threshold is a difference between two values of 5 bits. A larger threshold makes smaller packets with larger errors.
	skipThreshold     int32 // A block changes if a difference is not smaller.
	startThreshold    int32 // This is for the first block of an instruction with one color.
	continueThreshold int32 // This is for the other blocks of such an instruction.
	fourThreshold     int32 // A block with a larger error has 16 colors.

	columns  int
	blocks   []videoBlock
	previous []videoBlock // For each block, the pixels of the last picture in which it is in the packet.
	hasFirst bool
	data     []byte
}

// openVideoCoder makes an encoder. The parameters are the same as for the function in [picture.RegisterEncoder].
func openVideoCoder(frames *avcodec.Parameters, options *avutil.Options) (picture.Encoding, error) {
	const largest = 24
	at := newCursor(frames.Width, frames.Height)
	c := &videoCoder{
		skipThreshold:     int32(options.Int("skip_frame_thresh", 1, 0, largest)),
		startThreshold:    int32(options.Int("start_one_color_thresh", 1, 0, largest)),
		continueThreshold: int32(options.Int("continue_one_color_thresh", 0, 0, largest)),
		fourThreshold:     int32(options.Int("sixteen_color_thresh", 1, 0, largest)),
		columns:           (frames.Width + picture.BlockSize - 1) / picture.BlockSize,
		blocks:            make([]videoBlock, at.left), previous: make([]videoBlock, at.left),
	}
	return picture.Encoding{Parameters: *frames, Threads: 1, New: func() picture.Coder { return c }}, options.Err()
}

// EncodePicture implements [picture.Coder].
func (c *videoCoder) EncodePicture(f *avutil.Frame, out *picture.Output) error {
	const signature = 0xE1
	at := newCursor(f.Width, f.Height)
	at.stride = f.Linesize[0] / 2
	pixels := avutil.View[uint16](f.Data[0])
	for i := range c.blocks {
		c.blocks[i].load(pixels, &at, f.Height)
		at.skip(1)
	}
	out.Dependent = c.hasFirst
	c.data = append(out.Data, make([]byte, 4)...)
	for i := 0; i < len(c.blocks); {
		if c.hasFirst {
			if n := c.countSkips(i); n > 0 {
				c.data = append(c.data, skipBlocks|byte(n-1))
				i += n
				continue
			}
		}
		i += c.addBlocks(i)
	}
	c.hasFirst = true
	out.Data = c.data
	binary.BigEndian.PutUint32(out.Data, uint32(len(out.Data)))
	out.Data[0] = signature
	return nil
}

// limit returns the index after the last block that one instruction can have. An instruction has blocks of only one row.
//
// Parameters:
//   - first: the index of the first block.
func (c *videoCoder) limit(first int) int {
	const most = 32
	return min(first+most, (first/c.columns+1)*c.columns)
}

// countSkips returns the number of blocks that do not change.
//
// Parameters:
//   - first: the index of the first block.
func (c *videoCoder) countSkips(first int) (count int) {
	for i := first; i < c.limit(first); i++ {
		if c.blocks[i].changes(&c.previous[i], c.skipThreshold) {
			break
		}
		count++
	}
	return count
}

// changes tells if a pixel of a block is different from the same pixel in the other block.
//
// Parameters:
//   - other: the other block.
//   - threshold: the smallest difference of a value that has an effect.
func (b *smallBlock[T]) changes(other *smallBlock[T], threshold int32) bool {
	for i, v := range b.pixels {
		if !b.contains(i) || v == other.pixels[i] && threshold > 0 {
			continue
		}
		x, y := split(uint16(v)), split(uint16(other.pixels[i]))
		for j := range x {
			if d := x[j] - y[j]; max(d, -d) >= threshold {
				return true
			}
		}
	}
	return false
}

// rgb is a color with values for blue, green and red.
type rgb [3]int32

// split returns the values of a 15-bit color.
//
// Parameters:
//   - color: the color.
func split(color uint16) rgb {
	const mask = 0x1F
	return rgb{int32(color & mask), int32(color >> 5 & mask), int32(color >> 10 & mask)}
}

// join returns the 15-bit color.
func (c rgb) join() uint16 { return uint16(c[0] | c[1]<<5 | c[2]<<10) }

// each calls a function for the color of each pixel of the block that is in the picture.
//
// Parameters:
//   - b: the block.
//   - visit: the function.
func each(b *videoBlock, visit func(color rgb)) {
	for i, v := range b.pixels {
		if b.contains(i) {
			visit(split(v))
		}
	}
}

// colorRange has the smallest and the largest values, and the sum of the values, of some blocks.
type colorRange struct {
	low, high, sum rgb
	count          int32 // The number of pixels.
}

// add adds a block.
//
// Parameters:
//   - b: the block.
func (r *colorRange) add(b *videoBlock) {
	if r.count == 0 {
		r.low = rgb{math.MaxInt32, math.MaxInt32, math.MaxInt32}
	}
	each(b, func(color rgb) {
		r.count++
		for i, v := range color {
			r.low[i], r.high[i] = min(r.low[i], v), max(r.high[i], v)
			r.sum[i] += v
		}
	})
}

// mean returns the mean color. The result isNear is false if a pixel has a larger difference from it than the threshold.
//
// Parameters:
//   - threshold: the threshold.
func (r *colorRange) mean(threshold int32) (color rgb, isNear bool) {
	isNear = true
	for i := range color {
		color[i] = r.sum[i] / r.count
		isNear = isNear && r.high[i]-color[i] <= threshold && color[i]-r.low[i] <= threshold
	}
	return color, isNear
}

// addBlocks writes one instruction, and returns the number of its blocks.
//
// Parameters:
//   - first: the index of the first block.
func (c *videoCoder) addBlocks(first int) (count int) {
	b := &c.blocks[first]
	c.previous[first] = *b
	var colors colorRange
	colors.add(b)
	color, isNear := colors.mean(c.startThreshold)
	if !isNear {
		c.addColors(b, &colors)
		return 1
	}
	count = 1
	for i := first + 1; i < c.limit(first); i++ {
		all := colors
		all.add(&c.blocks[i])
		next, isNear := all.mean(c.continueThreshold)
		if !isNear {
			break
		}
		c.previous[i] = c.blocks[i]
		colors, color = all, next
		count++
	}
	c.data = binary.BigEndian.AppendUint16(append(c.data, fillBlocks|byte(count-1)), color.join())
	return count
}

// addColors writes a block with 4 or 16 colors.
//
// Parameters:
//   - b: the block.
//   - colors: the range of its colors.
func (c *videoCoder) addColors(b *videoBlock, colors *colorRange) {
	const highBit = 0x8000
	low, high, worst := findLine(b, colors)
	if worst > c.fourThreshold {
		for _, v := range b.pixels {
			c.data = binary.BigEndian.AppendUint16(c.data, v&^highBit)
		}
		return
	}
	palette := [4]rgb{low, low, high, high}
	for i := range low {
		step := (high[i] - low[i] + 1) / 3
		palette[1][i] += step
		palette[2][i] -= step
	}
	indexes, index := uint32(0), uint32(0)
	for i, v := range b.pixels {
		if b.contains(i) {
			index = nearestColor(split(v), &palette)
		} else if i/picture.BlockSize >= b.height {
			index = 0
		}
		indexes = indexes<<2 | index
	}
	c.data = binary.BigEndian.AppendUint16(c.data, high.join())
	c.data = binary.BigEndian.AppendUint16(c.data, low.join()|highBit)
	c.data = binary.BigEndian.AppendUint32(c.data, indexes)
}

// nearestColor returns the index of the color of a palette that is nearest to a color.
//
// Parameters:
//   - color: the color.
//   - palette: the palette.
func nearestColor(color rgb, palette *[4]rgb) (index uint32) {
	best := int32(math.MaxInt32)
	for i, candidate := range palette {
		sum := int32(0)
		for j, v := range candidate {
			sum += (color[j] - v) * (color[j] - v)
		}
		if sum < best {
			best, index = sum, uint32(i)
		}
	}
	return index
}

// findLine finds two colors for a block. The other colors of the block are near the line between them. The result also has the
// largest error, which is not exact.
//
// Parameters:
//   - b: the block.
//   - colors: the range of its colors.
func findLine(b *videoBlock, colors *colorRange) (low, high rgb, worst int32) {
	const blue, green, red, largest = 0, 1, 2, 31
	var size rgb
	for i := range size {
		size[i] = colors.high[i] - colors.low[i]
	}
	// The other values are functions of the value with the largest range.
	main := blue
	if size[red] > size[green] && size[red] > size[blue] {
		main = red
	} else if size[green] > size[blue] && size[green] >= size[red] {
		main = green
	}
	x1, x2 := colors.low[main], colors.high[main]
	for i := range low {
		if i == main {
			low[i], high[i] = x1, x2
			continue
		}
		slope, start, ok := fitLine(b, colors, main, i)
		if !ok {
			low[i] = split(b.pixels[0])[i]
			high[i] = low[i]
			continue
		}
		y1, y2 := max(1+x1*slope+start, 0), min(max(1+x2*slope+start, 0), math.MaxUint8)
		worst = max(worst, measureLine(b, main, i, [2]int32{x1, x2}, [2]int32{y1, y2}))
		low[i], high[i] = min(y1, largest), min(y2, largest)
	}
	return low, high, worst
}

// fitLine calculates one value of a color as a function of a different value. The result ok is false if there is no such function.
//
// Parameters:
//   - b: the block.
//   - colors: the range of its colors.
//   - x, y: the indexes of the two values.
func fitLine(b *videoBlock, colors *colorRange, x, y int) (slope, start int32, ok bool) {
	squares, products := int32(0), int32(0)
	each(b, func(color rgb) {
		squares += color[x] * color[x]
		products += color[x] * color[y]
	})
	divisor := colors.count*squares - colors.sum[x]*colors.sum[x]
	if colors.count < 2 || divisor == 0 {
		return 0, 0, false
	}
	slope = (colors.sum[x]*colors.sum[y] - products) / divisor
	return slope, (colors.sum[y] - slope*colors.sum[x]) / colors.count, true
}

// measureLine returns the approximate largest error of a function from [fitLine].
//
// Parameters:
//   - b: the block.
//   - x, y: the indexes of the two values.
//   - xs, ys: the values at the two ends of the line.
func measureLine(b *videoBlock, x, y int, xs, ys [2]int32) (worst int32) {
	each(b, func(color rgb) {
		step := min((color[x]-xs[0])*3/(xs[1]-xs[0])+1, 3)
		if d := ys[0] + (ys[1]-ys[0])*step/3 + 1 - color[y]; max(d, -d) > worst {
			worst = max(d, -d)
		}
		if d := xs[0] + (xs[1]-xs[0])*step/3 + 1 - color[x]; max(d, -d) > worst {
			worst += max(d, -d)
		}
	})
	return worst
}
