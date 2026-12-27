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

// Ported to Go from libavfilter/vf_scale_cuda.c in FFmpeg 9.1.

package cudafilter

import (
	"errors"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/cuda"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
	"github.com/avsuite-go/ffmpeg/internal/scaling"
)

// group selects the planes that one program writes.
type group int

const (
	primary group = iota // The luma and the alpha, or the single plane of an RGB format.
	chroma               // The planes or the plane for the chroma.
	groups
)

// groupOf returns the group of a plane.
//
// Parameters:
//   - plane: the index of the plane.
func groupOf(plane int) group {
	if plane == 1 || plane == 2 {
		return chroma
	}
	return primary
}

// image is a picture in the memory of the card.
type image struct {
	textures       [4]driver.Texture // Zero if a program cannot read the plane.
	planes         [4]driver.Pointer
	pitch          [4]int // The number of bytes from one row to the next.
	width, height  int
	crop           avutil.Crop
	shiftX, shiftY int // The base-2 logarithm of the chroma subsampling.
	fullRange      bool

	owned []driver.Pointer // The memory that belongs to the picture.
}

// size returns the size of the planes of a group without the hidden part.
//
// Parameters:
//   - g: the group.
func (i *image) size(g group) (width, height int) {
	width, height = i.width-i.crop.Left-i.crop.Right, i.height-i.crop.Top-i.crop.Bottom
	if g == chroma {
		width, height = shiftUp(width, i.shiftX), shiftUp(height, i.shiftY)
	}
	return width, height
}

// shiftUp divides by a power of two and rounds up.
//
// Parameters:
//   - size: the number.
//   - shift: the base-2 logarithm of the divisor.
func shiftUp(size, shift int) int { return -(-size >> shift) }

// addTexture makes a plane readable.
//
// Parameters:
//   - k: the programs and the card.
//   - plane: the index of the plane.
//   - kind: the type of the samples.
//   - channels: the number of samples in a pixel.
//   - mode: how a program reads the plane.
func (i *image) addTexture(k *kernels, plane int, kind driver.SampleType, channels int, mode driver.TextureMode) (err error) {
	width, height := i.width, i.height
	if groupOf(plane) == chroma {
		width, height = shiftUp(width, i.shiftX), shiftUp(height, i.shiftY)
	}
	i.textures[plane], err = k.Compute.NewTexture(&driver.TextureSource{
		Memory: i.planes[plane], Type: kind, Channels: uint32(channels), Pitch: uint64(i.pitch[plane]), Width: uint64(width), Height: uint64(height),
	}, &mode)
	return err
}

// close releases the textures and the memory. The context of the device must be active.
//
// Parameters:
//   - k: the programs and the card.
func (i *image) close(k *kernels) error {
	var errs []error
	for _, t := range i.textures {
		if t != 0 {
			errs = append(errs, k.Compute.DeleteTexture(t))
		}
	}
	for _, p := range i.owned {
		errs = append(errs, k.CUDA.Free(p))
	}
	*i = image{}
	return errors.Join(errs...)
}

// frameImage returns the picture of a frame.
//
// Parameters:
//   - f: the frame. It must be in the memory of the card.
func frameImage(f *avutil.Frame) (*image, error) {
	memory, found := cuda.ImageOf(f)
	if !found {
		return nil, errors.New("the frame is not in the memory of a graphics card")
	}
	d := f.Pool().Contents.Descriptor()
	return &image{
		planes: memory.Planes, pitch: memory.Linesize, width: f.Width, height: f.Height, crop: f.Crop,
		shiftX: d.ChromaShiftX, shiftY: d.ChromaShiftY, fullRange: f.Color.Range == avutil.RangeFull,
	}, nil
}

// layout describes the samples of one plane.
type layout struct {
	depth    int // The number of bits of a sample, or zero if the format does not have the plane.
	channels int // The number of samples in a pixel.
}

// kind returns the type of the samples.
func (l layout) kind() driver.SampleType {
	if l.depth <= 8 {
		return driver.Uint8
	}
	return driver.Uint16
}

// layoutsOf returns the layouts of the planes of a format.
//
// Parameters:
//   - d: the description of the format.
func layoutsOf(d *avutil.PixelDescriptor) (planes [4]layout) {
	for _, c := range d.Component[:d.Components] {
		p := &planes[c.Plane]
		p.depth, p.channels = c.Depth, max(p.channels, c.Step/((c.Depth+7)/8))
	}
	return planes
}

