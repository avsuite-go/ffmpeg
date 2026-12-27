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
	"sync"
	"syscall/js"

	"github.com/avsuite-go/ffmpeg/avutil"
)

// These are the uses of a buffer in WebGPU.
const (
	usageMapRead = 1 << 0
	usageCopySrc = 1 << 2
	usageCopyDst = 1 << 3
	usageStorage = 1 << 7
)

// graphics is the connection to the graphics card through WebGPU.
type graphics struct {
	device, queue js.Value
	layout        js.Value // The buffers that all kernels have, in the order of the bindings.
	limit         int      // The largest size of a buffer in bytes.
	software      bool     // The computer has no graphics card, and the processor does the work.
}

// connectGraphics connects to the graphics card. All filters use the same connection.
var connectGraphics = sync.OnceValues(func() (*graphics, error) {
	gpu := js.Global().Get("navigator").Get("gpu")
	if !gpu.Truthy() {
		return nil, fmt.Errorf("this browser has no WebGPU: %w", avutil.ErrUnsupported)
	}
	adapter, err := await(func() js.Value {
		return gpu.Call("requestAdapter", map[string]any{"powerPreference": "high-performance"})
	})
	if err != nil || !adapter.Truthy() {
		return nil, fmt.Errorf("the browser gives no access to a graphics card: %w", avutil.ErrUnsupported)
	}
	// The usual limits are too small for large pictures with 10 bits.
	limits := map[string]any{}
	limit := adapter.Get("limits").Get("maxStorageBufferBindingSize").Int()
	for _, name := range []string{"maxStorageBufferBindingSize", "maxBufferSize"} {
		value := adapter.Get("limits").Get(name)
		limits[name] = value
		limit = min(limit, value.Int())
	}
	device, err := await(func() js.Value { return adapter.Call("requestDevice", map[string]any{"requiredLimits": limits}) })
	if err != nil {
		return nil, fmt.Errorf("the graphics card is not available: %w", err)
	}
	g := &graphics{device: device, queue: device.Get("queue"), limit: limit, software: adapter.Get("info").Get("isFallbackAdapter").Truthy()}
	entries := []any{}
	for i, kind := range []string{"read-only-storage", "storage", "storage", "read-only-storage", "read-only-storage"} {
		entries = append(entries, map[string]any{"binding": i, "visibility": 4, "buffer": map[string]any{"type": kind}}) // 4 is for a compute shader.
	}
	g.layout = device.Call("createBindGroupLayout", map[string]any{"entries": entries})
	return g, nil
})

// newBuffer allocates memory in the graphics card.
//
// Parameters:
//   - size: the number of bytes. It is a multiple of 4.
//   - usage: the uses of the buffer.
func (g *graphics) newBuffer(size, usage int) (buffer js.Value, err error) {
	if size > g.limit {
		return js.Undefined(), fmt.Errorf("the picture is too large for the graphics card: %w", avutil.ErrUnsupported)
	}
	err = guard(func() { buffer = g.device.Call("createBuffer", map[string]any{"size": size, "usage": usage}) })
	return buffer, err
}

// newTable copies values to a new buffer.
//
// Parameters:
//   - values: the values.
func newTable[T int32 | float32](g *graphics, values []T) (js.Value, error) {
	data := avutil.Bytes(values)
	buffer, err := g.newBuffer(len(data), usageStorage|usageCopyDst)
	if err == nil {
		err = guard(func() { g.queue.Call("writeBuffer", buffer, 0, toBytes(data)) })
	}
	return buffer, err
}

// newPipeline compiles a function of a program for the graphics card.
//
// Parameters:
//   - module: the program.
//   - function: the name of the function.
func (g *graphics) newPipeline(module js.Value, function string) (js.Value, error) {
	return await(func() js.Value {
		return g.device.Call("createComputePipelineAsync", map[string]any{
			"layout":  g.device.Call("createPipelineLayout", map[string]any{"bindGroupLayouts": []any{g.layout}}),
			"compute": map[string]any{"module": module, "entryPoint": function},
		})
	})
}

// newGroup connects buffers with the bindings.
//
// Parameters:
//   - buffers: the buffers, in the order of the bindings.
func (g *graphics) newGroup(buffers ...js.Value) js.Value {
	entries := []any{}
	for i, b := range buffers {
		entries = append(entries, map[string]any{"binding": i, "resource": map[string]any{"buffer": b}})
	}
	return g.device.Call("createBindGroup", map[string]any{"layout": g.layout, "entries": entries})
}
