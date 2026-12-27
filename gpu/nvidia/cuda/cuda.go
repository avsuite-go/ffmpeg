// Frames in the memory of an NVIDIA graphics card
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

// Ported to Go from libavutil/hwcontext_cuda.c in FFmpeg 9.1.

// Package cuda adds the type of device "cuda", which keeps frames in the memory of an NVIDIA graphics card.
package cuda

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"unsafe"

	"github.com/avsuite-go/ffmpeg/avutil"
	"github.com/avsuite-go/ffmpeg/gpu/nvidia/internal/driver"
)

// TypeName is the name of the type of device.
const TypeName = "cuda"

func init() { avutil.RegisterDeviceType(&avutil.DeviceType{Name: TypeName, Open: open}) }

// Device is the [avutil.DeviceDriver] for a graphics card.
type Device struct {
	*driver.Libraries
	Context driver.Context

	alignment int // The alignment of the rows in bytes.
}

// open connects to a graphics card.
//
// Parameters:
//   - name: the number of the card, or empty for the first one.
//   - options: the options. The port has none, but it accepts the options of FFmpeg that select the usual behavior.
func open(name string, options map[string]string) (avutil.DeviceDriver, error) {
	for _, option := range []string{"primary_ctx", "current_ctx"} {
		if value := options[option]; value != "" && value != "0" {
			return nil, fmt.Errorf("the option %s: %w", option, avutil.ErrUnsupported)
		}
	}
	index := 0
	if name != "" {
		var err error
		if index, err = strconv.Atoi(name); err != nil || index < 0 {
			return nil, fmt.Errorf("%q is not the number of a graphics card", name)
		}
	}
	libraries, err := driver.Load()
	if err != nil {
		return nil, err
	}
	d := &Device{Libraries: libraries}
	card, err := d.CUDA.Open(index)
	if err != nil {
		return nil, err
	}
	if d.alignment, err = d.CUDA.TextureAlignment(card); err != nil {
		return nil, err
	}
	if d.Context, err = d.CUDA.NewContext(card); err != nil {
		return nil, err
	}
	return d, nil
}

// Do calls a function while the context of the device is active.
//
// Parameters:
//   - work: the function. It must not call the driver from a different goroutine.
func (d *Device) Do(work func() error) error { return d.CUDA.Do(d.Context, work) }

// AlignRow returns the number of bytes from one row to the next that all parts of the card can use.
//
// Parameters:
//   - size: the number of bytes in a row.
func (d *Device) AlignRow(size int) int { return (size + d.alignment - 1) / d.alignment * d.alignment }

// Constraints implements [avutil.DeviceDriver].
func (d *Device) Constraints() avutil.DeviceConstraints {
	c := avutil.DeviceConstraints{Formats: []avutil.PixelFormat{avutil.PixelFormatCUDA}}
	for _, f := range avutil.PixelFormats() {
		if f.Descriptor().Flags&(avutil.PixelHardware|avutil.PixelPalette) == 0 {
			c.Contents = append(c.Contents, f)
		}
	}
	return c
}

// NewPool implements [avutil.DeviceDriver].
func (d *Device) NewPool(p *avutil.SurfacePool) (avutil.PoolDriver, error) {
	if p.Source != nil {
		return nil, avutil.ErrUnsupported
	}
	s := &pool{device: d, contents: p.Contents}
	widths, err := avutil.ImageLinesizes(p.Contents, p.Width)
	if err != nil {
		return nil, err
	}
	isYUV420P := p.Contents == avutil.PixelFormatYUV420P
	for i, width := range widths {
		s.linesize[i] = d.AlignRow(width)
	}
	if isYUV420P {
		// The encoder needs chroma rows with half the size of the luma rows.
		half := d.AlignRow((widths[0] + 1) / 2)
		s.linesize[0], s.linesize[1], s.linesize[2] = 2*half, half, half
	}
	s.offsets, s.size = PlacePlanes(p.Contents, p.Height, s.linesize)
	return s, nil
}

// PlacePlanes finds the positions of the planes in one block of memory. The order of the planes is the one that the encoder
// needs. The offset of a plane that the format does not have is -1.
//
// Parameters:
//   - f: the format of the pixels.
//   - height: the number of rows.
//   - linesize: the number of bytes from one row of each plane to the next.
func PlacePlanes(f avutil.PixelFormat, height int, linesize [4]int) (offsets [4]int, size int) {
	order := [4]int{0, 1, 2, 3}
	if f == avutil.PixelFormatYUV420P {
		order = [4]int{0, 2, 1, 3} // The plane V is before the plane U.
	}
	sizes := avutil.ImagePlaneSizes(f, height, linesize)
	for _, plane := range order {
		offsets[plane] = -1
		if sizes[plane] > 0 {
			offsets[plane] = size
			size += sizes[plane]
		}
	}
	return offsets, size
}