// weights is a filter in the memory of the card.
type weights struct {
	values, positions driver.Pointer
	size              int
}

// slot is the place of a picture for a pass.
type slot int

const (
	input slot = iota
	temporary
	secondTemporary
	output
	slots
)

// pass is one run of the programs. The field with the index of a group is for the planes of this group.
type pass struct {
	names    [groups]string // The names of the programs. An empty name does not change the group.
	programs [groups]driver.Function
	filters  [groups]weights
	from, to slot
	src, dst *avutil.PixelDescriptor
}

// parameters is the structure CUDAScaleKernelParams in kernels/vf_scale_cuda.h.
type parameters struct {
	textures           [4]driver.Texture
	planes             [4]driver.Pointer
	width, height      int32
	pitch              int32
	left, top          int32 // The position of the visible part of the source.
	srcWidth           int32
	srcHeight          int32
	parameter          float32
	limitedRange       int32
	srcDepth           int32
	srcLimit           int32 // The largest value in the memory.
	weights, positions driver.Pointer
	filterSize         int32
	shiftX, shiftY     int32
	matrix             [3][3]float32
	dstDepth, dstShift int32
}

// chain has the passes for one size of the input.
type chain struct {
	*kernels
	passes      []pass
	temporaries [2]image
	mode        driver.TextureMode // How the programs read the input.
	memory      []driver.Pointer   // The memory of the filters.

	width, height int  // The size of the visible part of the input.
	cropped       bool // Not all of the input is visible.
}

// add adds a pass.
//
// Parameters:
//   - p: the pass with the names of its programs.
func (c *chain) add(p pass) (added *pass, err error) {
	for g, name := range p.names {
		if name != "" {
			if p.programs[g], err = c.find(name); err != nil {
				return nil, err
			}
		}
	}
	c.passes = append(c.passes, p)
	return &c.passes[len(c.passes)-1], nil
}

// allocate returns memory for the filters.
//
// Parameters:
//   - size: the number of bytes.
func (c *chain) allocate(size int) (driver.Pointer, error) {
	p, err := c.CUDA.Allocate(size)
	if err == nil {
		c.memory = append(c.memory, p)
	}
	return p, err
}

// copyToCard copies values to new memory of the card. The caller must call Wait before the values change.
//
// Parameters:
//   - c: the owner of the memory.
//   - values: the values.
func copyToCard[T any](c *chain, values []T) (driver.Pointer, error) {
	size := len(values) * int(unsafe.Sizeof(values[0]))
	p, err := c.allocate(size)
	if err != nil {
		return 0, err
	}
	return p, c.CUDA.StartCopy(&driver.Copy{
		Source:      driver.Plane{Type: driver.HostMemory, Host: unsafe.Pointer(&values[0]), Pitch: uint64(size)},
		Destination: driver.Plane{Type: driver.DeviceMemory, Device: p, Pitch: uint64(size)},
		Width:       uint64(size), Height: 1,
	})
}

// newWeights calculates a filter and copies it to the card.
//
// Parameters:
//   - r: the change of the size.
func (c *chain) newWeights(r scaling.Resizing) (w weights, err error) {
	f, err := r.Filter()
	if err != nil {
		return w, err
	}
	w.size = f.Size
	if w.values, err = copyToCard(c, f.Weights); err == nil {
		w.positions, err = copyToCard(c, f.Positions)
	}
	return w, errors.Join(err, c.CUDA.Wait())
}

// newTemporary makes a picture for the result of a pass.
//
// Parameters:
//   - to: the slot.
//   - i: the size and the subsampling.
//   - planes: the layouts of the planes. A plane with the depth zero gets no memory.
//   - float: the samples are floating-point numbers.
func (c *chain) newTemporary(to slot, i image, planes [4]layout, float bool) error {
	t := &c.temporaries[to-temporary]
	*t = i
	for plane, l := range planes {
		if l.depth == 0 {
			continue
		}
		width, height := i.size(groupOf(plane))
		kind, size := l.kind(), (l.depth+7)/8
		if float {
			kind, size = driver.Float32, 4
		}
		t.pitch[plane] = c.AlignRow(width * size * l.channels)
		var err error
		if t.planes[plane], err = c.CUDA.Allocate(t.pitch[plane] * height); err != nil {
			return err
		}
		t.owned = append(t.owned, t.planes[plane])
		if err = t.addTexture(c.kernels, plane, kind, l.channels, driver.TextureMode{}); err != nil {
			return err
		}
	}
	return nil
}

