// Memory of a graphics card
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

package vulkan

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/gpu/vulkan/internal/vk"
)

// pointer returns the address of a structure for the member Next of a different structure.
//
// Parameters:
//   - structure: the structure.
func pointer[T any](structure *T) unsafe.Pointer { return unsafe.Pointer(structure) }

// align increases a number to a multiple.
//
// Parameters:
//   - value: the number.
//   - multiple: the multiple.
func align[T int | vk.DeviceSize](value, multiple T) T {
	return (value + multiple - 1) / multiple * multiple
}

// allocate gets memory.
//
// Parameters:
//   - size: the number of bytes.
//   - types: the types of memory that are permitted. Each bit is one type.
//   - choices: the properties of the memory, with the best choice first.
func (d *Device) allocate(size vk.DeviceSize, types uint32, choices ...vk.MemoryPropertyFlags) (memory vk.DeviceMemory, err error) {
	for _, properties := range choices {
		for i, t := range d.memory.MemoryTypes[:d.memory.MemoryTypeCount] {
			if types&(1<<i) == 0 || t.PropertyFlags&properties != properties {
				continue
			}
			info := &vk.MemoryAllocateInfo{SType: vk.StructureTypeMemoryAllocateInfo, AllocationSize: size, MemoryTypeIndex: uint32(i)}
			if err = vk.Check(fmt.Sprintf("allocation of %d bytes", size), d.AllocateMemory(d.Handle, info, &memory)); err == nil {
				return memory, nil
			}
		}
	}
	if err == nil {
		err = vk.Check("allocation of memory", vk.ErrorOutOfDeviceMemory)
	}
	return 0, err
}

// Buffer is memory that the program and the card can use.
type Buffer struct {
	Handle vk.Buffer
	Data   []byte

	device *Device
	memory vk.DeviceMemory
	last   Point // The end of the last work that uses the memory.
}

// NewBuffer makes a buffer.
//
// Parameters:
//   - size: the number of bytes.
//   - usage: how the card uses the buffer.
//   - read: the program reads the buffer. If it is false, the program only writes to the buffer.
func (d *Device) NewBuffer(size int, usage vk.BufferUsageFlags, read bool) (*Buffer, error) {
	return d.newBuffer(size, usage, read, nil)
}

// newBuffer is the same as [Device.NewBuffer] with more information for the driver.
//
// Parameters:
//   - size, usage, read: the parameters of [Device.NewBuffer].
//   - next: the structure with the information, or nil.
func (d *Device) newBuffer(size int, usage vk.BufferUsageFlags, read bool, next unsafe.Pointer) (*Buffer, error) {
	b := &Buffer{device: d}
	info := &vk.BufferCreateInfo{SType: vk.StructureTypeBufferCreateInfo, Next: next, Size: vk.DeviceSize(size), Usage: usage}
	if err := vk.Check("buffer", d.CreateBuffer(d.Handle, info, &b.Handle)); err != nil {
		return nil, err
	}
	var needs vk.MemoryRequirements
	d.GetBufferMemoryRequirements(d.Handle, b.Handle, &needs)
	const usual = vk.MemoryPropertyHostVisible | vk.MemoryPropertyHostCoherent
	choices := []vk.MemoryPropertyFlags{usual}
	if read {
		choices = []vk.MemoryPropertyFlags{usual | vk.MemoryPropertyHostCached, usual}
	}
	var start unsafe.Pointer
	memory, err := d.allocate(needs.Size, needs.MemoryTypeBits, choices...)
	if err == nil {
		b.memory = memory
		err = vk.Check("buffer", d.BindBufferMemory(d.Handle, b.Handle, memory, 0))
	}
	if err == nil {
		err = vk.Check("access to a buffer", d.MapMemory(d.Handle, memory, 0, vk.WholeSize, 0, &start))
	}
	if err != nil {
		b.Close()
		return nil, err
	}
	b.Data = unsafe.Slice((*byte)(start), size)
	return b, nil
}

// NewStorage makes a buffer for a resource with the type [Memory]. The caller must close it after the work is complete.
//
// Parameters:
//   - size: the number of bytes.
func (d *Device) NewStorage(size int) (*Buffer, error) {
	return d.NewBuffer(size, vk.BufferUsageStorageBuffer, false)
}

// Close releases the buffer after the card has completed its work.
func (b *Buffer) Close() {
	b.last.Wait() // After an error, the card does no more work.
	b.device.DestroyBuffer(b.device.Handle, b.Handle)
	b.device.FreeMemory(b.device.Handle, b.memory)
}

// maxFreeBuffers is the number of buffers without a use that a pool keeps.
const maxFreeBuffers = 8

// bufferPool keeps the buffers for data between the program and the card, because new memory needs much time.
type bufferPool struct {
	device *Device
	usage  vk.BufferUsageFlags
	next   unsafe.Pointer // More information about the buffers for the driver, or nil.
	lock   sync.Mutex
	free   map[bool][]*Buffer // The key tells if the program reads the buffers. The oldest buffer is the first one.
}

// take returns a buffer without a use.
//
// Parameters:
//   - size: the smallest number of bytes.
//   - read: the program reads the buffer.
func (p *bufferPool) take(size int, read bool) (*Buffer, error) {
	p.lock.Lock()
	defer p.lock.Unlock()
	for i, b := range p.free[read] {
		done, err := b.last.done()
		if err != nil {
			return nil, err
		}
		if done && len(b.Data) >= size && len(b.Data) <= 4*size {
			p.free[read] = append(p.free[read][:i:i], p.free[read][i+1:]...)
			return b, nil
		}
	}
	return p.device.newBuffer(size, p.usage, read, p.next)
}

// give puts a buffer back.
//
// Parameters:
//   - b: the buffer.
//   - read: the program reads the buffer.
func (p *bufferPool) give(b *Buffer, read bool) {
	p.lock.Lock()
	if p.free == nil {
		p.free = map[bool][]*Buffer{}
	}
	p.free[read] = append(p.free[read], b)
	var old *Buffer
	if len(p.free[read]) > maxFreeBuffers {
		old, p.free[read] = p.free[read][0], p.free[read][1:]
	}
	p.lock.Unlock()
	if old != nil {
		old.Close()
	}
}

// close releases all buffers.
func (p *bufferPool) close() {
	for _, buffers := range p.free {
		for _, b := range buffers {
			b.Close()
		}
	}
	p.free = nil
}
