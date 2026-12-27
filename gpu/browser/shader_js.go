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
package browser

import (
	"fmt"
	"strings"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/swscale"
)

// picture is the position of the pixels in a buffer.
type picture struct {
	format        avutil.PixelFormat
	width, height int
	offsets       []int // The position of each plane in bytes. It is a multiple of 4, as are the strides.
	strides       []int
	size          int // The number of bytes.
}

// newPicture calculates the positions.
//
// Parameters:
//   - format: the pixel format.
//   - width, height: the size.
func newPicture(format avutil.PixelFormat, width, height int) (*picture, error) {
	rows, err := avutil.ImageLinesizes(format, width)
	if err != nil {
		return nil, err
	}
	p := &picture{format: format, width: width, height: height}
	for i := range format.Descriptor().Planes() {
		stride := (rows[i] + 3) &^ 3
		p.offsets, p.strides = append(p.offsets, p.size), append(p.strides, stride)
		p.size += stride * format.Descriptor().PlaneHeight(i, height)
	}
	return p, nil
}

// component returns the size of a component in samples.
//
// Parameters:
//   - c: the index of the component.
func (p *picture) component(c int) (width, height int) {
	d := p.format.Descriptor()
	if c == 1 || c == 2 {
		return -(-p.width >> d.ChromaShiftX), -(-p.height >> d.ChromaShiftY)
	}
	return p.width, p.height
}

// resampling describes a change of the size, the format and the colors.
type resampling struct {
	src, dst *picture
	filters  [4]swscale.PlaneFilter // One for each component.
	colors   colorChange
}

// size is the size of a grid of values.
type size struct{ width, height int }

// include makes the size large enough for a different size.
//
// Parameters:
//   - width, height: the other size.
func (s *size) include(width, height int) {
	s.width, s.height = max(s.width, width), max(s.height, height)
}

// shader is a program for the graphics card and its data.
//
// The function "across" filters the rows and writes numbers to a buffer in the middle. There is one function "down0", "down1" and so on for
// each plane. It filters the columns and writes 4 bytes of the plane in each call.
type shader struct {
	source    string
	middle    int  // The number of values in the buffer in the middle.
	across    size // The number of calls of the first function.
	down      []size
	weights   []float32
	positions []int32
}

// add adds the weights of one filter to the tables. It returns the start of the weights and of the positions.
//
// Parameters:
//   - f: the filter.
func (s *shader) add(f *swscale.Filter) (weights, positions int) {
	weights, positions = len(s.weights), len(s.positions)
	s.weights, s.positions = append(s.weights, f.Weights...), append(s.positions, f.Positions...)
	return weights, positions
}

// shaderStart has the parts of a program that do not change.
const shaderStart = `
@group(0) @binding(0) var<storage, read> input: array<u32>;
@group(0) @binding(1) var<storage, read_write> middle: array<f32>;
@group(0) @binding(2) var<storage, read_write> output: array<u32>;
@group(0) @binding(3) var<storage, read> weights: array<f32>;
@group(0) @binding(4) var<storage, read> positions: array<i32>;

fn stored(byte: i32, mask: u32) -> f32 {
	return f32((input[byte >> 2] >> u32((byte & 3) * 8)) & mask);
}

fn rounded(v: f32, limit: f32) -> u32 {
	return u32(clamp(v + 0.5, 0, limit));
}
`

