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
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// kernel does one change of frames with the graphics card. It copies the pixels of each VideoFrame to the memory of the graphics card and
// back. Thus the output has the same quality as that of the filters in Go, and it can have all formats.
type kernel struct {
	graphics  *graphics
	src, dst  *picture
	steps     []step
	middle    int // The size of the buffer in the middle in bytes.
	tables    [2]js.Value
	buffers   []*buffers // The buffers without a use.
	copies    []*buffers // All buffers.
	layout    []any      // The positions of the planes of the input for a browser.
	outLayout []any
}

// step is a function of the program and the number of its calls.
type step struct {
	pipeline js.Value
	calls    size
}

// buffers has the memory for one frame.
type buffers struct {
	memory         js.Value // The pixels of the input in the memory of the browser.
	input, middle  js.Value
	output, result js.Value // The program can read only the result.
	group          js.Value
}

// newKernel compiles the program for a change.
//
// Parameters:
//   - g: the connection to the graphics card.
//   - r: the change.
func newKernel(g *graphics, r *resampling) (k *kernel, err error) {
	s := newShader(r)
	k = &kernel{graphics: g, src: r.src, dst: r.dst, middle: 4 * s.middle, layout: r.src.layout(), outLayout: r.dst.layout()}
	defer func() {
		if err != nil {
			k.close()
		}
	}()
	module := g.device.Call("createShaderModule", map[string]any{"code": s.source})
	add := func(name string, calls size) error {
		pipeline, err := g.newPipeline(module, name)
		k.steps = append(k.steps, step{pipeline, calls})
		return err
	}
	if err := add("across", s.across); err != nil {
		return k, err
	}
	for i, calls := range s.down {
		if err := add("plane"+string(rune('0'+i)), calls); err != nil {
			return k, err
		}
	}
	if k.tables[0], err = newTable(g, s.weights); err != nil {
		return k, err
	}
	k.tables[1], err = newTable(g, s.positions)
	return k, err
}

// layout returns the positions of the planes for a browser.
func (p *picture) layout() (layout []any) {
	for i, offset := range p.offsets {
		layout = append(layout, map[string]any{"offset": offset, "stride": p.strides[i]})
	}
	return layout
}

// take returns the memory for one frame.
func (k *kernel) take() (b *buffers, err error) {
	if last := len(k.buffers) - 1; last >= 0 {
		b = k.buffers[last]
		k.buffers = k.buffers[:last]
		return b, nil
	}
	b = &buffers{memory: js.Global().Get("Uint8Array").New(k.src.size)}
	k.copies = append(k.copies, b)
	for _, part := range []struct {
		buffer      *js.Value
		size, usage int
	}{
		{&b.input, k.src.size, usageStorage | usageCopyDst}, {&b.middle, k.middle, usageStorage},
		{&b.output, k.dst.size, usageStorage | usageCopySrc}, {&b.result, k.dst.size, usageMapRead | usageCopyDst},
	} {
		if *part.buffer, err = k.graphics.newBuffer(part.size, part.usage); err != nil {
			return nil, err
		}
	}
	b.group = k.graphics.newGroup(b.input, b.middle, b.output, k.tables[0], k.tables[1])
	return b, nil
}

// run changes one frame. It blocks only its goroutine, thus the program can start the next frame before the end.
//
// Parameters:
//   - src: the VideoFrame.
//   - dst: the frame with the format, the size and the colors of the output.
func (k *kernel) run(src js.Value, dst *avutil.Frame) (result js.Value, err error) {
	b, err := k.take()
	if err != nil {
		return result, err
	}
	defer func() { k.buffers = append(k.buffers, b) }()
	if _, err := await(func() js.Value { return src.Call("copyTo", b.memory, map[string]any{"layout": k.layout}) }); err != nil {
		return result, err
	}
	properties, err := frameProperties(dst, int64(src.Get("timestamp").Float()))
	if err != nil {
		return result, err
	}
	properties["layout"] = k.outLayout
	if _, err = await(func() js.Value { return k.submit(b) }); err != nil {
		return result, err
	}
	defer b.result.Call("unmap")
	err = guard(func() { result = js.Global().Get("VideoFrame").New(b.result.Call("getMappedRange"), properties) })
	return result, err
}

// submit gives the work for one frame to the graphics card. The result is a promise for the time when the program can read the pixels.
//
// Parameters:
//   - b: the memory with the input.
func (k *kernel) submit(b *buffers) js.Value {
	queue := k.graphics.queue
	queue.Call("writeBuffer", b.input, 0, b.memory)
	encoder := k.graphics.device.Call("createCommandEncoder")
	pass := encoder.Call("beginComputePass")
	pass.Call("setBindGroup", 0, b.group)
	groups := func(calls int) int { return (calls + groupSize - 1) / groupSize }
	for _, s := range k.steps {
		pass.Call("setPipeline", s.pipeline)
		pass.Call("dispatchWorkgroups", groups(s.calls.width), groups(s.calls.height))
	}
	pass.Call("end")
	encoder.Call("copyBufferToBuffer", b.output, 0, b.result, 0, k.dst.size)
	queue.Call("submit", []any{encoder.Call("finish")})
	return b.result.Call("mapAsync", 1) // 1 is for a program that reads.
}

// close releases the memory in the graphics card. No frame is in work.
func (k *kernel) close() {
	if k == nil {
		return
	}
	list := k.tables[:]
	for _, b := range k.copies {
		list = append(list, b.input, b.middle, b.output, b.result)
	}
	for _, buffer := range list {
		if buffer.Truthy() {
			buffer.Call("destroy")
		}
	}
	k.copies, k.buffers = nil, nil
}