// close releases the memory. The context of the device must be active.
func (c *chain) close() error {
	var errs []error
	for i := range c.temporaries {
		errs = append(errs, c.temporaries[i].close(c.kernels))
	}
	for _, p := range c.memory {
		errs = append(errs, c.CUDA.Free(p))
	}
	c.memory = nil
	return errors.Join(errs...)
}

// run changes one frame. The context of the device must be active.
//
// Parameters:
//   - dst, src: the frames.
//   - common: the parameters that are the same for all passes. The range is the one of a change between YUV and RGB.
func (c *chain) run(dst, src *avutil.Frame, common parameters) (err error) {
	in, err := frameImage(src)
	if err != nil {
		return err
	}
	out, err := frameImage(dst)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, in.close(c.kernels)) }()
	for plane, l := range layoutsOf(src.Pool().Contents.Descriptor()) {
		if l.depth != 0 {
			if err := in.addTexture(c.kernels, plane, l.kind(), l.channels, c.mode); err != nil {
				return err
			}
		}
	}
	// The passes change the copies of the temporary pictures, but not their memory.
	images := [slots]image{*in, c.temporaries[0], c.temporaries[1], *out}
	for i := range c.passes {
		p := &c.passes[i]
		from, to := &images[p.from], &images[p.to]
		if err := c.start(p, to, from, common); err != nil {
			return err
		}
		// The next pass reads the planes that this pass did not write from its source.
		for plane, t := range to.textures {
			if t == 0 && p.to != output {
				to.textures[plane] = from.textures[plane]
			}
		}
		to.fullRange = from.fullRange
	}
	return nil
}

// start starts the programs of a pass.
//
// Parameters:
//   - p: the pass.
//   - to, from: the pictures.
//   - v: the common parameters.
func (c *chain) start(p *pass, to, from *image, v parameters) error {
	v.textures, v.planes = from.textures, to.planes
	source, result := p.src.Component[0], p.dst.Component[0]
	v.srcDepth, v.srcLimit = int32(source.Depth), int32((1<<source.Depth-1)<<source.Shift)
	v.dstDepth, v.dstShift = int32(result.Depth), int32(result.Shift)
	fromRGB, toRGB := isRGB(p.src), isRGB(p.dst)
	switch {
	case fromRGB && !toRGB:
		v.shiftX, v.shiftY = int32(p.dst.ChromaShiftX), int32(p.dst.ChromaShiftY)
	case toRGB && !fromRGB:
		v.shiftX, v.shiftY = int32(p.src.ChromaShiftX), int32(p.src.ChromaShiftY)
	default:
		v.limitedRange = 1
		if from.fullRange {
			v.limitedRange = 0
		}
	}
	for g := range groups {
		if p.names[g] == "" {
			continue
		}
		width, height := to.size(g)
		srcWidth, srcHeight := from.size(g)
		left, top, plane := from.crop.Left, from.crop.Top, 0
		if g == chroma {
			left, top, plane = left>>from.shiftX, top>>from.shiftY, 1
		}
		v.width, v.height, v.pitch = int32(width), int32(height), int32(to.pitch[plane])
		v.srcWidth, v.srcHeight, v.left, v.top = int32(srcWidth), int32(srcHeight), int32(left), int32(top)
		w := &p.filters[g]
		v.weights, v.positions, v.filterSize = w.values, w.positions, int32(w.size)

		threads := [2]int{32, 16}
		blocks := [2]int{(width + threads[0] - 1) / threads[0], (height + threads[1] - 1) / threads[1]}
		if err := c.Compute.Launch(p.programs[g], blocks, threads, unsafe.Pointer(&v)); err != nil {
			return err
		}
	}
	return nil
}

// isRGB tells if a format has red, green and blue.
//
// Parameters:
//   - d: the description of the format.
func isRGB(d *avutil.PixelDescriptor) bool { return d.Flags&avutil.PixelRGB != 0 }
