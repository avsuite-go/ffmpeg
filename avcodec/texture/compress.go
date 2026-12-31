// Compression of texture blocks
// Copyright (C) 2015 Vittorio Giovara
// Based on public domain code by Fabian Giesen, Sean Barrett and Yann Collet.
//
// This file is part of ffmpeg-go.
//
// Permission is hereby granted, free of charge, to any person obtaining a
// copy of this software and associated documentation files (the "Software"),
// to deal in the Software without restriction, including without limitation
// the rights to use, copy, modify, merge, publish, distribute, sublicense,
// and/or sell copies of the Software, and to permit persons to whom the
// Software is furnished to do so, subject to the following conditions:
// The above copyright notice and this permission notice shall be included
// in all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.

// Ported to Go from libavcodec/texturedspenc.c in FFmpeg 9.1.

package texture

import (
	"encoding/binary"
	"math"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// Pixels has the pixels of a block, from left to right and from top to bottom. Each pixel has the four bytes red, green, blue and alpha.
type Pixels [4 * Size * Size]byte

// Load reads a block from a frame with the pixel format RGBA. The pixels that are not in the frame become zero.
//
// Parameters:
//   - f: the frame.
//   - x, y: the position of the block in pixels.
//   - isFlipped: the lowest row of the frame is the first one.
func (p *Pixels) Load(f *avutil.Frame, x, y int, isFlipped bool) {
	const rowSize = 4 * Size
	at, step := y*f.Linesize[0], f.Linesize[0]
	if isFlipped {
		at, step = (f.Height-1-y)*step, -step
	}
	if x+Size <= f.Width && y+Size <= f.Height {
		for i := range Size {
			*(*[rowSize]byte)(p[i*rowSize:]) = [rowSize]byte(f.Data[0][at+i*step+4*x:])
		}
		return
	}
	*p = Pixels{}
	for i := range min(Size, f.Height-y) {
		copy(p[i*rowSize:][:rowSize], f.Data[0][at+i*step:][:4*f.Width][min(4*x, 4*f.Width):])
	}
}

// AppendDXT1 compresses the colors of a block to 8 bytes, and adds them to a list.
//
// Parameters:
//   - dst: the list.
func (p *Pixels) AppendDXT1(dst []byte) []byte {
	first, second, indexes := p.compress()
	if first < second {
		first, second = second, first
		indexes ^= 0x55555555
	}
	dst = binary.LittleEndian.AppendUint16(dst, first)
	dst = binary.LittleEndian.AppendUint16(dst, second)
	return binary.LittleEndian.AppendUint32(dst, indexes)
}

// AppendDXT5 compresses a block with alpha to 16 bytes, and adds them to a list. The parameter is the same as for [Pixels.AppendDXT1].
func (p *Pixels) AppendDXT5(dst []byte) []byte {
	low, high, indexes := p[3], p[3], uint64(0)
	for i := 7; i < len(p); i += 4 {
		low, high = min(low, p[i]), max(high, p[i])
	}
	if size := int(high) - int(low); size > 0 {
		// This bias gives the best indexes. Refer to fgiesen.wordpress.com/2009/12/15/dxt5-alpha-block-index-determination.
		bias := size/2 + 2
		if size < 8 {
			bias = size - 1
		}
		for i := 3; i < len(p); i += 4 {
			// The step is 0 for the smallest value and 7 for the largest value. These two values have the indexes 1 and 0.
			step := ((int(p[i])-int(low))*7 + bias) / size
			index := -step & 7
			if index < 2 {
				index ^= 1
			}
			indexes |= uint64(index) << (i / 4 * 3)
		}
	}
	return p.AppendDXT1(binary.LittleEndian.AppendUint64(dst, indexes<<16|uint64(low)<<8|uint64(high)))
}

// color returns the values of a pixel.
//
// Parameters:
//   - i: the index of the pixel.
func (p *Pixels) color(i int) [3]int32 {
	v := p[4*i:][:3]
	return [3]int32{int32(v[0]), int32(v[1]), int32(v[2])}
}

// compress finds two colors for the block. It returns them and the index of each pixel.
func (p *Pixels) compress() (first, second uint16, indexes uint32) {
	const allBetween = 0xAAAAAAAA // Each pixel has the first color between the two colors.
	if p.isPlain() {
		first, second = matchColor(p.color(0))
		return first, second, allBetween
	}
	first, second = p.findExtremes()
	indexes = p.match(first, second)
	oldFirst, oldSecond := first, second
	if first, second = p.refine(indexes); first != oldFirst || second != oldSecond {
		indexes = p.match(first, second)
	}
	return first, second, indexes
}

// isPlain tells if all pixels are equal.
func (p *Pixels) isPlain() bool {
	pair, different := binary.LittleEndian.Uint64(p[:]), uint64(0)
	for i := 8; i < len(p); i += 8 {
		different |= binary.LittleEndian.Uint64(p[i:]) ^ pair
	}
	return different == 0 && uint32(pair) == uint32(pair>>32)
}

// matchColor returns two colors. The first color between them is almost equal to the given color.
//
// Parameters:
//   - color: the given color.
func matchColor(color [3]int32) (first, second uint16) {
	r, g, b := fiveBitPairs[color[0]], sixBitPairs[color[1]], fiveBitPairs[color[2]]
	return uint16(r[0])<<11 | uint16(g[0])<<5 | uint16(b[0]), uint16(r[1])<<11 | uint16(g[1])<<5 | uint16(b[1])
}

// dot returns the dot product of two vectors.
//
// Parameters:
//   - a, b: the vectors.
func dot(a, b [3]int32) int32 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

// expand returns the values of a color with 16 bits. It repeats the high bits of a value in the low bits.
//
// Parameters:
//   - c: the color.
func expand(c uint16) [3]int32 {
	r, g, b := int32(c>>11), int32(c>>5&63), int32(c&31)
	return [3]int32{r<<3 | r>>2, g<<2 | g>>4, b<<3 | b>>2}
}

// match returns the index of the nearest color for each pixel. The first pixel has the lowest bits.
//
// The four colors are on a line. The function projects each pixel onto this line, and compares it with the points between two colors.
// The result is almost as good as that of the exact distances.
//
// Parameters:
//   - first, second: the two colors.
func (p *Pixels) match(first, second uint16) (indexes uint32) {
	if first == second {
		return 0
	}
	a, b := expand(first), expand(second)
	var direction, nearA, nearB [3]int32
	for i := range direction {
		direction[i] = a[i] - b[i]
		nearA[i], nearB[i] = (2*a[i]+b[i])/3, (2*b[i]+a[i])/3
	}
	stopA, stopB, stopNearA, stopNearB := dot(a, direction), dot(b, direction), dot(nearA, direction), dot(nearB, direction)
	limitB, half, limitA := (stopB+stopNearB)>>1, (stopNearB+stopNearA)>>1, (stopNearA+stopA)>>1
	for i := range Size * Size {
		v, index := dot(p.color(i), direction), uint32(0)
		if v < half {
			if index = 3; v < limitB {
				index = 1
			}
		} else if v < limitA {
			index = 2
		}
		indexes |= index << (2 * i)
	}
	return indexes
}

// findExtremes finds the direction in which the colors are most different, and returns the two colors at the ends.
func (p *Pixels) findExtremes() (first, second uint16) {
	const steps, precision, smallest = 4, 512, 4
	low := p.color(0)
	high, sum := low, low
	for i := range Size * Size {
		for j, v := range p.color(i) {
			low[j], high[j] = min(low[j], v), max(high[j], v)
			sum[j] += v
		}
	}
	var covariance [6]int32
	for i := range Size * Size {
		v := p.color(i)
		for j := range v {
			v[j] -= (sum[j] + 8) >> 4
		}
		covariance[0] += v[0] * v[0]
		covariance[1] += v[0] * v[1]
		covariance[2] += v[0] * v[2]
		covariance[3] += v[1] * v[1]
		covariance[4] += v[1] * v[2]
		covariance[5] += v[2] * v[2]
	}
	var c [6]float32
	for i, v := range covariance {
		c[i] = float32(v) / 255
	}
	// The multiplications with the matrix turn the vector to the main axis.
	r, g, b := float32(high[0]-low[0]), float32(high[1]-low[1]), float32(high[2]-low[2])
	for range steps {
		r, g, b = float32(r*c[0])+float32(g*c[1])+float32(b*c[2]),
			float32(r*c[1])+float32(g*c[3])+float32(b*c[4]),
			float32(r*c[2])+float32(g*c[4])+float32(b*c[5])
	}
	axis := [3]int32{299, 587, 114} // This is the direction of the brightness, for a block with almost no differences.
	if size := max(math.Abs(float64(r)), math.Abs(float64(g)), math.Abs(float64(b))); size >= smallest {
		scale := precision / size
		axis = [3]int32{int32(float64(r) * scale), int32(float64(g) * scale), int32(float64(b) * scale)}
	}
	lowest, highest, at := int32(math.MaxInt32), int32(math.MinInt32), [2]int{}
	for i := range Size * Size {
		v := dot(p.color(i), axis)
		if v < lowest {
			lowest, at[1] = v, i
		}
		if v > highest {
			highest, at[0] = v, i
		}
	}
	return reduce(p.color(at[0])), reduce(p.color(at[1]))
}

// reduce returns a color with 16 bits.
//
// Parameters:
//   - c: the values.
func reduce(c [3]int32) uint16 {
	scale := func(v, largest int32) uint16 {
		v = v*largest + 128
		return uint16((v + v>>8) >> 8)
	}
	return scale(c[0], 31)<<11 | scale(c[1], 63)<<5 | scale(c[2], 31)
}

// refine calculates better colors for the indexes. They have the smallest sum of the squared errors.
//
// Parameters:
//   - indexes: the indexes.
func (p *Pixels) refine(indexes uint32) (first, second uint16) {
	if (indexes ^ indexes<<2) < 4 { // All indexes are equal. Thus the system of equations has no solution.
		sum := [3]int32{8, 8, 8}
		for i := range Size * Size {
			for j, v := range p.color(i) {
				sum[j] += v
			}
		}
		return matchColor([3]int32{sum[0] >> 4, sum[1] >> 4, sum[2] >> 4})
	}
	// The weight of a color is its number of thirds in the interpolated color.
	weights := [4]int32{3, 0, 2, 1}
	var weighted, rest [3]int32
	xx, xy, yy := int32(0), int32(0), int32(0)
	for i := range Size * Size {
		w := weights[indexes>>(2*i)&3]
		xx, xy, yy = xx+w*w, xy+w*(3-w), yy+(3-w)*(3-w)
		for j, v := range p.color(i) {
			weighted[j] += w * v
			rest[j] += (3 - w) * v
		}
	}
	const scale float32 = 3 * 31.0 / 255
	five := scale / float32(xx*yy-xy*xy)
	six := five * 63 / 31
	factors, largest, shifts := [3]float32{five, six, five}, [3]int32{31, 63, 31}, [3]int{11, 5, 0}
	for i, factor := range factors {
		round := func(v int32) uint16 {
			return uint16(min(max(int32(float32(float32(v)*factor)+0.5), 0), largest[i])) << shifts[i]
		}
		first |= round(weighted[i]*yy - rest[i]*xy)
		second |= round(rest[i]*xx - weighted[i]*xy)
	}
	return first, second
}

// fiveBitPairs has for each value the two colors with 5 bits between which the first interpolated color has this value.
var fiveBitPairs = [256][2]uint8{
	{0, 0}, {0, 0}, {0, 1}, {0, 1}, {1, 0}, {1, 0}, {1, 0}, {1, 1}, {1, 1}, {2, 0}, {2, 0}, {0, 4}, {2, 1}, {2, 1}, {2, 1},
	{3, 0}, {3, 0}, {3, 0}, {3, 1}, {1, 5}, {3, 2}, {3, 2}, {4, 0}, {4, 0}, {4, 1}, {4, 1}, {4, 2}, {4, 2}, {4, 2}, {3, 5},
	{5, 1}, {5, 1}, {5, 2}, {4, 4}, {5, 3}, {5, 3}, {5, 3}, {6, 2}, {6, 2}, {6, 2}, {6, 3}, {5, 5}, {6, 4}, {6, 4}, {4, 8},
	{7, 3}, {7, 3}, {7, 3}, {7, 4}, {7, 4}, {7, 4}, {7, 5}, {5, 9}, {7, 6}, {7, 6}, {8, 4}, {8, 4}, {8, 5}, {8, 5}, {8, 6},
	{8, 6}, {8, 6}, {7, 9}, {9, 5}, {9, 5}, {9, 6}, {8, 8}, {9, 7}, {9, 7}, {9, 7}, {10, 6}, {10, 6}, {10, 6}, {10, 7}, {9, 9},
	{10, 8}, {10, 8}, {8, 12}, {11, 7}, {11, 7}, {11, 7}, {11, 8}, {11, 8}, {11, 8}, {11, 9}, {9, 13}, {11, 10}, {11, 10},
	{12, 8}, {12, 8}, {12, 9}, {12, 9}, {12, 10}, {12, 10}, {12, 10}, {11, 13}, {13, 9}, {13, 9}, {13, 10}, {12, 12}, {13, 11},
	{13, 11}, {13, 11}, {14, 10}, {14, 10}, {14, 10}, {14, 11}, {13, 13}, {14, 12}, {14, 12}, {12, 16}, {15, 11}, {15, 11},
	{15, 11}, {15, 12}, {15, 12}, {15, 12}, {15, 13}, {13, 17}, {15, 14}, {15, 14}, {16, 12}, {16, 12}, {16, 13}, {16, 13},
	{16, 14}, {16, 14}, {16, 14}, {15, 17}, {17, 13}, {17, 13}, {17, 14}, {16, 16}, {17, 15}, {17, 15}, {17, 15}, {18, 14},
	{18, 14}, {18, 14}, {18, 15}, {17, 17}, {18, 16}, {18, 16}, {16, 20}, {19, 15}, {19, 15}, {19, 15}, {19, 16}, {19, 16},
	{19, 16}, {19, 17}, {17, 21}, {19, 18}, {19, 18}, {20, 16}, {20, 16}, {20, 17}, {20, 17}, {20, 18}, {20, 18}, {20, 18},
	{19, 21}, {21, 17}, {21, 17}, {21, 18}, {20, 20}, {21, 19}, {21, 19}, {21, 19}, {22, 18}, {22, 18}, {22, 18}, {22, 19},
	{21, 21}, {22, 20}, {22, 20}, {20, 24}, {23, 19}, {23, 19}, {23, 19}, {23, 20}, {23, 20}, {23, 20}, {23, 21}, {21, 25},
	{23, 22}, {23, 22}, {24, 20}, {24, 20}, {24, 21}, {24, 21}, {24, 22}, {24, 22}, {24, 22}, {23, 25}, {25, 21}, {25, 21},
	{25, 22}, {24, 24}, {25, 23}, {25, 23}, {25, 23}, {26, 22}, {26, 22}, {26, 22}, {26, 23}, {25, 25}, {26, 24}, {26, 24},
	{24, 28}, {27, 23}, {27, 23}, {27, 23}, {27, 24}, {27, 24}, {27, 24}, {27, 25}, {25, 29}, {27, 26}, {27, 26}, {28, 24},
	{28, 24}, {28, 25}, {28, 25}, {28, 26}, {28, 26}, {28, 26}, {27, 29}, {29, 25}, {29, 25}, {29, 26}, {28, 28}, {29, 27},
	{29, 27}, {29, 27}, {30, 26}, {30, 26}, {30, 26}, {30, 27}, {29, 29}, {30, 28}, {30, 28}, {30, 28}, {31, 27}, {31, 27},
	{31, 27}, {31, 28}, {31, 28}, {31, 28}, {31, 29}, {31, 29}, {31, 30}, {31, 30}, {31, 30}, {31, 31}, {31, 31},
}

// sixBitPairs is [fiveBitPairs] for colors with 6 bits.
var sixBitPairs = [256][2]uint8{
	{0, 0}, {0, 1}, {1, 0}, {1, 0}, {1, 1}, {2, 0}, {2, 1}, {3, 0}, {3, 0}, {3, 1}, {4, 0}, {4, 0}, {4, 1}, {5, 0}, {5, 1},
	{6, 0}, {6, 0}, {6, 1}, {7, 0}, {7, 0}, {7, 1}, {8, 0}, {8, 1}, {8, 1}, {8, 2}, {9, 1}, {9, 2}, {9, 2}, {9, 3}, {10, 2},
	{10, 3}, {10, 3}, {10, 4}, {11, 3}, {11, 4}, {11, 4}, {11, 5}, {12, 4}, {12, 5}, {12, 5}, {12, 6}, {13, 5}, {13, 6},
	{8, 16}, {13, 7}, {14, 6}, {14, 7}, {9, 17}, {14, 8}, {15, 7}, {15, 8}, {11, 16}, {15, 9}, {15, 10}, {16, 8}, {16, 9},
	{16, 10}, {15, 13}, {17, 9}, {17, 10}, {17, 11}, {15, 16}, {18, 10}, {18, 11}, {18, 12}, {16, 16}, {19, 11}, {19, 12},
	{19, 13}, {17, 17}, {20, 12}, {20, 13}, {20, 14}, {19, 16}, {21, 13}, {21, 14}, {21, 15}, {20, 17}, {22, 14}, {22, 15},
	{25, 10}, {22, 16}, {23, 15}, {23, 16}, {26, 11}, {23, 17}, {24, 16}, {24, 17}, {27, 12}, {24, 18}, {25, 17}, {25, 18},
	{28, 13}, {25, 19}, {26, 18}, {26, 19}, {29, 14}, {26, 20}, {27, 19}, {27, 20}, {30, 15}, {27, 21}, {28, 20}, {28, 21},
	{28, 21}, {28, 22}, {29, 21}, {29, 22}, {24, 32}, {29, 23}, {30, 22}, {30, 23}, {25, 33}, {30, 24}, {31, 23}, {31, 24},
	{27, 32}, {31, 25}, {31, 26}, {32, 24}, {32, 25}, {32, 26}, {31, 29}, {33, 25}, {33, 26}, {33, 27}, {31, 32}, {34, 26},
	{34, 27}, {34, 28}, {32, 32}, {35, 27}, {35, 28}, {35, 29}, {33, 33}, {36, 28}, {36, 29}, {36, 30}, {35, 32}, {37, 29},
	{37, 30}, {37, 31}, {36, 33}, {38, 30}, {38, 31}, {41, 26}, {38, 32}, {39, 31}, {39, 32}, {42, 27}, {39, 33}, {40, 32},
	{40, 33}, {43, 28}, {40, 34}, {41, 33}, {41, 34}, {44, 29}, {41, 35}, {42, 34}, {42, 35}, {45, 30}, {42, 36}, {43, 35},
	{43, 36}, {46, 31}, {43, 37}, {44, 36}, {44, 37}, {44, 37}, {44, 38}, {45, 37}, {45, 38}, {40, 48}, {45, 39}, {46, 38},
	{46, 39}, {41, 49}, {46, 40}, {47, 39}, {47, 40}, {43, 48}, {47, 41}, {47, 42}, {48, 40}, {48, 41}, {48, 42}, {47, 45},
	{49, 41}, {49, 42}, {49, 43}, {47, 48}, {50, 42}, {50, 43}, {50, 44}, {48, 48}, {51, 43}, {51, 44}, {51, 45}, {49, 49},
	{52, 44}, {52, 45}, {52, 46}, {51, 48}, {53, 45}, {53, 46}, {53, 47}, {52, 49}, {54, 46}, {54, 47}, {57, 42}, {54, 48},
	{55, 47}, {55, 48}, {58, 43}, {55, 49}, {56, 48}, {56, 49}, {59, 44}, {56, 50}, {57, 49}, {57, 50}, {60, 45}, {57, 51},
	{58, 50}, {58, 51}, {61, 46}, {58, 52}, {59, 51}, {59, 52}, {62, 47}, {59, 53}, {60, 52}, {60, 53}, {60, 53}, {60, 54},
	{61, 53}, {61, 54}, {61, 54}, {61, 55}, {62, 54}, {62, 55}, {62, 55}, {62, 56}, {63, 55}, {63, 56}, {63, 56}, {63, 57},
	{63, 58}, {63, 59}, {63, 59}, {63, 60}, {63, 61}, {63, 62}, {63, 62}, {63, 63},
}