// Close implements [avutil.DeviceDriver].
func (d *Device) Close() { d.CUDA.DeleteContext(d.Context) }

// Image is the handle of a surface: the memory of one frame.
type Image struct {
	Planes   [4]driver.Pointer // The first byte of each plane. It is zero if the format does not have the plane.
	Linesize [4]int            // The number of bytes from one row of a plane to the next.

	memory driver.Pointer
}

// ImageOf returns the memory of a frame. The second result is false if the frame is not in the memory of a card.
//
// Parameters:
//   - f: the frame.
func ImageOf(f *avutil.Frame) (image *Image, found bool) {
	if s := f.Surface(); s != nil {
		image, found = s.Handle.(*Image)
	}
	return image, found
}

// pool is the [avutil.PoolDriver] for a graphics card.
type pool struct {
	device   *Device
	contents avutil.PixelFormat
	linesize [4]int
	offsets  [4]int
	size     int // The number of bytes of one frame.
}

// NewSurface implements [avutil.PoolDriver].
func (p *pool) NewSurface() (any, error) {
	image := &Image{Linesize: p.linesize}
	err := p.device.Do(func() (err error) {
		image.memory, err = p.device.CUDA.Allocate(p.size)
		return err
	})
	if err != nil {
		return nil, err
	}
	for plane, offset := range p.offsets {
		if offset >= 0 {
			image.Planes[plane] = image.memory + driver.Pointer(offset)
		}
	}
	return image, nil
}

// FreeSurface implements [avutil.PoolDriver].
func (p *pool) FreeSurface(handle any) {
	p.device.Do(func() error { return p.device.CUDA.Free(handle.(*Image).memory) })
}

// TransferFormats implements [avutil.PoolDriver].
func (p *pool) TransferFormats(bool) []avutil.PixelFormat { return []avutil.PixelFormat{p.contents} }

// Close implements [avutil.PoolDriver].
func (p *pool) Close() {}

// contentsOf returns the format of the pixels of a frame.
//
// Parameters:
//   - f: the frame. It can be in a device.
func contentsOf(f *avutil.Frame) avutil.PixelFormat {
	if p := f.Pool(); p != nil {
		return p.Contents
	}
	return f.PixelFormat
}

// Transfer implements [avutil.PoolDriver].
func (p *pool) Transfer(dst, src *avutil.Frame) error {
	if contentsOf(dst) != p.contents || contentsOf(src) != p.contents {
		return avutil.ErrUnsupported
	}
	for _, f := range []*avutil.Frame{dst, src} {
		if other := f.Pool(); other != nil && other.Device.Driver != avutil.DeviceDriver(p.device) {
			return avutil.ErrUnsupported
		}
	}
	widths, err := avutil.ImageLinesizes(p.contents, src.Width)
	if err != nil {
		return err
	}
	info := p.contents.Descriptor()
	return p.device.Do(func() (err error) {
		for i := range info.Planes() {
			c := &driver.Copy{Width: uint64(widths[i]), Height: uint64(info.PlaneHeight(i, src.Height))}
			if c.Source, err = side(src, i, c); err != nil {
				break
			}
			if c.Destination, err = side(dst, i, c); err != nil {
				break
			}
			if err = p.device.CUDA.StartCopy(c); err != nil {
				break
			}
		}
		// The caller can use the memory of the program again after this function, also after an error.
		if waitErr := p.device.CUDA.Wait(); err == nil {
			err = waitErr
		}
		runtime.KeepAlive(dst)
		runtime.KeepAlive(src)
		return err
	})
}

// side describes one plane of a frame for a copy.
//
// Parameters:
//   - f: the frame.
//   - plane: the index of the plane.
//   - c: the copy with its size.
func side(f *avutil.Frame, plane int, c *driver.Copy) (driver.Plane, error) {
	if image, inDevice := ImageOf(f); inDevice {
		return driver.Plane{Type: driver.DeviceMemory, Device: image.Planes[plane], Pitch: uint64(image.Linesize[plane])}, nil
	}
	// The driver does not check the size of the memory.
	pitch := f.Linesize[plane]
	if plane >= len(f.Data) || pitch < int(c.Width) || len(f.Data[plane]) < pitch*(int(c.Height)-1)+int(c.Width) {
		return driver.Plane{}, errors.New("a plane of the frame is too small for a copy")
	}
	return driver.Plane{Type: driver.HostMemory, Host: unsafe.Pointer(unsafe.SliceData(f.Data[plane])), Pitch: uint64(pitch)}, nil
}
