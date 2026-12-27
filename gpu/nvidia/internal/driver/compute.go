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

// Module is program code for the card.
type Module uintptr

// Function is one program in a [Module].
type Function uintptr

// Texture gives a program access to a picture in the memory of the card. It repeats the pixels at the edges.
type Texture uint64

// SampleType is the type of the samples of a [Texture].
type SampleType uint32

// These are the types of the samples.
const (
	Uint8   SampleType = 0x01
	Uint16  SampleType = 0x02
	Float32 SampleType = 0x20
)

// resourcePitch2D is the type of a resource with rows in the usual memory of the card.
const resourcePitch2D = 3

// TextureSource describes the memory of a [Texture]. It is CUDA_RESOURCE_DESC in the driver.
type TextureSource struct {
	kind          uint32
	Memory        Pointer
	Type          SampleType
	Channels      uint32 // The number of samples in a pixel: 1, 2 or 4.
	Width, Height uint64 // The size in pixels.
	Pitch         uint64 // The number of bytes from one row to the next.
	_             [24]uint32
}

// TextureMode tells how a program reads a [Texture]. It is CUDA_TEXTURE_DESC in the driver.
type TextureMode struct {
	address [3]uint32 // Zero repeats the pixels at the edges.
	Linear  uint32    // The value 1 blends the 4 nearest pixels.
	Integer uint32    // The value 1 gives integers. The value 0 gives floating-point numbers from 0 to 1.
	_       [21]uint32
}

// Compute contains the functions that start programs on a graphics card. All of them need an active context.
type Compute interface {
	// LoadModule compiles program code.
	//
	// Parameters:
	//   - code: the code as PTX text.
	LoadModule(code string) (Module, error)
	// UnloadModule releases a module.
	UnloadModule(m Module) error
	// Function finds a program.
	//
	// Parameters:
	//   - m: the module.
	//   - name: the name.
	Function(m Module, name string) (Function, error)

	// NewTexture makes a texture. The caller must call DeleteTexture.
	//
	// Parameters:
	//   - source: the memory.
	//   - mode: how the program reads it.
	NewTexture(source *TextureSource, mode *TextureMode) (Texture, error)
	// DeleteTexture releases a texture. Programs that started before can still use it.
	DeleteTexture(t Texture) error

	// Launch starts a program. The programs and the copies occur in the order of the calls.
	//
	// Parameters:
	//   - f: the program.
	//   - blocks: the number of blocks in each direction.
	//   - threads: the number of threads of a block in each direction.
	//   - parameters: a structure with the layout that the program needs. The driver copies it.
	Launch(f Function, blocks, threads [2]int, parameters unsafe.Pointer) error
}
