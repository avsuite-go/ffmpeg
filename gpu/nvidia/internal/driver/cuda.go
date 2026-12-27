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

package driver

import "unsafe"

// Pointer is an address in the memory of the graphics card. The program cannot read it directly.
type Pointer uint64

// Hardware is a graphics card. The first one is zero.
type Hardware int32

// Context is a connection to a graphics card. It owns the memory and the decoders that a program makes with it.
type Context uintptr

// MemoryType tells which kind of address a [Copy] uses.
type MemoryType uint32

const (
	HostMemory   MemoryType = 1 // The usual memory of the program.
	DeviceMemory MemoryType = 2 // The memory of the graphics card.
)

// Plane is one side of a [Copy]. It has the layout that CUDA_MEMCPY2D uses for the source and the destination.
type Plane struct {
	X, Y   uint64 // The start of the rectangle, in bytes and in rows.
	Type   MemoryType
	Host   unsafe.Pointer // The first byte for HostMemory.
	Device Pointer        // The first byte for DeviceMemory.
	array  uintptr
	Pitch  uint64 // The number of bytes from one row to the next.
}

// Copy describes the copy of a rectangle of bytes. It is CUDA_MEMCPY2D in the driver.
type Copy struct {
	Source, Destination Plane
	Width, Height       uint64 // The size in bytes and in rows.
}

// CUDA contains the functions for the memory of a graphics card.
type CUDA interface {
	// Open finds a graphics card.
	//
	// Parameters:
	//   - index: the number of the card. The first one is zero.
	Open(index int) (Hardware, error)

	// TextureAlignment returns the alignment of a row, in bytes, that all parts of the card can use.
	TextureAlignment(card Hardware) (int, error)

	// NewContext connects to a card. The caller must call DeleteContext.
	NewContext(card Hardware) (Context, error)
	// DeleteContext closes a connection and releases its memory.
	DeleteContext(c Context) error

	// Do calls a function while a context is active. All functions below need an active context. The calls can be
	// nested.
	//
	// Parameters:
	//   - c: the context.
	//   - work: the function. It must not call the driver from a different goroutine.
	Do(c Context, work func() error) error

	// Allocate returns new memory on the card.
	//
	// Parameters:
	//   - size: the number of bytes.
	Allocate(size int) (Pointer, error)
	// Free releases memory from Allocate.
	Free(p Pointer) error

	// StartCopy starts a copy. The copies occur in the order of the calls. The memory of the program must not change
	// before Wait returns.
	StartCopy(c *Copy) error
	// Wait returns when all copies are complete.
	Wait() error
}