// newShader writes the program for a change.
//
// Parameters:
//   - r: the change.
func newShader(r *resampling) *shader {
	s := &shader{}
	var b, first strings.Builder
	b.WriteString(shaderStart)
	for c, component := range r.src.format.Descriptor().Component[:r.src.format.Descriptor().Components] {
		width, height := r.src.component(c)
		fmt.Fprintf(&b, "fn raw%d(x: i32, y: i32) -> f32 {\n\treturn stored(%d + clamp(y, 0, %d) * %d + clamp(x, 0, %d) * %d, %d);\n}\n", c,
			r.src.offsets[component.Plane]+component.Offset, height-1, r.src.strides[component.Plane], width-1, component.Step, limitOf(component))
	}
	for c := range r.dst.format.Descriptor().Components {
		filter := &r.filters[c]
		width, _ := r.dst.component(c)
		// The number of rows does not change in the first step.
		_, rows := r.src.component(c)
		s.across.include(width, rows)
		weights, positions := s.add(&filter.Horizontal)
		fmt.Fprintf(&b, `fn across%[1]d(x: i32, y: i32) -> f32 {
	let first = positions[%[2]d + x];
	var sum = 0.0;
	for (var i = 0; i < %[3]d; i++) {
		let at = first + i;
		sum += weights[%[4]d + x * %[3]d + i] * %[5]s;
	}
	return sum;
}
`, c, positions, filter.Horizontal.Size, weights, r.colors.load(c, "raw%d(at, y)"))
		fmt.Fprintf(&first, "\tif (x < %d && y < %d) {\n\t\tmiddle[%d + y * %d + x] = across%d(x, y);\n\t}\n", width, rows, s.middle, width, c)
		weights, positions = s.add(&filter.Vertical)
		fmt.Fprintf(&b, `fn down%[1]d(column: i32, y: i32) -> f32 {
	let x = min(column, %[6]d);
	let first = positions[%[2]d + y];
	var sum = 0.0;
	for (var i = 0; i < %[3]d; i++) {
		sum += weights[%[4]d + y * %[3]d + i] * middle[%[5]d + clamp(first + i, 0, %[7]d) * %[8]d + x];
	}
	return sum;
}
`, c, positions, filter.Vertical.Size, weights, s.middle, width-1, rows-1, width)
		s.middle += width * rows
	}
	b.WriteString(shaderFunction("across", first.String()))
	for plane := range r.dst.offsets {
		b.WriteString(shaderFunction(fmt.Sprintf("plane%d", plane), s.store(r, plane)))
	}
	s.source = b.String()
	return s
}

// groupSize is the number of calls that the graphics card does together in each direction.
const groupSize = 8

// shaderFunction writes a function that the graphics card can start.
//
// Parameters:
//   - name: the name.
//   - body: the statements. They can use the position x and y of the call.
func shaderFunction(name, body string) string {
	return fmt.Sprintf(`@compute @workgroup_size(%[1]d, %[1]d) fn %[2]s(@builtin(global_invocation_id) id: vec3u) {
	let x = i32(id.x);
	let y = i32(id.y);
%[3]s}
`, groupSize, name, body)
}

// limitOf returns the largest value of a component.
//
// Parameters:
//   - c: the component.
func limitOf(c avutil.PixelComponent) int { return 1<<c.Depth - 1 }

// store returns the statements that write 4 bytes of a plane.
//
// Parameters:
//   - r: the change.
//   - plane: the index of the plane.
func (s *shader) store(r *resampling, plane int) string {
	d := r.dst.format.Descriptor()
	var components []int // The components in the plane.
	pixel, rows, filled := 0, 0, uint32(0)
	for c, component := range d.Component[:d.Components] {
		if component.Plane == plane {
			components = append(components, c)
			pixel = component.Step
			_, rows = r.dst.component(c)
		}
	}
	pixels := 4 / pixel // One write has more than one pixel if the pixels are small.
	var b strings.Builder
	fmt.Fprintf(&b, "\tif (x >= %d || y >= %d) {\n\t\treturn;\n\t}\n\tvar word = 0u;\n", r.dst.strides[plane]/4, rows)
	for i := range pixels {
		at := fmt.Sprintf("x * %d + %d", pixels, i)
		for _, c := range r.colors.needed(components) {
			fmt.Fprintf(&b, "\tlet v%d_%d = down%d(%s, y);\n", c, i, c, at)
		}
		for _, c := range components {
			shift := 8 * (i*pixel + d.Component[c].Offset)
			filled |= uint32(limitOf(d.Component[c])) << shift
			fmt.Fprintf(&b, "\tword |= rounded(%s, %d) << %d;\n", r.colors.store(c, fmt.Sprintf("v%%d_%d", i)), limitOf(d.Component[c]), shift)
		}
	}
	if d.Component[0].Depth == 8 && ^filled != 0 {
		fmt.Fprintf(&b, "\tword |= %du;\n", ^filled) // The byte without a use has the largest value.
	}
	fmt.Fprintf(&b, "\toutput[%d + y * %d + x] = word;\n", r.dst.offsets[plane]/4, r.dst.strides[plane]/4)
	s.down = append(s.down, size{r.dst.strides[plane] / 4, rows})
	return b.String()
}
