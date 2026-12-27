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

package fakedriver

import (
	"errors"
	"fmt"
	"math"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/fakedriver/ptx"
)

// parameterSize is the largest number of bytes for the parameters of a program.
const parameterSize = 184

// texture is a texture on the card.
type texture struct {
	driver.TextureSource
	driver.TextureMode
	pixels []byte
}

// LoadModule implements [driver.Compute].
func (c *Card) LoadModule(code string) (driver.Module, error) {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return 0, err
	}
	programs, err := ptx.Compile(code)
	if err != nil {
		return 0, err
	}
	c.next += alignment
	m := driver.Module(c.next)
	c.modules[m] = programs
	return m, nil
}

// UnloadModule implements [driver.Compute].
func (c *Card) UnloadModule(m driver.Module) error {
	err := c.enter()
	defer c.lock.Unlock()
	delete(c.modules, m)
	return err
}

// Function implements [driver.Compute].
func (c *Card) Function(m driver.Module, name string) (driver.Function, error) {
	err := c.enter()
	defer c.lock.Unlock()
	program := c.modules[m][name]
	if program == nil && err == nil {
		err = &driver.Error{Function: "cuModuleGetFunction", Status: 500, Description: "named symbol not found"}
	}
	c.next += alignment
	f := driver.Function(c.next)
	c.programs[f] = program
	return f, err
}

// NewTexture implements [driver.Compute].
func (c *Card) NewTexture(source *driver.TextureSource, mode *driver.TextureMode) (driver.Texture, error) {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return 0, err
	}
	t := &texture{TextureSource: *source, TextureMode: *mode}
	row := source.Width * uint64(source.Channels) * uint64(t.sampleSize())
	if source.Pitch%alignment != 0 || uint64(source.Memory)%alignment != 0 || source.Pitch < row {
		return 0, fmt.Errorf("a texture cannot have the address %#x, the pitch %d and rows of %d bytes", source.Memory, source.Pitch, row)
	}
	if t.pixels, err = c.Memory(uint64(source.Memory), int(source.Pitch*(source.Height-1)+row)); err != nil {
		return 0, err
	}
	c.next += alignment
	key := driver.Texture(c.next)
	c.textures[key] = t
	return key, nil
}

// DeleteTexture implements [driver.Compute].
func (c *Card) DeleteTexture(t driver.Texture) error {
	err := c.enter()
	defer c.lock.Unlock()
	if c.textures[t] == nil && err == nil {
		err = errors.New("the texture does not exist")
	}
	delete(c.textures, t)
	return err
}

// Launch implements [driver.Compute].
func (c *Card) Launch(f driver.Function, blocks, threads [2]int, parameters unsafe.Pointer) error {
	err := c.enter()
	defer c.lock.Unlock()
	if err != nil {
		return err
	}
	program := c.programs[f]
	if program == nil {
		return errors.New("the program does not exist")
	}
	return program.Run(c, blocks, threads, unsafe.Slice((*byte)(parameters), parameterSize))
}

// sampleSize returns the number of bytes of a sample.
func (t *texture) sampleSize() int {
	switch t.Type {
	case driver.Uint8:
		return 1
	case driver.Uint16:
		return 2
	}
	return 4
}

// at returns the samples of a pixel. The function repeats the pixels at the edges.
//
// Parameters:
//   - x, y: the column and the row.
func (t *texture) at(x, y float64) (pixel [4]uint32) {
	column := int(min(max(x, 0), float64(t.Width-1)))
	row := int(min(max(y, 0), float64(t.Height-1)))
	size := t.sampleSize()
	start := t.pixels[row*int(t.Pitch)+column*int(t.Channels)*size:]
	for i := range int(t.Channels) * size {
		pixel[i/size] |= uint32(start[i]) << (i % size * 8)
	}
	return pixel
}

// Sample implements [ptx.Machine]. If the program needs integers, the card does not blend the pixels.
func (c *Card) Sample(key uint64, x, y float32, integer bool) (result [4]uint32, err error) {
	t := c.textures[driver.Texture(key)]
	if t == nil {
		return result, fmt.Errorf("the texture %#x does not exist", key)
	}
	if integer != (t.Integer != 0) {
		return result, errors.New("the program and the texture do not have the same type of samples")
	}
	pixel := t.at(math.Floor(float64(x)), math.Floor(float64(y)))
	if integer || t.Type == driver.Float32 {
		return pixel, nil
	}
	for i, v := range pixel {
		result[i] = math.Float32bits(float32(v) / float32(uint32(1)<<(8*t.sampleSize())-1))
	}
	return result, nil
}
